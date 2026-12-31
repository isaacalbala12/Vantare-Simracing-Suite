package engineer

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
)

// session es una foto en marcha de la sesión pedida, con un aviso de gasolina y
// un rival con nombre que no debe quedar escrito.
func fuelSession(epoch uint64, id domain.SessionID) *domain.Snapshot {
	s := photo()
	s.Epoch = epoch
	s.State.Session.ID = id
	s.State.Session.TrackName = domain.Reliable("Sebring")
	s.State.Session.Kind = domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace})
	s.State.Session.ElapsedS = domain.Reliable(61.5)
	s.State.Player.Fuel.LevelL = domain.Reliable(1.0)
	s.State.Cars[0].Laps = domain.Reliable(uint32(3))
	s.State.Cars[0].Driver.Name = "Nombre Del Piloto"
	s.State.Cars = append(s.State.Cars, domain.Car{ID: 8, Driver: domain.Driver{ID: 2}})
	s.State.Cars[1].Driver.Name = "Rival Inventado"
	return s
}

// run es una vida del proceso: recibe las fotos y cierra.
func runRadio(t *testing.T, dir string, voice bool, photos ...*domain.Snapshot) {
	t.Helper()
	r := radio(t, LocaleEs, "")
	if voice {
		r = radio(t, LocaleEs, "fixture")
		r.voice = &fakeVoice{}
	}
	stop := r.KeepHistory(dir)
	var out bytes.Buffer
	for i, s := range photos {
		ingest(t, r, s, Applied{}, time.Duration(i)*ms, &out)
	}
	check(t, r.Clear())
	stop()
}

func kinds(s HistorySession) (all []string) {
	for _, line := range s.Lines {
		all = append(all, line.Kind)
	}
	return
}

func TestHistoryOfASessionSurvivesRestartsAndBrokenLines(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "engineer-history")
	s := fuelSession(1000, 1)
	runRadio(t, dir, true, s)
	path := filepath.Join(dir, "1000-1.jsonl")
	read := func() HistorySession {
		t.Helper()
		session, err := ReadHistory(path)
		check(t, err)
		return session
	}
	first := read()
	alert := first.Lines[0]
	if first.Header.Track != "Sebring" || first.Header.Type != "race" || first.Header.AtMs == 0 ||
		!slices.Equal(kinds(first), []string{"alert", "audio"}) || !slices.Contains(intents[FuelOne].es[:], alert.Text) || alert.Intent != "fuel.low_1l" ||
		*alert.ClockS != 61.5 || *alert.Laps != 3 || alert.Audio != ipc.AudioOutcomeStarted ||
		first.Lines[1].ID != alert.ID || first.Lines[1].Audio != ipc.AudioOutcomeCancelled {
		t.Fatalf("%+v", first)
	}
	data, err := os.ReadFile(path)
	check(t, err)
	if strings.Contains(string(data), "Rival") || strings.Contains(string(data), "Piloto") {
		t.Fatal("el historial lleva nombres", string(data))
	}

	// Otro proceso sobre la misma sesión, tras un cierre a media línea.
	check(t, os.WriteFile(path, append(data, `{"kind":"alert","te`...), 0o600))
	s = fuelSession(1000, 1)
	s.State.Player.Fuel.LevelL = domain.Reliable(20.0) // nada que decir
	s.State.Session.ElapsedS = domain.Reliable(300.0)
	runRadio(t, dir, false, s)
	again := read()
	if !slices.Equal(kinds(again), []string{"alert", "audio", "restart"}) || again.Broken != 1 || *again.Lines[2].ClockS != 300 {
		t.Fatalf("%+v", again)
	}

	// Una sesión sin avisos no deja archivo.
	quiet := fuelSession(1000, 2)
	quiet.State.Player.Fuel.LevelL = domain.Reliable(20.0)
	runRadio(t, dir, false, quiet)
	if names, err := HistoryFiles(dir); err != nil || !slices.Equal(names, []string{"1000-1.jsonl"}) {
		t.Fatal(names, err)
	}

	for _, broken := range []string{"", "basura\n" + string(data), `{"kind":"alert"}` + "\n", strings.Repeat("x", 2*historyBytes)} {
		check(t, os.WriteFile(path, []byte(broken), 0o600))
		if _, err := ReadHistory(path); err == nil {
			t.Error("sin cabecera válida", len(broken))
		}
	}
}

func TestHistoryLimits(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "engineer-history")
	check(t, os.Mkdir(dir, 0o700))
	// Lo que no es del Ingeniero, aunque sea más antiguo, se queda.
	foreign := []string{"notas.txt", "1-1.jsonl.bak", "copia 1-1.jsonl", "1-1.json"}
	for _, name := range foreign {
		check(t, os.WriteFile(filepath.Join(dir, name), []byte("ajeno"), 0o600))
	}
	check(t, os.Mkdir(filepath.Join(dir, "2-2.jsonl"), 0o700)) // con su nombre, pero carpeta
	outside := filepath.Join(root, "fuera.jsonl")
	check(t, os.WriteFile(outside, []byte("de fuera"), 0o600))
	link := filepath.Join(dir, "3-3.jsonl")
	linked := os.Symlink(outside, link) == nil // sin privilegio no hay enlaces
	for i := range historySessions {
		// Época 9 y 10: el orden es numérico, no de texto.
		check(t, os.WriteFile(filepath.Join(dir, fmt.Sprintf("9-%d.jsonl", i+1)), []byte("sin cabecera"), 0o600))
	}
	runRadio(t, dir, false, fuelSession(10, 1))
	names, err := HistoryFiles(dir)
	check(t, err)
	if len(names) != historySessions || names[0] != "9-2.jsonl" || names[len(names)-1] != "10-1.jsonl" {
		t.Fatal(len(names), names)
	}
	for _, name := range append(foreign, "2-2.jsonl") {
		if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
			t.Error("borrado", name)
		}
	}
	if linked {
		if _, err := os.Lstat(link); err != nil {
			t.Error("enlace borrado")
		}
	} else {
		t.Log("sin privilegio para crear enlaces: esa parte no se comprueba")
	}
	if data, err := os.ReadFile(outside); err != nil || string(data) != "de fuera" {
		t.Error("tocó fuera", err)
	}

	// Lleno: marca «cortado» una vez y deja de escribir.
	path := filepath.Join(dir, "10-1.jsonl")
	long := HistoryLine{Kind: "alert", Text: strings.Repeat("x", 100<<10)}
	for range 8 {
		check(t, appendHistory(path, []HistoryLine{long}))
	}
	info, err := os.Stat(path)
	check(t, err)
	session, err := ReadHistory(path)
	check(t, err)
	data, err := os.ReadFile(path)
	check(t, err)
	if info.Size() > historyBytes || !session.Cut || session.Broken != 0 || strings.Count(string(data), historyCut) != 1 {
		t.Fatal(info.Size(), session.Cut, session.Broken)
	}
}

// La carpeta del historial no puede ser una unión a otro sitio: ni se escribe ni
// se borra a través de ella.
func TestHistoryDoesNotFollowAJunction(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "otra")
	check(t, os.Mkdir(target, 0o700))
	for i := range historySessions + 1 {
		check(t, os.WriteFile(filepath.Join(target, fmt.Sprintf("1-%d.jsonl", i)), []byte("ajeno"), 0o600))
	}
	dir := filepath.Join(root, "engineer-history")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", dir, target).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	runRadio(t, dir, false, fuelSession(10, 1))
	entries, err := os.ReadDir(target)
	check(t, err)
	if len(entries) != historySessions+1 {
		t.Fatal("tocó a través de la unión", len(entries))
	}
	if _, err := HistoryFiles(dir); err == nil {
		t.Fatal("leída a través de la unión")
	}
}

// Un disco parado no retiene ni la radio ni el cierre, y lo perdido se anota.
func TestAStuckHistoryDoesNotHoldTheRadio(t *testing.T) {
	release, taken := make(chan struct{}), make(chan struct{}, 1)
	h := &historyLog{dir: t.TempDir(), entries: make(chan historyEntry, historyQueue), done: make(chan struct{}), touched: map[sessionKey]bool{}}
	go func() {
		taken <- struct{}{}
		<-release
		for e := range h.entries {
			_ = h.write(e)
		}
		close(h.done)
	}()
	<-taken
	r := radio(t, LocaleEs, "")
	r.log = h
	var out bytes.Buffer
	start := time.Now()
	for i := range 3 * historyQueue {
		s := fuelSession(uint64(i+1), 1)
		ingest(t, r, s, Applied{}, time.Duration(i)*ms, &out)
	}
	h.close()
	if since := time.Since(start); since > 5*time.Second {
		t.Fatal("la radio esperó al disco", since)
	}
	if h.lost.Load() == 0 {
		t.Fatal("la cola no tiene tope")
	}
	close(release)
	<-h.done
	names, err := HistoryFiles(h.dir)
	check(t, err)
	var lost uint64
	for _, name := range names {
		session, err := ReadHistory(filepath.Join(h.dir, name))
		check(t, err)
		for _, line := range session.Lines {
			lost += line.Count
		}
	}
	if len(names) == 0 || lost == 0 {
		t.Fatal("lo perdido no se anota", len(names), lost)
	}
}

// «Callado» y «a volumen 0» suenan igual (nada), pero no se cuentan igual.
func TestHistoryTellsMutedFromSilentVolume(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "engineer-history")
	for id, muted := range map[domain.SessionID]bool{1: true, 2: false} {
		r := radio(t, LocaleEs, "fixture")
		r.voice = &fakeVoice{}
		configure(t, r, func(c *ipc.EngineerSettings2) { c.Volume = 0 })
		stop := r.KeepHistory(dir)
		if muted {
			check(t, r.ToggleMute())
			r.session = sessionKey{1000, id} // no es una sesión nueva: sigue callado
		}
		var out bytes.Buffer
		ingest(t, r, fuelSession(1000, id), Applied{}, 0, &out)
		stop()
		read, err := ReadHistory(filepath.Join(dir, fmt.Sprintf("1000-%d.jsonl", id)))
		check(t, err)
		if len(read.Lines) != 1 || read.Lines[0].Muted != muted {
			t.Errorf("callado %v: %+v", muted, read.Lines)
		}
	}
}
