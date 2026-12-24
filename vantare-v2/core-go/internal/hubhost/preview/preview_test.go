package preview

import (
	"encoding/base64"
	"os"
	"path/filepath"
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
			r := &Request{}
			v = r
			corpustest.Roundtrip(t, m.Name, m.Body, v)
			if !r.Target.shape() || !r.Target.valid() {
				t.Errorf("destino rechazado: %s", m.Body)
			}
			continue
		case "response":
			v = &module.Value[Image]{}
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
		{6, "GRAPHICS_DISABLED", GraphicsDisabled}, {0, "", CaptureFailed}, {2, "OK", CaptureFailed}} {
		got := ""
		if fail := exitError(c.code, []byte(c.stderr)); fail != nil {
			got = fail.Data.(reason).Reason
		}
		if got != c.want {
			t.Errorf("%d %q: %s", c.code, c.stderr, got)
		}
	}
}

// El hijo de las pruebas es este mismo binario; no abre nada.
func TestMain(m *testing.M) {
	switch os.Getenv("PREVIEW_CHILD") {
	case "ok":
		data, _ := base64.StdEncoding.DecodeString(png)
		os.WriteFile(filepath.Join(os.Getenv("TEMP"), "image.png"), data, 0o600)
		os.Stderr.WriteString("OK\n")
		os.Exit(0)
	case "hang":
		time.Sleep(time.Minute)
		os.Exit(1)
	}
	os.Exit(m.Run())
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
	root := filepath.Join(t.TempDir(), "preview")
	if err := os.MkdirAll(filepath.Join(root, "viejo"), 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p := &Process{Root: root, Executable: exe, extra: []string{"PREVIEW_CHILD=ok"}}
	if err := p.Start(Job{Kind: "delta", Scale: "1", Settings: []byte("{}")}, now); err != nil {
		t.Fatal(err)
	}
	if p.Start(Job{}, now) == nil {
		t.Fatal("dos a la vez")
	}
	if img, fail := wait(t, p, now); fail != "" || img.Width != 1 {
		t.Fatal(fail)
	}
	p.extra = []string{"PREVIEW_CHILD=hang"}
	if err := p.Start(Job{Settings: []byte("{}")}, now); err != nil {
		t.Fatal(err)
	}
	if _, fail := wait(t, p, now.Add(TimeoutMs*time.Millisecond)); fail != Timeout {
		t.Fatal(fail)
	}
	if left, _ := os.ReadDir(root); len(left) != 0 {
		t.Fatal(left)
	}
}

func TestArguments(t *testing.T) {
	got := Arguments(`C:\t`, Job{Kind: "delta", Scale: "1.25", Snapshot: []byte("{}")})
	want := []string{"--capture-scene", "--widget", "delta", "--settings", `C:\t\settings.json`, "--scale", "1.25",
		"--output", `C:\t\image.png`, "--snapshot", `C:\t\snapshot.json`}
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
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p := &Process{Root: filepath.Join(t.TempDir(), "preview"), Executable: exe, extra: []string{"PREVIEW_CHILD=ok"},
		Protect: func(string) error { return os.ErrPermission }}
	defer p.Cancel()
	if err := p.Start(Job{Settings: []byte("{}")}, time.Now()); err != module.ErrIO || p.Busy() {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(p.Root); len(left) != 0 {
		t.Fatal(left)
	}
}
