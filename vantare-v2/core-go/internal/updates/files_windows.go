// Package updates es el lado de la sesión instalada (#3049): feed firmado del Hub,
// preparación y aplicación de actualizaciones, lanzador raíz y adopción de
// grabaciones. El motor de instalación sigue en Rust detrás de InstallEngine: vantare-motor.exe.
package updates

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/jsonx"
)

const documentLimit = 65536

// CheckedPath exige una ruta absoluta en un volumen local, fuera de .env y sin
// enlaces ni uniones en ningún tramo (write_fs::path del instalador).
func CheckedPath(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("Se necesita una ruta local explícita")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	volume := filepath.VolumeName(absolute)
	if len(volume) != 2 || volume[1] != ':' {
		return "", errors.New("Se requiere un volumen local")
	}
	if absolute == volume+`\` {
		return "", errors.New("No se permite la raíz del volumen")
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
		attrs, err := FileAttributes(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return "", fmt.Errorf("No se permiten enlaces ni puntos de reanálisis: %s", p)
		}
	}
	return absolute, nil
}

// FileAttributes devuelve los atributos sin seguir enlaces.
func FileAttributes(path string) (uint32, error) {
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

// ExclusiveFile abre o crea un cerrojo que nadie más puede abrir mientras viva.
func ExclusiveFile(path string) (*os.File, error) {
	path, err := CheckedPath(path)
	if err != nil {
		return nil, err
	}
	wide, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(wide, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "cerrojo", Path: path, Err: err}
	}
	return os.NewFile(uintptr(handle), path), nil
}

// ReadLimited lee un archivo y falla si supera el límite.
func ReadLimited(path string, limit int64) ([]byte, error) {
	file, err := files.OpenShared(path)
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

// replaceFile publica raw de forma atómica y duradera: o queda el archivo
// anterior o el nuevo entero.
func replaceFile(path string, raw []byte) (err error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".vantare-*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(tmp.Name()))
		}
	}()
	_, writeErr := tmp.Write(raw)
	if err := errors.Join(writeErr, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	from, err := windows.UTF16PtrFromString(tmp.Name())
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(from, to, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}

func publishJSON(path string, value any) error {
	path, err := CheckedPath(path)
	if err != nil {
		return err
	}
	compact, err := jsonx.Marshal(value)
	if err != nil {
		return err
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, compact, "", "  "); err != nil {
		return err
	}
	return replaceFile(path, pretty.Bytes())
}

// RemoveOptional borra un archivo si existe y dice si lo había. Nunca borra carpetas.
func RemoveOptional(path string) (bool, error) {
	attrs, err := FileAttributes(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if attrs&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
		return false, fmt.Errorf("se esperaba un archivo: %s", path)
	}
	err = os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func pathExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func fileDigest(path string) (string, error) {
	f, err := files.OpenShared(path)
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

// LowerHex dice si value son exactamente length dígitos hexadecimales en minúscula.
func LowerHex(value string, length int) bool {
	if len(value) != length {
		return false
	}
	for _, b := range []byte(value) {
		if !(b >= '0' && b <= '9' || b >= 'a' && b <= 'f') {
			return false
		}
	}
	return true
}

func randomID() string {
	var raw [16]byte
	rand.Read(raw[:]) // no falla desde Go 1.24
	return hex.EncodeToString(raw[:])
}

func logf(format string, args ...any) { fmt.Fprintf(os.Stderr, "vantare: "+format+"\n", args...) }
