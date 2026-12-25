package preview

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/studio"
	"vantare/core/internal/ipc"
)

// sim es el enlace con el núcleo: si hay simulador y sus fotos guardadas.
type sim struct {
	connected bool
	frames    []module.LiveFrame
	asked     int
}

func (s *sim) SourceConnected(time.Time) bool { return s.connected }
func (s *sim) LiveFrames(time.Time) []module.LiveFrame {
	s.asked++
	return s.frames
}

type lived struct {
	screen
	sim     *sim
	onTrack bool
	plan    ipc.CatalogAccess
	now     time.Time
}

func (h *lived) Core() any      { return h.sim }
func (h *lived) Now() time.Time { return h.now }
func (h *lived) Policy() any    { return ipc.Policy{Catalog: h.plan} }
func (h *lived) Status() module.CoreStatus {
	s := h.screen.Status()
	s.Live = h.onTrack
	return s
}

// design es el diseño de Studio: cada id es el tipo de su widget, con el
// bloqueo de los de verdad.
type design struct{}

func (design) PreviewSettings(h module.Host, id, _ string) (studio.WidgetKind, []byte, error) {
	kind := studio.WidgetKind(id)
	if !kind.Info(studio.Access(h)).Allowed {
		return "", nil, module.ErrDenied
	}
	return kind, []byte("{}"), nil
}

func frames(at ...int) (out []module.LiveFrame) {
	for i, ms := range at {
		s := domain.DefaultSnapshot()
		s.Sequence = uint64(i + 1)
		out = append(out, module.LiveFrame{At: time.Unix(100, 0).Add(time.Duration(ms) * time.Millisecond), Snapshot: &s})
	}
	return out
}

func liveSetup() (*Module, *painter, *lived) {
	p := &painter{}
	h := &lived{screen: screen{denying: denying{account: "a"}, got: map[uint32]string{}},
		sim: &sim{connected: true, frames: frames(0, 900, 2500)}, plan: ipc.CatalogAccessPro, now: time.Unix(200, 0)}
	return &Module{Studio: design{}, Capturer: p, Fixtures: fixtures}, p, h
}

func render(kind, scene string) json.RawMessage {
	return json.RawMessage(`{"method":"preview.render","target":{"kind":"instance","id":"` + kind +
		`","baseRevision":"0000000000000000000000000000000000000000000000000000000000000000"},"scene":"` + scene + `","scale":"1"}`)
}

func available(t *testing.T, m *Module, h module.Host) bool {
	t.Helper()
	v, err := m.Request(h, 99, "preview.live", json.RawMessage(`{"method":"preview.live"}`))
	if err != nil {
		t.Fatal(err)
	}
	return v.(module.Value[Source]).Value.Available
}

func finish(t *testing.T, m *Module, h module.Host) {
	t.Helper()
	if err := m.Tick(h); err != nil {
		t.Fatal(err)
	}
}

func TestLivePhotosTakeTheCoreSequenceAndAreNeverCached(t *testing.T) {
	m, p, h := liveSetup()
	if !available(t, m, h) || h.sim.asked != 0 {
		t.Fatal("preguntar si hay simulador no enciende las fotos completas")
	}
	for i := range uint32(2) {
		if _, err := m.Request(h, i+1, "preview.render", render("delta-trace", "live")); err != module.ErrLater {
			t.Fatal(err)
		}
		finish(t, m, h)
		if h.got[i+1] != "delta-trace" {
			t.Fatal(h.got)
		}
	}
	if len(p.jobs) != 2 || len(m.done) != 0 {
		t.Fatalf("en vivo no se guarda: %d capturas, %d guardadas", len(p.jobs), len(m.done))
	}
	job := p.jobs[0]
	if job.Basic || len(job.Snapshots) != 3 || !slices.Equal(job.Times, []int64{0, 900, 2500}) {
		t.Fatalf("%v %v %d", job.Basic, job.Times, len(job.Snapshots))
	}
	for i, data := range job.Snapshots {
		if s, err := ipc.SnapshotFromSavedJSON(data); err != nil || s.Sequence != uint64(i+1) {
			t.Fatal(s.Sequence, err)
		}
	}
	dir := t.TempDir()
	if err := job.write(dir); err != nil {
		t.Fatal(err)
	}
	if rows, _ := os.ReadFile(filepath.Join(dir, "sequence.tsv")); string(rows) != "0\t0.json\n900\t1.json\n2500\t2.json\n" {
		t.Fatalf("tiempos reales: %q", rows)
	}
}

// Cada foto completa va a disco: la historia, solo para quien la dibuja.
func TestLiveSendsOnlyTheLastPhotoToWidgetsWithoutHistory(t *testing.T) {
	m, p, h := liveSetup()
	if _, err := m.Request(h, 1, "preview.render", render("delta", "live")); err != module.ErrLater {
		t.Fatal(err)
	}
	job := p.jobs[0]
	if len(job.Snapshots) != 1 || !slices.Equal(job.Times, []int64{0}) {
		t.Fatal(len(job.Snapshots), job.Times)
	}
	if s, err := ipc.SnapshotFromSavedJSON(job.Snapshots[0]); err != nil || s.Sequence != 3 {
		t.Fatal("no es la última", err)
	}
}

func TestLiveWithoutDataAndWhenTheSimCloses(t *testing.T) {
	m, p, h := liveSetup()
	h.sim.connected = false
	if available(t, m, h) {
		t.Fatal("sin simulador")
	}
	noDemo := func(err error) bool {
		fail, ok := err.(*module.Error)
		return ok && fail.Data == (reason{NoDemo})
	}
	if _, err := m.Request(h, 1, "preview.render", render("delta", "live")); !noDemo(err) || len(p.jobs) != 0 {
		t.Fatal(err)
	}
	// Recién encendido: espera a la primera foto completa.
	h.sim.connected, h.sim.frames = true, nil
	if _, err := m.Request(h, 2, "preview.render", render("delta", "live")); err != module.ErrLater {
		t.Fatal(err)
	}
	finish(t, m, h)
	if len(p.jobs) != 0 || len(h.got) != 0 {
		t.Fatal("aún no hay datos", h.got)
	}
	h.sim.frames = frames(0)
	finish(t, m, h) // empieza
	finish(t, m, h) // entrega
	if h.got[2] != "delta" {
		t.Fatal(h.got)
	}
	// Se cierra mientras espera la primera.
	h.sim.frames = nil
	if _, err := m.Request(h, 3, "preview.render", render("delta", "live")); err != module.ErrLater {
		t.Fatal(err)
	}
	h.sim.connected = false
	finish(t, m, h)
	if h.got[3] != "error" || len(m.waiting) != 0 || len(p.jobs) != 1 {
		t.Fatal(h.got)
	}
	// Y si nunca llega, no se queda esperando.
	h.sim.connected = true
	if _, err := m.Request(h, 4, "preview.render", render("delta", "live")); err != module.ErrLater {
		t.Fatal(err)
	}
	h.now = h.now.Add(liveWait)
	finish(t, m, h)
	if h.got[4] != "error" || len(m.waiting) != 0 {
		t.Fatal(h.got)
	}
}

func TestLiveOnlyForADesignInstanceAndAlsoOnTrack(t *testing.T) {
	m, p, h := liveSetup()
	catalogLive := json.RawMessage(`{"method":"preview.render","target":{"kind":"catalog","widget":"delta"},"scene":"live","scale":"1"}`)
	if _, err := m.Request(h, 1, "preview.render", catalogLive); err != module.ErrRejected {
		t.Fatal("el catálogo sigue de ejemplo", err)
	}
	h.onTrack = true
	if _, err := m.Request(h, 2, "preview.render", render("delta", "demo")); err != module.ErrDenied {
		t.Fatal("de ejemplo no se pinta en pista", err)
	}
	if _, err := m.Request(h, 3, "preview.render", render("delta", "live")); err != module.ErrLater {
		t.Fatal(err)
	}
	finish(t, m, h)
	if h.got[3] != "delta" || len(p.jobs) != 1 {
		t.Fatal(h.got)
	}
}

func TestLiveShowsNoMoreThanTheTrackWithoutPaying(t *testing.T) {
	m, p, h := liveSetup()
	h.plan = ipc.CatalogAccessFree
	if _, err := m.Request(h, 1, "preview.render", render("radar", "live")); err != module.ErrDenied || len(p.jobs) != 0 {
		t.Fatal("un widget de pago no se pinta", err)
	}
	if _, err := m.Request(h, 2, "preview.render", render("fuel-strategy", "live")); err != module.ErrLater {
		t.Fatal(err)
	}
	if job := p.jobs[0]; !job.Basic || !slices.Contains(Arguments("d", job), "--completo") {
		t.Fatal("sin pagar, solo lo básico")
	}
	finish(t, m, h)
	// Pro lo ve entero; si deja de serlo a media foto, la entera no sale.
	h.plan = ipc.CatalogAccessPro
	if _, err := m.Request(h, 3, "preview.render", render("fuel-strategy", "live")); err != module.ErrLater {
		t.Fatal(err)
	}
	if p.jobs[1].Basic || slices.Contains(Arguments("d", p.jobs[1]), "--completo") {
		t.Fatal("con Pro, entero")
	}
	h.plan = ipc.CatalogAccessFree
	finish(t, m, h)
	if h.got[3] != "error" || p.Busy() {
		t.Fatal(h.got)
	}
}

// Rune no sabe pintar solo lo básico: nunca hace de reserva.
func TestTheBasicPhotoNeverGoesToRune(t *testing.T) {
	job := Job{Kind: "fuel-strategy", Scale: "1", Settings: []byte("{}"), Basic: true}
	for _, motor := range []string{"half", "unsupported"} {
		p, now := programs(t, Motor, Rune), time.Now()
		p.extra = []string{"PREVIEW_MOTOR=" + motor, "PREVIEW_CHILD=ok"}
		for range 2 {
			if err := p.Start(job, now); err != nil {
				if p.skip["fuel-strategy"] == nil && motor != "unsupported" {
					t.Fatal(err)
				}
				continue
			}
			if img, fail := wait(t, p, now); fail == "" || img != (Image{}) || p.Busy() {
				t.Fatalf("%s: %+v %q", motor, img, fail)
			}
		}
	}
	p := programs(t, Rune)
	if err := p.Start(job, time.Now()); err == nil || p.Busy() {
		t.Fatal("sin motor no hay foto", err)
	}
}
