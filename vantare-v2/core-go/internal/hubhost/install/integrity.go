package install

// Copia de la lectura y verificación de Installation (native/installer): la
// interfaz es parte del mismo inventario autenticado que bin/.

import (
	"bytes"
	"context"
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
	"sync"
	"sync/atomic"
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

// Manifest es el inventario de una generación o de un paquete suelto.
type Manifest struct {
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

// ReadManifest lee un manifiesto y devuelve su huella. Las reglas son las
// mismas para un paquete suelto y para una generación instalada.
func ReadManifest(path string) (*Manifest, string, error) {
	raw, err := document(path)
	if err != nil {
		return nil, "", err
	}
	var m Manifest
	if err := strict.Unmarshal(withoutBOM(raw), &m); err != nil {
		return nil, "", denied("manifest")
	}
	if m.Schema != 1 || m.Product != "vantare-native" || !m.Candidate || m.Architecture != "windows-x64" ||
		!channelName.MatchString(m.Channel) || m.DataSchema != "opaque-v1" || !strict.LowerHex(m.SourceSha, 40) ||
		m.BuildProfile != "Debug" && m.BuildProfile != "Release" || m.Engine != nil && *m.Engine != 1 && *m.Engine != 2 ||
		!validVersion(m.Version) || len(m.Files) == 0 {
		return nil, "", denied("manifest")
	}
	names := map[string]bool{}
	for _, file := range m.Files {
		name := strings.ToLower(file.Path)
		if !safeMember(file.Path) || names[name] || !strict.LowerHex(file.Sha256, 64) {
			return nil, "", denied("inventory")
		}
		names[name] = true
	}
	sum := sha256.Sum256(raw)
	return &m, hex.EncodeToString(sum[:]), nil
}

// bound es el manifiesto de la generación que el estado nombra, con su huella,
// su canal y su carpeta de datos.
func bound(directory string, reference generationRef, channel string) (*Manifest, error) {
	if !strict.LowerHex(reference.Generation, 32) || reference.ManifestSha256 == nil || !strict.LowerHex(*reference.ManifestSha256, 64) {
		return nil, denied("reference")
	}
	m, sum, err := ReadManifest(filepath.Join(directory, "manifest.json"))
	if err != nil {
		return nil, err
	}
	if m.Channel != channel || *reference.ManifestSha256 != sum {
		return nil, denied("manifest")
	}
	data := filepath.Join(directory, "data")
	if err := rejectLinks(data); err != nil {
		return nil, err
	}
	if info, err := os.Stat(data); err != nil || !info.IsDir() {
		return nil, denied("data")
	}
	return m, nil
}

func validVersion(version string) bool {
	parts := strings.Split(version, ".")
	return len(parts) == 3 && !slices.ContainsFunc(parts, func(p string) bool {
		n, err := strconv.ParseUint(p, 10, 16)
		return err != nil || strconv.FormatUint(n, 10) != p
	})
}

// listed: en la generación no hay nada que el manifiesto no nombre, fuera de
// sus datos.
func (m *Manifest) listed(directory string) error {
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
	return err
}

// verifyWorkers acota los archivos que se comprueban a la vez: puede haber un
// juego en marcha.
const verifyWorkers = 4

// verify comprueba además el contenido de cada archivo. El error es siempre el
// del primer archivo malo según el manifiesto, acabe cuando acabe.
func (m *Manifest) verify(ctx context.Context, directory string) error {
	if err := m.listed(directory); err != nil {
		return err
	}
	// Los índices se reparten en orden y todo el repartido se termina: tras un
	// fallo no se empieza otro, y los anteriores a él ya tienen dueño.
	failures := make([]error, len(m.Files))
	var next atomic.Int64
	var failed atomic.Bool
	var workers sync.WaitGroup
	for range verifyWorkers {
		workers.Go(func() {
			for !failed.Load() && ctx.Err() == nil {
				i := int(next.Add(1)) - 1
				if i >= len(m.Files) {
					return
				}
				if failures[i] = m.Files[i].verify(ctx, directory); failures[i] != nil {
					failed.Store(true)
				}
			}
		})
	}
	workers.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, err := range failures {
		if err != nil {
			return err
		}
	}
	return nil
}

func (f member) verify(ctx context.Context, directory string) error {
	target := filepath.Join(directory, filepath.FromSlash(f.Path))
	info, err := os.Stat(target)
	if err != nil {
		return err
	}
	sum, err := hashFile(ctx, target)
	if err != nil || uint64(info.Size()) != f.Size || sum != f.Sha256 {
		return denied("integrity")
	}
	if !strings.EqualFold(filepath.Ext(f.Path), ".exe") {
		return nil
	}
	if err := verifyPE(target); err != nil {
		return err
	}
	sidecar, err := files.Read(target+".sha256", 4096)
	if err != nil || string(sidecar) != f.Sha256+"  "+filepath.Base(target)+"\n" {
		return denied("sidecar")
	}
	return nil
}

// interruptible corta la lectura de un archivo grande al cancelar.
type interruptible struct {
	ctx  context.Context
	from io.Reader
}

func (r interruptible) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.from.Read(buffer)
}

func hashFile(ctx context.Context, path string) (string, error) {
	if err := rejectLinks(path); err != nil {
		return "", err
	}
	file, err := files.OpenShared(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, interruptible{ctx, file}); err != nil {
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

type state struct {
	Schema   uint32          `json:"schema"`
	Product  string          `json:"product"`
	Channel  string          `json:"channel"`
	Active   generationRef   `json:"active"`
	Previous json.RawMessage `json:"previous"`
}

func readState(root string) (state, error) {
	var s state
	raw, err := document(filepath.Join(root, "state.json"))
	if err != nil {
		return s, errors.Join(errDenied, err)
	}
	if err := strict.Unmarshal(withoutBOM(raw), &s); err != nil || s.Previous == nil ||
		s.Schema != 1 || s.Product != "vantare-native" || !channelName.MatchString(s.Channel) {
		return s, denied("state")
	}
	return s, nil
}

// Installation es lo que la pantalla de actualizaciones enseña: la generación
// activa y si hay una anterior utilizable. No comprueba contenidos.
type Installation struct {
	Manifest   *Manifest
	Generation string
	Previous   bool
}

// Inspect lee la instalación de root.
func Inspect(root string) (Installation, error) {
	out := Installation{}
	s, err := readState(root)
	if err != nil {
		return out, err
	}
	usable := func(reference generationRef) (*Manifest, error) {
		directory := filepath.Join(root, "generations", reference.Generation)
		m, err := bound(directory, reference, s.Channel)
		if err != nil {
			return nil, err
		}
		return m, m.listed(directory)
	}
	if out.Manifest, err = usable(s.Active); err != nil {
		return out, err
	}
	out.Generation = s.Active.Generation
	var previous generationRef
	if string(s.Previous) != "null" && strict.Unmarshal(s.Previous, &previous) == nil && previous.Generation != out.Generation {
		_, err := usable(previous)
		out.Previous = err == nil
	}
	return out, nil
}

// UI verifica la generación activa entera y da el ejecutable de la interfaz.
func UI(generation string) (string, error) {
	root := Root(generation)
	s, err := readState(root)
	if err != nil {
		return "", err
	}
	if !sameDirectory(filepath.Join(root, "generations", s.Active.Generation), generation) {
		return "", denied("state")
	}
	m, err := bound(generation, s.Active, s.Channel)
	if err != nil {
		return "", err
	}
	for _, required := range []string{"bin/vantare-hub.exe", "hub-ui/vantare-hub-ui.exe", "hub-ui/resources/app.asar"} {
		if !slices.ContainsFunc(m.Files, func(f member) bool { return f.Path == required }) {
			return "", denied(required)
		}
	}
	if err := m.verify(context.Background(), generation); err != nil {
		return "", err
	}
	return Canonical(filepath.Join(generation, "hub-ui", "vantare-hub-ui.exe"))
}
