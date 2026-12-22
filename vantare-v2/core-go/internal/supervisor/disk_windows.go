package supervisor

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/windows"
)

func checkedPath(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("Se necesita una ruta local explícita")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	volume := filepath.VolumeName(absolute)
	if len(volume) != 2 || volume[1] != ':' || absolute == volume+`\` {
		return "", errors.New("Se requiere una ruta en un volumen local")
	}
	drive, err := windows.UTF16PtrFromString(volume + `\`)
	if err != nil {
		return "", err
	}
	switch windows.GetDriveType(drive) {
	case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE, windows.DRIVE_RAMDISK:
	default:
		return "", errors.New("Se requiere un volumen local")
	}
	for p := absolute; filepath.Dir(p) != p; p = filepath.Dir(p) {
		if strings.HasPrefix(strings.ToLower(filepath.Base(p)), ".env") {
			return "", errors.New("No se permiten rutas .env")
		}
		attrs, err := fileAttributes(p)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return "", fmt.Errorf("No se permiten enlaces ni uniones: %s", p)
		}
	}
	return absolute, nil
}

func fileAttributes(path string) (uint32, error) {
	wide, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	attrs, err := windows.GetFileAttributes(wide)
	if err != nil {
		return 0, &os.PathError{Op: "atributos", Path: path, Err: err}
	}
	return attrs, nil
}

func exclusiveFile(path string) (*os.File, error) {
	path, err := checkedPath(path)
	if err != nil {
		return nil, err
	}
	wide, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(wide, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(handle), path), nil
}

func readLimited(path string, limit int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return readLimit(file, limit)
}

func readLimit(input io.Reader, limit int64) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(input, limit+1))
	if err == nil && int64(len(raw)) > limit {
		err = errors.New("Documento demasiado grande")
	}
	return raw, err
}

func replaceFile(path string, raw []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".vantare-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(raw)
	err = errors.Join(writeErr, tmp.Sync(), tmp.Close())
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func removeOptional(path string) (bool, error) {
	attrs, err := fileAttributes(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if attrs&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
		return false, fmt.Errorf("se esperaba un archivo: %s", path)
	}
	err = os.Remove(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

func fileDigest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// decodeClosed enforces serde's required fields, exact names and duplicate rejection.
func decodeClosed(raw []byte, target any, names ...string) error {
	invalid := errors.New("JSON de oferta incompatible")
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return invalid
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	first, _ := dec.Token()
	if first != json.Delim('{') {
		return invalid
	}
	remaining := make(map[string]bool, len(names))
	for _, name := range names {
		remaining[name] = true
	}
	for dec.More() {
		token, err := dec.Token()
		name, ok := token.(string)
		if err != nil || !ok || !remaining[name] {
			return invalid
		}
		delete(remaining, name)
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil || bytes.Equal(value, []byte("null")) {
			return invalid
		}
	}
	if len(remaining) != 0 {
		return invalid
	}
	return json.Unmarshal(raw, target)
}

func decodeStandard64(s string) ([]byte, error) {
	if strings.ContainsAny(s, "\r\n") {
		return nil, errors.New("base64 inválido")
	}
	return base64.StdEncoding.Strict().DecodeString(s)
}

// SignedVerifier verifies the manifest envelope against an authority fixed by
// the executable. Feed metadata and environment never select the authority.
func SignedVerifier(authority ed25519.PublicKey) func([]byte) ([]byte, error) {
	authority = bytes.Clone(authority)
	return func(raw []byte) ([]byte, error) {
		if len(raw) > manifestLimit || len(authority) != ed25519.PublicKeySize {
			return nil, errors.New("Firma de oferta no disponible")
		}
		var envelope struct {
			Payload   string `json:"payload"`
			Signature string `json:"signature"`
		}
		if err := decodeClosed(raw, &envelope, "payload", "signature"); err != nil {
			return nil, err
		}
		payload, err := decodeStandard64(envelope.Payload)
		if err != nil {
			return nil, err
		}
		sig, err := decodeStandard64(envelope.Signature)
		if err != nil || !ed25519.Verify(authority, payload, sig) {
			return nil, errors.New("Firma de oferta inválida")
		}
		return payload, nil
	}
}
