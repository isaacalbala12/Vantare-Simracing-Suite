package updates

// Lectura, sin escribir nada, de la instalación que deja el Setup
// (native/installer/src/engine/installation.rs).

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/ipc/files"
)

type generation struct {
	Generation     string  `json:"generation"`
	ManifestSHA256 *string `json:"manifest_sha256"`
}

type installState struct {
	Schema  uint32     `json:"schema"`
	Product string     `json:"product"`
	Channel string     `json:"channel"`
	Active  generation `json:"active"`
}

type manifest struct {
	Schema       uint32 `json:"schema"`
	Product      string `json:"product"`
	Candidate    bool   `json:"candidate"`
	Architecture string `json:"architecture"`
	Version      string `json:"version"`
	Channel      string `json:"channel"`
	DataSchema   string `json:"data_schema"`
	SourceSHA    string `json:"source_sha"`
	SourceDirty  bool   `json:"source_dirty"`
	BuildProfile string `json:"build_profile"`
	Files        []struct {
		Path   string `json:"path"`
		Size   uint64 `json:"size"`
		SHA256 string `json:"sha256"`
	} `json:"files"`
	Engine *uint32 `json:"engine"`

	sha256 string
}

type installation struct {
	manifest   manifest
	generation string
	previous   bool // hay una versión anterior utilizable
}

var errInstall = errors.New("instalación no válida")

func isHex(s string, n int) bool {
	return len(s) == n && !strings.ContainsFunc(s, func(r rune) bool {
		return (r < '0' || r > '9') && (r < 'a' || r > 'f')
	})
}

func knownChannel(c string) bool {
	return c == "nightly" || c == "testers" || c == "master" || c == "beta"
}

// rejectLinks no admite enlaces ni puntos de reanálisis en ningún antecesor.
func rejectLinks(path string) error {
	for {
		if info, err := os.Lstat(path); err == nil && info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			return errInstall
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
	f, err := files.OpenShared(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, errInstall
	}
	raw, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil || len(raw) > 65536 {
		return nil, errInstall
	}
	return raw, nil
}

func noBOM(raw []byte) []byte {
	if len(raw) >= 3 && string(raw[:3]) == "\xef\xbb\xbf" {
		return raw[3:]
	}
	return raw
}

func safeMember(path string) bool {
	if strings.EqualFold(path, "manifest.json") {
		return false
	}
	for segment := range strings.SplitSeq(path, "/") {
		stem, _, _ := strings.Cut(segment, ".")
		stem = strings.ToUpper(stem)
		if stem == "CON" || stem == "PRN" || stem == "AUX" || stem == "NUL" || strings.EqualFold(segment, "data") ||
			(len(stem) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) && stem[3] >= '1' && stem[3] <= '9') {
			return false
		}
		for part := range strings.SplitSeq(segment, ".") {
			if part == "" || strings.ContainsFunc(part, func(r rune) bool {
				return r != '_' && r != '-' && (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z')
			}) {
				return false
			}
		}
	}
	return true
}

func validVersion(v string) bool {
	parts := strings.Split(v, ".")
	return len(parts) == 3 && !slices.ContainsFunc(parts, func(p string) bool {
		_, err := strconv.ParseUint(p, 10, 16)
		return err != nil || (len(p) > 1 && p[0] == '0')
	})
}

func readManifest(path string) (manifest, error) {
	var m manifest
	raw, err := document(path)
	if err != nil {
		return m, err
	}
	if err := strict.Unmarshal(noBOM(raw), &m); err != nil {
		return m, err
	}
	if !validVersion(m.Version) || m.Schema != 1 || m.Product != "vantare-native" || !m.Candidate ||
		m.Architecture != "windows-x64" || !knownChannel(m.Channel) || m.DataSchema != "opaque-v1" ||
		!isHex(m.SourceSHA, 40) || (m.BuildProfile != "Debug" && m.BuildProfile != "Release") ||
		(m.Engine != nil && *m.Engine != 1 && *m.Engine != 2) || len(m.Files) == 0 {
		return m, errInstall
	}
	names := make(map[string]bool, len(m.Files))
	for _, f := range m.Files {
		name := strings.ToLower(f.Path)
		if !safeMember(f.Path) || names[name] || !isHex(f.SHA256, 64) {
			return m, errInstall
		}
		names[name] = true
	}
	sum := sha256.Sum256(raw)
	m.sha256 = hex.EncodeToString(sum[:])
	return m, nil
}

// bound exige que el manifiesto sea el que nombra la referencia y sus
// archivos, los únicos de la generación (fuera de data).
func bound(root string, ref generation, channel string) (manifest, error) {
	var m manifest
	if !isHex(ref.Generation, 32) || ref.ManifestSHA256 == nil || !isHex(*ref.ManifestSHA256, 64) {
		return m, errInstall
	}
	dir := filepath.Join(root, "generations", ref.Generation)
	m, err := readManifest(filepath.Join(dir, "manifest.json"))
	if err != nil || m.sha256 != *ref.ManifestSHA256 || m.Channel != channel {
		return m, errInstall
	}
	data := filepath.Join(dir, "data")
	if info, err := os.Stat(data); err != nil || !info.IsDir() || rejectLinks(data) != nil {
		return m, errInstall
	}
	return m, nil
}

func (m *manifest) onlyListed(dir string) error {
	members := make(map[string]bool, len(m.Files))
	for _, f := range m.Files {
		members[strings.ToLower(f.Path)] = true
	}
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == dir {
			return err
		}
		if strings.HasPrefix(strings.ToLower(d.Name()), ".env") || d.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			return errInstall
		}
		relative, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if relative == "data" {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		name := strings.ToLower(filepath.ToSlash(relative))
		if !d.IsDir() && name != "manifest.json" && !members[name] {
			return errInstall
		}
		return nil
	})
}

func readInstallation(root string) (installation, error) {
	var out installation
	raw, err := document(filepath.Join(root, "state.json"))
	if err != nil {
		return out, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(noBOM(raw), &fields); err != nil {
		return out, err
	}
	previous, present := fields["previous"]
	if !present {
		return out, errInstall
	}
	delete(fields, "previous")
	rest, err := json.Marshal(fields)
	if err != nil {
		return out, err
	}
	var state installState
	if err := strict.Unmarshal(rest, &state); err != nil {
		return out, err
	}
	if state.Schema != 1 || state.Product != "vantare-native" || !knownChannel(state.Channel) {
		return out, errInstall
	}
	if out.manifest, err = bound(root, state.Active, state.Channel); err != nil {
		return out, err
	}
	out.generation = state.Active.Generation
	if err := out.manifest.onlyListed(filepath.Join(root, "generations", out.generation)); err != nil {
		return out, err
	}
	var ref generation
	if string(previous) != "null" && strict.Unmarshal(previous, &ref) == nil && ref.Generation != out.generation {
		if m, err := bound(root, ref, state.Channel); err == nil {
			out.previous = m.onlyListed(filepath.Join(root, "generations", ref.Generation)) == nil
		}
	}
	return out, nil
}
