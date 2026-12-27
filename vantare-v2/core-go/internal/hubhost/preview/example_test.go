package preview

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/studio"
	"vantare/core/internal/ipc"
)

const fixtures = "../../../../native/ui/fixtures"

// Todos los widgets tienen datos, van en el paquete y son fotos que valen.
func TestEveryWidgetHasPackagedExampleData(t *testing.T) {
	inventory, err := os.ReadFile("../../../../native/packaging/public-inventory.json")
	if err != nil {
		t.Fatal(err)
	}
	var packaged struct {
		Resources []string `json:"resources"`
	}
	if json.Unmarshal(inventory, &packaged) != nil {
		t.Fatal("inventario")
	}
	for _, kind := range studio.AllKinds {
		file := string(kind) + "-default.scene.json"
		e, special := examples[kind]
		if special {
			file = e.file
		}
		if !slices.Contains(packaged.Resources, file) {
			t.Errorf("%s: %s no va en el paquete", kind, file)
		}
		frames, fail := exampleFrames(fixtures, kind)
		if fail != nil || (len(frames) > 1) != e.all {
			t.Fatalf("%s: %d fotos, %v", kind, len(frames), fail)
		}
		for i, f := range frames {
			// Ni en lo que se ve ni en lo que no: es la foto de todos los usuarios.
			if kind == "standings" && strings.Contains(string(f), "Albal") {
				t.Error("el ejemplo lleva el nombre de una persona de la casa")
			}
			if _, err := ipc.SnapshotFromSavedJSON(f); err != nil {
				t.Fatalf("%s, foto %d: %v", kind, i, err)
			}
		}
	}
	for kind := range examples {
		if !slices.Contains(studio.AllKinds, kind) {
			t.Errorf("%s no es un widget", kind)
		}
	}
}

func TestBrokenExampleDataIsNoDemo(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "delta-default.scene.json")
	for _, content := range []string{"", "[]", "[", "{", `{"frames":[]}`, "[" + strings.Repeat("{},", 256) + "{}]"} {
		if os.WriteFile(path, []byte(content), 0o600) != nil {
			t.Fatal("escribir")
		}
		if _, fail := exampleFrames(root, "delta"); fail == nil || fail.Data != (reason{NoDemo}) {
			t.Errorf("%.20q: %v", content, fail)
		}
	}
	if _, fail := exampleFrames(filepath.Join(root, "no"), "delta"); fail == nil || fail.Data != (reason{NoDemo}) {
		t.Error(fail)
	}
}

// painter hace cada foto en el sondeo siguiente y apunta qué se le pidió.
type painter struct {
	job   *Job
	jobs  []Job
	fails bool
}

func (p *painter) Busy() bool { return p.job != nil }
func (p *painter) Start(job Job, _ time.Time) error {
	if p.fails {
		return failed(Unavailable)
	}
	p.job, p.jobs = &job, append(p.jobs, job)
	return nil
}
func (p *painter) Cancel() { p.job = nil }
func (p *painter) Poll(time.Time) (Image, bool, *module.Error) {
	img := Image{Width: 1, Height: 1, PNGBase64: string(p.job.Kind)}
	p.job = nil
	return img, true, nil
}

type screen struct {
	denying
	got map[uint32]string
}

func (s *screen) Reply(id uint32, _ string, v any, err error) error {
	s.got[id] = "error"
	if err == nil {
		s.got[id] = v.(module.Value[Image]).Value.PNGBase64
	}
	return nil
}

func catalog(kind string) json.RawMessage {
	return json.RawMessage(`{"method":"preview.render","target":{"kind":"catalog","widget":"` + kind + `"},"scene":"demo","scale":"1"}`)
}

// De una en una y en orden, cada respuesta con la suya; repetida, sin programa.
func TestPhotosAreMadeOneAtATimeAndKept(t *testing.T) {
	p, s := &painter{}, &screen{denying: denying{account: "a"}, got: map[uint32]string{}}
	m := &Module{Capturer: p, Fixtures: fixtures}
	kinds := []string{"delta", "standings", "relative", "delta", "standings"}
	for i, kind := range kinds {
		if _, err := m.Request(s, uint32(i+1), "preview.render", catalog(kind)); err != module.ErrLater {
			t.Fatal(kind, err)
		}
	}
	if len(p.jobs) != 1 {
		t.Fatal("más de una a la vez")
	}
	if _, err := m.Request(s, 9, "preview.render", catalog("delta")); err != module.ErrBusy {
		t.Fatal("la cola no tiene tope", err)
	}
	for range 6 {
		if err := m.Tick(s); err != nil {
			t.Fatal(err)
		}
	}
	for i, kind := range kinds {
		if s.got[uint32(i+1)] != kind {
			t.Fatalf("%d: %q en vez de %q", i+1, s.got[uint32(i+1)], kind)
		}
	}
	if len(p.jobs) != 3 || p.Busy() || len(m.waiting) != 0 {
		t.Fatalf("%d capturas para tres fotos distintas", len(p.jobs))
	}
	v, err := m.Request(s, 10, "preview.render", catalog("relative"))
	if err != nil || v.(module.Value[Image]).Value.PNGBase64 != "relative" || len(p.jobs) != 3 {
		t.Fatal(v, err)
	}
	// Guardada o no, sin permiso no sale.
	s.closing = true
	if _, err := m.Request(s, 11, "preview.render", catalog("relative")); err != module.ErrDenied {
		t.Fatal(err)
	}
}

func TestWaitingPhotosLoseTheirPermissionAndFailAlone(t *testing.T) {
	p, s := &painter{}, &screen{denying: denying{account: "a"}, got: map[uint32]string{}}
	m := &Module{Capturer: p, Fixtures: fixtures}
	ask := func() {
		clear(s.got)
		for i, kind := range []string{"delta", "standings", "relative"} {
			if _, err := m.Request(s, uint32(i+1), "preview.render", catalog(kind)); err != module.ErrLater {
				t.Fatal(err)
			}
		}
	}
	ask()
	s.account = "b"
	if err := m.Tick(s); err != nil || len(s.got) != 3 || s.got[1] != "error" || s.got[3] != "error" || p.Busy() {
		t.Fatal(err, s.got)
	}
	ask()
	if err := m.Closing(s); err != nil || len(s.got) != 3 || p.Busy() || len(m.waiting) != 0 {
		t.Fatal(err, s.got)
	}
	ask()
	p.fails = true
	if err := m.Tick(s); err != nil || s.got[1] != "delta" || s.got[2] != "error" || s.got[3] != "error" {
		t.Fatal(err, s.got)
	}
}

func TestTheCacheTellsSettingsApartAndHasALimit(t *testing.T) {
	base := Job{Kind: "delta", Scale: "1", Settings: []byte("{}"), Snapshots: []json.RawMessage{[]byte("1"), []byte("2")}}
	keys := map[photoKey]bool{keyOf(base): true}
	for _, change := range []func(*Job){
		func(j *Job) { j.Kind = "radar" }, func(j *Job) { j.Scale = "1.5" }, func(j *Job) { j.Settings = []byte(`{"a":1}`) },
		func(j *Job) { j.Snapshots = []json.RawMessage{[]byte("12")} }, func(j *Job) { j.Snapshots = nil },
	} {
		j := base
		change(&j)
		keys[keyOf(j)] = true
	}
	if len(keys) != 6 {
		t.Fatal("dos encargos distintos con la misma clave")
	}
	var c cache
	key := func(i int) photoKey { return photoKey{byte(i), byte(i >> 8)} }
	for i := range cacheImages + 5 {
		c.put(key(i), Image{Width: uint32(i)})
		c.get(key(0)) // la más usada no se va
	}
	if _, kept := c.get(key(0)); len(c) != cacheImages || !kept {
		t.Fatal(len(c), kept)
	}
	if _, old := c.get(key(1)); old {
		t.Fatal("no se va la más vieja")
	}
	big := strings.Repeat("x", cacheBytes/2)
	for i := range 4 {
		c.put(key(1000+i), Image{PNGBase64: big})
	}
	if len(c) != 2 {
		t.Fatal(len(c))
	}
}

func TestASequenceIsWrittenInOrder(t *testing.T) {
	dir := t.TempDir()
	job := Job{Kind: "delta-trace", Scale: "1", Settings: []byte("{}"), Snapshots: []json.RawMessage{[]byte("1"), []byte("2")}}
	if err := job.write(dir); err != nil {
		t.Fatal(err)
	}
	rows, _ := os.ReadFile(filepath.Join(dir, "sequence.tsv"))
	second, _ := os.ReadFile(filepath.Join(dir, "1.json"))
	args := Arguments(dir, job)
	if string(rows) != "0\t0.json\n50\t1.json\n" || string(second) != "2" || args[len(args)-2] != "--sequence" {
		t.Fatalf("%q %q %v", rows, second, args)
	}
}
