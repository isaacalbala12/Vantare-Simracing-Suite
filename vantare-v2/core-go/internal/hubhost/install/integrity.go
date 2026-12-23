package install

// Copia de la lectura y verificación de Installation (native/installer): la
// interfaz es parte del mismo inventario autenticado que bin/.

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/ipc/files"
)

type generationRef struct {
	Generation     string  `json:"generation"`
	ManifestSha256 *string `json:"manifest_sha256"`
}

type member struct {
	Path   string `json:"path"`
	Size   uint64 `json:"size"`
	Sha256 string `json:"sha256"`
}

type manifest struct {
	Schema       uint32   `json:"schema"`
	Product      string   `json:"product"`
	Candidate    bool     `json:"candidate"`
	Architecture string   `json:"architecture"`
	Version      string   `json:"version"`
	Channel      string   `json:"channel"`
	DataSchema   string   `json:"data_schema"`
	SourceSha    string   `json:"source_sha"`
	SourceDirty  bool     `json:"source_dirty"`
	BuildProfile string   `json:"build_profile"`
	Files        []member `json:"files"`
	Engine       *uint32  `json:"engine"`
}

func denied(reason string) error { return &fs.PathError{Op: "verify", Path: reason, Err: errDenied} }

// rejectLinks no admite enlaces ni puntos de reanálisis en path ni en sus padres.
func rejectLinks(path string) error {
	for {
		info, err := os.Lstat(path)
		if err == nil {
			data, ok := info.Sys().(*syscall.Win32FileAttributeData)
			if info.Mode()&fs.ModeSymlink != 0 || ok && data.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
				return denied("link")
			}
		}
		parent := filepath.Dir(path)
		if parent == path {
			return nil
		}
		path = parent
	}
}

func document(path string) ([]byte, error) {
	if err := rejectLinks(path); err != nil {
		return nil, err
	}
	file, err := files.OpenShared(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, denied("not a regular file")
	}
	raw, err := io.ReadAll(io.LimitReader(file, 65537))
	if err != nil || len(raw) > 65536 {
		return nil, denied("document too large")
	}
	return raw, nil
}

func withoutBOM(raw []byte) []byte { return bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf}) }

var (
	channelName = regexp.MustCompile(`^(nightly|testers|master|beta)$`)
	segmentPart = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	deviceName  = regexp.MustCompile(`^(CON|PRN|AUX|NUL|(COM|LPT)[1-9])$`)
)

// safeMember: el manifiesto autoriza nombres, pero nunca datos ni escapes.
func safeMember(path string) bool {
	if strings.EqualFold(path, "manifest.json") {
		return false
	}
	for _, segment := range strings.Split(path, "/") {
		stem, _, _ := strings.Cut(segment, ".")
		if deviceName.MatchString(strings.ToUpper(stem)) || strings.EqualFold(segment, "data") {
			return false
		}
		for _, part := range strings.Split(segment, ".") {
			if !segmentPart.MatchString(part) {
				return false
			}
		}
	}
	return true
}

func readManifest(directory string, reference generationRef, channel string) (*manifest, error) {
	if !lowerHex(reference.Generation, 32) || reference.ManifestSha256 == nil || !lowerHex(*reference.ManifestSha256, 64) {
		return nil, denied("reference")
	}
	raw, err := document(filepath.Join(directory, "manifest.json"))
	if err != nil {
		return nil, err
	}
	var m manifest
	if err := strict.Unmarshal(withoutBOM(raw), &m); err != nil {
		return nil, denied("manifest")
	}
	sum := sha256.Sum256(raw)
	if m.Schema != 1 || m.Product != "vantare-native" || !m.Candidate || m.Architecture != "windows-x64" ||
		!channelName.MatchString(m.Channel) || m.Channel != channel || m.DataSchema != "opaque-v1" ||
		!lowerHex(m.SourceSha, 40) || m.BuildProfile != "Debug" && m.BuildProfile != "Release" ||
		m.Engine != nil && *m.Engine != 1 && *m.Engine != 2 || !validVersion(m.Version) ||
		len(m.Files) == 0 || *reference.ManifestSha256 != hex.EncodeToString(sum[:]) {
		return nil, denied("manifest")
	}
	names := map[string]bool{}
	for _, file := range m.Files {
		name := strings.ToLower(file.Path)
		if !safeMember(file.Path) || names[name] || !lowerHex(file.Sha256, 64) {
			return nil, denied("inventory")
		}
		names[name] = true
	}
	return &m, nil
}

// validVersion: tres u16 sin ceros a la izquierda.
func validVersion(version string) bool {
	parts := strings.Split(version, ".")
	return len(parts) == 3 && !slices.ContainsFunc(parts, func(p string) bool {
		n, err := strconv.ParseUint(p, 10, 16)
		return err != nil || strconv.FormatUint(n, 10) != p
	})
}

// installed exige que la generación tenga exactamente lo del manifiesto (data
// aparte), sin enlaces, con su tamaño, su huella y los sidecars de los .exe.
func (m *manifest) installed(directory string) error {
	members := map[string]bool{"manifest.json": true}
	for _, file := range m.Files {
		members[strings.ToLower(file.Path)] = true
	}
	data := filepath.Join(directory, "data")
	err := filepath.WalkDir(directory, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == directory {
			return err
		}
		if strings.HasPrefix(strings.ToLower(entry.Name()), ".env") {
			return denied(".env")
		}
		if err := rejectLinks(path); err != nil {
			return err
		}
		if path == data {
			return fs.SkipDir
		}
		if entry.IsDir() {
			return nil
		}
		relative, err := filepath.Rel(directory, path)
		if err != nil || !members[strings.ToLower(filepath.ToSlash(relative))] {
			return denied("undeclared file")
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, file := range m.Files {
		target := filepath.Join(directory, filepath.FromSlash(file.Path))
		info, err := os.Stat(target)
		if err != nil {
			return err
		}
		sum, err := hashFile(target)
		if err != nil || uint64(info.Size()) != file.Size || sum != file.Sha256 {
			return denied("integrity")
		}
		if !strings.EqualFold(filepath.Ext(file.Path), ".exe") {
			continue
		}
		if err := verifyPE(target); err != nil {
			return err
		}
		sidecar, err := files.Read(target+".sha256", 4096)
		if err != nil || string(sidecar) != file.Sha256+"  "+filepath.Base(target)+"\n" {
			return denied("sidecar")
		}
	}
	return nil
}

func hashFile(path string) (string, error) {
	if err := rejectLinks(path); err != nil {
		return "", err
	}
	file, err := files.OpenShared(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// verifyPE exige un PE de Windows x64.
func verifyPE(path string) error {
	file, err := files.OpenShared(path)
	if err != nil {
		return err
	}
	defer file.Close()
	var header [64]byte
	if _, err := io.ReadFull(file, header[:]); err != nil || string(header[:2]) != "MZ" {
		return denied("no MZ header")
	}
	var signature [6]byte
	if _, err := file.ReadAt(signature[:], int64(binary.LittleEndian.Uint32(header[60:]))); err != nil ||
		string(signature[:]) != "PE\x00\x00\x64\x86" {
		return denied("not Windows x64")
	}
	return nil
}

// UI verifica la instalación activa y devuelve el ejecutable de la interfaz.
// Nunca se arranca antes de que esto pase.
func UI(generation string) (string, error) {
	root := Root(generation)
	raw, err := document(filepath.Join(root, "state.json"))
	if err != nil {
		return "", errors.Join(errDenied, err)
	}
	var state struct {
		Schema   uint32          `json:"schema"`
		Product  string          `json:"product"`
		Channel  string          `json:"channel"`
		Active   generationRef   `json:"active"`
		Previous json.RawMessage `json:"previous"`
	}
	if err := strict.Unmarshal(withoutBOM(raw), &state); err != nil || state.Previous == nil ||
		state.Schema != 1 || state.Product != "vantare-native" || !channelName.MatchString(state.Channel) ||
		!sameDirectory(filepath.Join(root, "generations", state.Active.Generation), generation) {
		return "", denied("state")
	}
	m, err := readManifest(generation, state.Active, state.Channel)
	if err != nil {
		return "", err
	}
	if err := rejectLinks(filepath.Join(generation, "data")); err != nil {
		return "", err
	}
	if info, err := os.Stat(filepath.Join(generation, "data")); err != nil || !info.IsDir() {
		return "", denied("data")
	}
	for _, required := range []string{"bin/vantare-hub.exe", "hub-ui/vantare-hub-ui.exe", "hub-ui/resources/app.asar"} {
		if !slices.ContainsFunc(m.Files, func(f member) bool { return f.Path == required }) {
			return "", denied(required)
		}
	}
	if err := m.installed(generation); err != nil {
		return "", err
	}
	return Canonical(filepath.Join(generation, "hub-ui", "vantare-hub-ui.exe"))
}
