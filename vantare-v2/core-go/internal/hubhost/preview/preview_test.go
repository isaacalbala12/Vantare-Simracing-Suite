package preview

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"vantare/core/internal/hubhost/module"

	"vantare/core/internal/hubhost/corpustest"
)

const png = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAAC0lEQVR4nGNgAAIAAAUAAaW2hJ0AAAAASUVORK5CYII="

func TestCorpus(t *testing.T) {
	for _, m := range corpustest.Messages(t, "preview") {
		var v any
		switch m.Where {
		case "request":
			if m.Name == "preview.live" {
				corpustest.Roundtrip(t, m.Name, m.Body, &struct{}{})
				continue
			}
			r := &Request{}
			v = r
			corpustest.Roundtrip(t, m.Name, m.Body, v)
			if !r.Target.shape() || !r.Target.valid() {
				t.Errorf("destino rechazado: %s", m.Body)
			}
			continue
		case "response":
			v = &module.Value[Image]{}
			if m.Name == "preview.live" {
				v = &module.Value[Source]{}
			}
		default:
			v = &reason{}
		}
		corpustest.Roundtrip(t, m.Name, m.Body, v)
	}
}

func TestImageAndExitCodes(t *testing.T) {
	data, _ := base64.StdEncoding.DecodeString(png)
	if img, fail := image(data); fail != nil || img.Width != 1 || img.Height != 1 || img.PNGBase64 != png {
		t.Fatal(img, fail)
	}
	if _, fail := image(data[:40]); fail == nil {
		t.Fatal("truncada")
	}
	if _, fail := image(make([]byte, PNGLimit+1)); fail == nil || fail.Data != (reason{TooLarge}) {
		t.Fatal("grande")
	}
	for _, c := range []struct {
		code   int
		stderr string
		want   string
	}{{0, "OK\n", ""}, {2, "INVALID_INPUT x", InvalidInput}, {3, "NO_DEMO", NoDemo}, {4, "GPU_UNAVAILABLE", GPUUnavailable},
		{6, "GRAPHICS_DISABLED", GraphicsDisabled}, {7, "UNSUPPORTED_WIDGET", Unsupported}, {0, "", CaptureFailed}, {2, "OK", CaptureFailed}} {
		got := ""
		if fail := exitError(c.code, []byte(c.stderr)); fail != nil {
			got = fail.Data.(reason).Reason
		}
		if got != c.want {
			t.Errorf("%d %q: %s", c.code, c.stderr, got)
		}
	}
}

// El hijo de las pruebas es este mismo binario, con el nombre del programa al
// que imita; no abre nada. Rune deja una imagen de 1x1 y el motor, de 2x1.
func TestMain(m *testing.M) {
	name, _ := os.Executable()
	mode, width := os.Getenv("PREVIEW_CHILD"), byte(1)
	if filepath.Base(name) == Motor {
		mode, width = os.Getenv("PREVIEW_MOTOR"), 2
	}
	data, _ := base64.StdEncoding.DecodeString(png)
	data[19] = width
	image := filepath.Join(os.Getenv("TEMP"), "image.png")
	switch mode {
	case "ok":
		if _, err := os.Stat(image); err == nil {
			os.Exit(5) // como los de verdad: no pisa una foto que ya está
		}
		os.WriteFile(image, data, 0o600)
		os.Stderr.WriteString("OK\n")
		os.Exit(0)
	case "half": // la foto a medias y un fallo
		os.WriteFile(image, data, 0o600)
		os.Stderr.WriteString("CAPTURE_FAILED x\n")
		os.Exit(5)
	case "unsupported":
		os.Stderr.WriteString("UNSUPPORTED_WIDGET x\n")
		os.Exit(7)
	case "noDemo":
		os.Stderr.WriteString("NO_DEMO x\n")
		os.Exit(3)
	case "hang":
		time.Sleep(time.Minute)
		os.Exit(1)
	}
	os.Exit(run(m))
}

// imitated es la carpeta con los dos programas imitados: copias, que un
// ejecutable en marcha no se puede borrar.
var imitated string

func run(m *testing.M) int {
	dir, err := os.MkdirTemp("", "vantare-preview-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	self, err := os.Executable()
	if err != nil {
		panic(err)
	}
	data, err := os.ReadFile(self)
	for _, name := range []string{Motor, Rune} {
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, name), data, 0o700)
		}
	}
	if err != nil {
		panic(err)
	}
	imitated = dir
	return m.Run()
}

// programs es un Process que solo encuentra los programas que se le dicen.
func programs(t *testing.T, names ...string) *Process {
	path := func(name string) string {
		if slices.Contains(names, name) {
			return filepath.Join(imitated, name)
		}
		return filepath.Join(imitated, "no", name)
	}
	return &Process{Root: filepath.Join(t.TempDir(), "preview"), Motor: path(Motor), Rune: path(Rune)}
}

func wait(t *testing.T, p *Process, now time.Time) (Image, string) {
	t.Helper()
	for range 500 {
		img, done, fail := p.Poll(now)
		if done {
			if fail != nil {
				return img, fail.Data.(reason).Reason
			}
			return img, ""
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("sin respuesta")
	return Image{}, ""
}

func TestProcessLeavesNothingBehind(t *testing.T) {
	p := programs(t, Motor, Rune)
	if err := os.MkdirAll(filepath.Join(p.Root, "viejo"), 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	p.extra = []string{"PREVIEW_MOTOR=ok"}
	if err := p.Start(Job{Kind: "delta", Scale: "1", Settings: []byte("{}")}, now); err != nil {
		t.Fatal(err)
	}
	if p.Start(Job{}, now) == nil {
		t.Fatal("dos a la vez")
	}
	if img, fail := wait(t, p, now); fail != "" || img.Width != 2 {
		t.Fatal(img, fail)
	}
	p.extra = []string{"PREVIEW_MOTOR=hang", "PREVIEW_CHILD=hang"}
	if err := p.Start(Job{Settings: []byte("{}")}, now); err != nil {
		t.Fatal(err)
	}
	if _, done, _ := p.Poll(now.Add(motorTimeout - 1)); done || p.active.reserve != nil {
		t.Fatal("se rinde antes de tiempo")
	}
	later := now.Add(motorTimeout)
	if _, done, fail := p.Poll(later); done || p.active == nil || p.active.reserve == nil {
		t.Fatal("no ha pasado a la reserva", fail)
	}
	// La reserva tiene su plazo entero, contado desde que arranca.
	if _, done, _ := p.Poll(later.Add(TimeoutMs*time.Millisecond - 1)); done {
		t.Fatal("la reserva no tiene su plazo")
	}
	if _, fail := wait(t, p, later.Add(TimeoutMs*time.Millisecond)); fail != Timeout {
		t.Fatal(fail)
	}
	if left, _ := os.ReadDir(p.Root); len(left) != 0 {
		t.Fatal(left)
	}
}

// Quién hace la foto según lo que le pase al motor.
func TestRuneIsOnlyTheReserve(t *testing.T) {
	logged := &bytes.Buffer{}
	defer log.SetOutput(log.Writer())
	log.SetOutput(logged)
	both := []string{Motor, Rune}
	for _, c := range []struct {
		name, motor, rune string
		programs          []string
		width             uint32
		fail, logs        string
		skipped           bool // la siguiente ya va directa a Rune
	}{
		{"la hace el motor", "ok", "ok", both, 2, "", "", false},
		{"no tiene el widget", "unsupported", "ok", both, 1, "", Unsupported, true},
		{"falla con la foto a medias", "half", "ok", both, 1, "", CaptureFailed, false},
		{"no está", "ok", "ok", []string{Rune}, 1, "", "no arranca", false},
		{"fallan los dos", "half", "half", both, 0, CaptureFailed, CaptureFailed, false},
		{"sin datos no se repite", "noDemo", "ok", both, 0, NoDemo, "", false},
		{"ni lo tiene ni hay reserva", "unsupported", "", []string{Motor}, 0, Unavailable, Unsupported, true},
		{"falla y no hay reserva", "half", "", []string{Motor}, 0, CaptureFailed, CaptureFailed, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			logged.Reset()
			p, now := programs(t, c.programs...), time.Now()
			p.extra = []string{"PREVIEW_MOTOR=" + c.motor, "PREVIEW_CHILD=" + c.rune}
			job := Job{Kind: "delta", Scale: "1", Settings: []byte(`{"secreto":1}`)}
			if err := p.Start(job, now); err != nil {
				t.Fatal(err)
			}
			img, fail := wait(t, p, now)
			if fail != c.fail || img.Width != c.width || (fail != "" && img != Image{}) {
				t.Fatalf("%+v %q", img, fail)
			}
			if out := logged.String(); (c.logs == "") != (out == "") || !strings.Contains(out, c.logs) || strings.Contains(out, "secreto") {
				t.Fatalf("registro: %q", out)
			}
			if left, _ := os.ReadDir(p.Root); len(left) != 0 || p.Busy() {
				t.Fatal(left)
			}
			if skipped := p.skip["delta"] != nil; skipped != c.skipped || p.skip["radar"] != nil {
				t.Fatal("lo que recuerda:", p.skip)
			}
			if c.skipped && c.rune != "" {
				if err := p.Start(job, now); err != nil || p.active.reserve == nil {
					t.Fatal("ha vuelto a preguntar al motor", err)
				}
				p.Cancel()
			}
		})
	}
}

func TestWithoutProgramsThereIsNoPhoto(t *testing.T) {
	p := programs(t)
	if err := p.Start(Job{Kind: "delta"}, time.Now()); err == nil || err.(*module.Error).Data != (reason{Unavailable}) || p.Busy() {
		t.Fatal(err)
	}
}

func TestArguments(t *testing.T) {
	got := Arguments(`C:\t`, Job{Kind: "delta", Scale: "1.25", Snapshots: []json.RawMessage{[]byte("{}")}})
	want := []string{"--capture-scene", "--widget", "delta", "--settings", `C:\t\settings.json`, "--scale", "1.25",
		"--output", `C:\t\image.png`, "--snapshot", `C:\t\0.json`}
	if len(got) != len(want) {
		t.Fatal(got)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatal(got)
		}
	}
}

// Sin poder cerrar la carpeta al usuario no se escribe nada ni se arranca nada.
func TestAFolderThatCannotBeMadePrivateStartsNothing(t *testing.T) {
	p := programs(t, Motor, Rune)
	p.extra = []string{"PREVIEW_MOTOR=ok", "PREVIEW_CHILD=ok"}
	p.Protect = func(string) error { return os.ErrPermission }
	defer p.Cancel()
	if err := p.Start(Job{Settings: []byte("{}")}, time.Now()); err != module.ErrIO || p.Busy() {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(p.Root); len(left) != 0 {
		t.Fatal(left)
	}
}
