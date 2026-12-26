// Package updates: proyección informativa de lo instalado. Quien aplica las
// actualizaciones es el supervisor que ya existe.
package updates

import (
	_ "embed"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"vantare/core/internal/hubhost/install"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/launcher"
)

const (
	maxStatusText   = 8192
	maxShortVersion = 32
	maxStatusState  = 64
	maxNews         = 256
	maxTag          = 128
	maxTitle        = 512

	pollEvery = 2 * time.Second
)

// InstallationState: development, installed o invalid.
type InstallationState string

const (
	Development InstallationState = "development"
	Installed   InstallationState = "installed"
	Invalid     InstallationState = "invalid"
)

// BetaStatus es update-status.json, que escribe el actualizador.
type BetaStatus struct {
	Schema          uint32  `json:"schema"`
	State           string  `json:"state"`
	Message         string  `json:"message"`
	Version         string  `json:"version"`
	Notes           string  `json:"notes" strict:"default"`
	RejectedVersion *string `json:"rejectedVersion"`
}

func (b *BetaStatus) readyFor(installed string) bool {
	return b.Schema == 1 && b.State == "ready" && strings.TrimSpace(b.Version) != "" && b.Version != installed
}

type ReleaseNote struct {
	SchemaVersion uint32 `json:"schemaVersion"`
	Tag           string `json:"tag"`
	Channel       string `json:"channel"`
	Title         string `json:"title"`
	Summary       string `json:"summary"`
	Kind          string `json:"kind"`
}

type View struct {
	Installation        InstallationState `json:"installation"`
	Version             string            `json:"version"`
	Channel             string            `json:"channel"`
	Previous            bool              `json:"previous"`
	Beta                *BetaStatus       `json:"beta"`
	RegistrationWarning *string           `json:"registrationWarning"`
	News                []ReleaseNote     `json:"news"`
	RestartAvailable    bool              `json:"restartAvailable"`
}

func local(path string) bool {
	return filepath.IsAbs(path) && !strings.HasPrefix(path, `\`) && !strings.HasPrefix(path, "//")
}

func readStatus(path string, limit int64, v any) bool {
	if !local(path) {
		return false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return false
	}
	f, err := files.OpenShared(path)
	if err != nil {
		return false
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	return err == nil && int64(len(raw)) <= limit && strict.Unmarshal(raw, v) == nil
}

func readBeta(root string) *BetaStatus {
	var s BetaStatus
	if !readStatus(filepath.Join(root, "update-status.json"), 64*1024, &s) || s.Schema != 1 ||
		len(s.Message) > maxStatusText || len(s.Notes) > maxStatusText || len(s.State) > maxStatusState ||
		len(s.Version) > maxShortVersion || (s.RejectedVersion != nil && len(*s.RejectedVersion) > maxShortVersion) {
		return nil
	}
	return &s
}

func readRegistration(root string) *string {
	var s struct {
		Schema  uint32 `json:"schema"`
		State   string `json:"state"`
		Message string `json:"message"`
	}
	if !readStatus(filepath.Join(root, "registration-status.json"), 16*1024, &s) || s.Schema != 1 ||
		s.State != "warning" || s.Message == "" || len(s.Message) > maxStatusText {
		return nil
	}
	return &s.Message
}

// Copia de native/resources/customer-news.json; una prueba los compara.
//
//go:embed customer-news.json
var customerNews []byte

// news son todas las notas con su canal: qué canales se enseñan depende de si
// quien mira es tester, y eso lo sabe la pantalla.
func news() []ReleaseNote {
	var all []ReleaseNote
	out := []ReleaseNote{}
	if json.Unmarshal(customerNews, &all) != nil {
		return out
	}
	for _, n := range all {
		if (n.Channel == "master" || n.Channel == "testers" || n.Channel == "nightly") &&
			len(out) < maxNews && n.SchemaVersion == 1 && (n.Kind == "Nuevo" || n.Kind == "Mejora" || n.Kind == "Arreglo") &&
			len(n.Tag) <= maxTag && len(n.Title) <= maxTitle && len(n.Summary) <= maxStatusText {
			out = append(out, n)
		}
	}
	return out
}

// Reader mira una vez lo instalado y en cada View relee el estado preparado.
type Reader struct {
	view                    View
	installedRoot, betaRoot string
}

// NewReader: executable vacío es una instalación no válida; version y channel
// son los fijados al compilar.
func NewReader(executable, betaRoot, version, channel string) *Reader {
	if !local(betaRoot) {
		betaRoot = ""
	}
	r := &Reader{view: View{Installation: Development, Version: version, Channel: channel}, betaRoot: betaRoot}
	if executable == "" {
		r.view.Installation = Invalid
	} else {
		r.inspect(executable)
	}
	r.view.News = news()
	return r
}

func (r *Reader) inspect(executable string) {
	bin := filepath.Dir(executable)
	if filepath.Base(bin) != "bin" {
		return
	}
	pkg := filepath.Dir(bin)
	installed := filepath.Base(filepath.Dir(pkg)) == "generations"
	if !installed {
		if _, err := os.Stat(filepath.Join(pkg, "manifest.json")); err != nil {
			return
		}
	}
	r.view.Installation = Invalid
	if !installed {
		if m, _, err := install.ReadManifest(filepath.Join(pkg, "manifest.json")); err == nil {
			r.present(m)
		}
		return
	}
	root := filepath.Dir(filepath.Dir(pkg))
	if !local(root) {
		return
	}
	i, err := install.Inspect(root)
	if err != nil || i.Generation != filepath.Base(pkg) {
		return
	}
	r.view.Previous = i.Previous
	r.installedRoot = root
	r.present(i.Manifest)
}

func (r *Reader) present(m *install.Manifest) {
	r.view.Installation = Installed
	r.view.Version = m.Version
	r.view.Channel = m.Channel
}

// View es el estado actual.
func (r *Reader) View() View {
	v := r.view
	if r.betaRoot == "" {
		return v
	}
	v.Beta = readBeta(r.betaRoot)
	v.RegistrationWarning = readRegistration(r.betaRoot)
	if r.installedRoot != "" {
		a, errA := filepath.EvalSymlinks(r.installedRoot)
		b, errB := filepath.EvalSymlinks(r.betaRoot)
		v.RestartAvailable = errA == nil && errB == nil && strings.EqualFold(a, b) && v.Beta != nil && v.Beta.readyFor(v.Version)
	}
	return v
}

type accepted struct {
	Accepted bool `json:"accepted"`
}

// Module atiende updates.* y el tema "updates".
type Module struct {
	// Open crea el lector; se llama la primera vez que hace falta y otra vez
	// justo antes de pedir el reinicio.
	Open func() *Reader
	// GameOpen dice si LMU está abierto: entonces no se reinicia para instalar.
	GameOpen func() bool
	reader   *Reader
	last     time.Time
}

// New usa el ejecutable en curso y VANTARE_BETA_ROOT.
func New(version, channel string) *Module {
	return &Module{GameOpen: func() bool {
		open, err := launcher.LMUOpen(launcher.DefaultDocument())
		return err == nil && open
	}, Open: func() *Reader {
		executable, err := os.Executable()
		if err != nil {
			executable = ""
		}
		return NewReader(executable, os.Getenv("VANTARE_BETA_ROOT"), version, channel)
	}}
}

func (*Module) Methods() []string { return []string{"updates.get", "updates.restart"} }
func (*Module) Topics() []string  { return []string{"updates"} }

func (m *Module) view() View {
	if m.reader == nil {
		m.reader = m.Open()
	}
	return m.reader.View()
}

func (m *Module) Request(h module.Host, _ uint32, method string, params json.RawMessage) (any, error) {
	if err := module.Decode(params, &struct{}{}, "method"); err != nil {
		return nil, err
	}
	if method == "updates.get" {
		return module.ValueOf(m.view()), nil
	}
	// Se vuelve a comprobar la generación activa y lo preparado justo antes.
	// El anfitrión dice si ya hay un cierre pendiente (puede cancelarse).
	// Reiniciar corta la sesión del simulador: tampoco en el garaje.
	ok := !h.Closing() && !h.Status().Session && (m.GameOpen == nil || !m.GameOpen()) &&
		m.Open().View().RestartAvailable
	if ok {
		h.Post(func(h module.Host) error { return h.RequestClose(module.CloseRestart) })
	} else {
		h.Observed().Note("updates", module.ErrDenied)
	}
	return accepted{ok}, nil
}

func (m *Module) Subscribe(module.Host, string) error {
	m.last = time.Time{}
	return nil
}

func (m *Module) Tick(h module.Host) error {
	if !h.Subscribed("updates") || (!m.last.IsZero() && h.Now().Sub(m.last) < pollEvery) {
		return nil
	}
	m.last = h.Now()
	return h.Emit("updates", module.ValueOf(m.view()))
}
