// Package report_local exporta un informe local: ni la prosa privada ni rutas
// entran en él.
package report_local

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"

	"vantare/core/internal/hubhost/diagnostics"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/testing"
	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/services"
)

const (
	exportLimit = 64 * 1024
	binaryLimit = 128 * 1024 * 1024
)

// binaries son los nombres fijos del contrato.
var binaries = []string{"vantare-hub.exe", "vantare.exe", "vantare-core.exe", "vantare-overlays.exe",
	"vantare-overlays-rune.exe", "vantare-relativo.exe", "vantare-engineer.exe", "vantare-storage.exe", "vantare-workshop.exe",
	"vantare-grabar-lmu.exe", "vantare-grabar-acc.exe"}

// Binary es el estado de un ejecutable instalado.
type Binary struct {
	Name   string  `json:"name"`
	State  string  `json:"state"` // present, missing, unreadable, unavailable
	Sha256 *string `json:"sha256" strict:"required"`
}

// View es el informe preparado.
type View struct {
	Core         module.LinkState `json:"core"`
	Binaries     []Binary         `json:"binaries"`
	Report       string           `json:"report"`
	PreparedHash string           `json:"preparedHash"`
}

type reply struct {
	Value View `json:"value"`
}

type document struct {
	SchemaVersion        uint32     `json:"schemaVersion"`
	Module               string     `json:"module"`
	PrivateFieldsPresent [4]bool    `json:"privateFieldsPresent"`
	PrivateText          string     `json:"privateText"`
	Diagnostic           diagnostic `json:"diagnostic"`
}

type diagnostic struct {
	SchemaVersion          uint32                   `json:"schemaVersion"`
	Channel                string                   `json:"channel"`
	Version                string                   `json:"version"`
	Os                     string                   `json:"os"`
	Arch                   string                   `json:"arch"`
	Core                   module.LinkState         `json:"core"`
	SectionErrors          []module.DiagnosticEntry `json:"sectionErrors"`
	Binaries               []Binary                 `json:"binaries"`
	UninstrumentedSections [2]string                `json:"uninstrumentedSections"`
}

// prepare proyecta solo lo permitido: ni ajustes ni capacidades de la cuenta.
func prepare(f ipc.ReportFields, observed diagnostics.View, found []Binary) (View, error) {
	if !testing.ValidFields(f) {
		return View{}, module.ErrRejected
	}
	raw, err := jsonx.Marshal(document{1, f.Module,
		[4]bool{f.ActionText != "", f.ExpectedText != "", f.ObservedText != "", f.ContextText != ""},
		"omitted_for_privacy",
		diagnostic{1, diagnostics.Channel(), observed.Version, observed.Os, observed.Arch, observed.Core.Photos,
			observed.Events, found, [2]string{"studio", "analysis"}}})
	var pretty bytes.Buffer
	if err != nil || json.Indent(&pretty, raw, "", "  ") != nil {
		return View{}, module.ErrIO
	}
	if pretty.Len() > exportLimit {
		return View{}, module.ErrRejected
	}
	return View{observed.Core.Photos, found, pretty.String(), services.ContentHash(pretty.Bytes())}, nil
}

type cached struct {
	size     int64
	modified int64
	sha      string
}

// Module atiende report.local*.
type Module struct {
	// Root es la carpeta de los ejecutables; vacía, la del propio anfitrión.
	Root  string
	cache map[string]cached
}

func (*Module) Methods() []string { return []string{"report.localPrepare", "report.localExport"} }
func (*Module) Topics() []string  { return nil }

func hashFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, io.LimitReader(file, binaryLimit+1)); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

// collect mira los nombres fijos; la huella se guarda por tamaño y fecha.
func (m *Module) collect(root string) []Binary {
	if m.cache == nil {
		m.cache = map[string]cached{}
	}
	out := make([]Binary, len(binaries))
	for i, name := range binaries {
		b := &out[i]
		*b = Binary{Name: name, State: "unavailable"}
		if root == "" {
			continue
		}
		path := filepath.Join(root, name)
		info, err := os.Lstat(path)
		if err != nil {
			delete(m.cache, name)
			b.State = "unreadable"
			if os.IsNotExist(err) {
				b.State = "missing"
			}
			continue
		}
		b.State = "unreadable"
		if !info.Mode().IsRegular() || info.Size() > binaryLimit {
			delete(m.cache, name)
			continue
		}
		c, ok := m.cache[name]
		if !ok || c.size != info.Size() || c.modified != info.ModTime().UnixNano() {
			delete(m.cache, name)
			sha, err := hashFile(path)
			if err != nil {
				continue
			}
			c = cached{info.Size(), info.ModTime().UnixNano(), sha}
			m.cache[name] = c
		}
		b.State, b.Sha256 = "present", &c.sha
	}
	return out
}

// Request implementa [module.Module].
func (m *Module) Request(h module.Host, _ uint32, method string, data json.RawMessage) (any, error) {
	var fields struct {
		Fields ipc.ReportFields `json:"fields"`
	}
	var export struct {
		PreparedHash string `json:"preparedHash"`
	}
	var target any = &fields
	if method == "report.localExport" {
		target = &export
	}
	if err := module.Decode(data, target, "method"); err != nil {
		return nil, err
	}
	// Solo Electron abre el diálogo de guardar; nunca llega a los servicios.
	if method == "report.localExport" {
		return nil, module.ErrUnsupported
	}
	if !testing.Allowed(h.Status().Access) {
		return nil, module.ErrDenied
	}
	if !testing.ValidFields(fields.Fields) {
		return nil, module.ErrRejected
	}
	root := m.Root
	if root == "" {
		if exe, err := os.Executable(); err == nil {
			root = filepath.Dir(exe)
		}
	}
	view, err := prepare(fields.Fields, diagnostics.Observe(h, false), m.collect(root))
	if err != nil {
		return nil, err
	}
	return reply{view}, nil
}
