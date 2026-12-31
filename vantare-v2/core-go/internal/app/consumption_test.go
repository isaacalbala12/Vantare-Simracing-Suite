package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/livestrategy"
)

func laps(n int, fuel float64) (out []livestrategy.Lap) {
	for range n {
		out = append(out, livestrategy.Lap{Fuel: fuel})
	}
	return out
}

func TestConsumoEnDisco(t *testing.T) {
	c := newConsumption(t.TempDir())
	key := livestrategy.Key{Simulator: "lmu", Class: "LMP2", Vehicle: "Equipo #1", Track: "Spa", LengthM: 7000}
	read := func(k livestrategy.Key) livestrategy.Stored {
		c.run(consumptionJob{key: k})
		return c.read.Load().stored
	}
	if got := read(key); got != (livestrategy.Stored{}) {
		t.Fatalf("sin archivo: %+v", got)
	}
	// La misma sesión se reescribe; quedan las cinco últimas.
	c.run(consumptionJob{key, consumptionSession{1, laps(3, 9)}})
	for id := range int64(5) {
		c.run(consumptionJob{key, consumptionSession{id + 2, laps(2, 3)}})
		c.run(consumptionJob{key, consumptionSession{id + 2, laps(3, 3)}})
	}
	file, _ := c.load(c.path(key))
	if len(file.Sessions) != 5 || file.Sessions[0].ID != 2 || read(key).Fuel != 3 {
		t.Fatalf("sesiones %+v", file.Sessions)
	}
	other := key
	other.Track = "Monza"
	if got := read(other); got != (livestrategy.Stored{}) {
		t.Fatalf("otro circuito: %+v", got)
	}
	data, err := os.ReadFile(c.path(key))
	if err != nil || strings.Contains(string(data), "Equipo") {
		t.Fatalf("%s %v", data, err)
	}

	for name, broken := range map[string]string{"llaves": "{}", "null": "null", "a medias": string(data[:len(data)/2]), "basura": "\x00\x01", "enorme": strings.Repeat(" ", consumptionLimit+1)} {
		if err := os.WriteFile(c.path(key), []byte(broken), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := read(key); got != (livestrategy.Stored{}) {
			t.Errorf("%s: %+v", name, got)
		}
		c.run(consumptionJob{key, consumptionSession{9, laps(3, 4)}})
		if got := read(key); got.Fuel != 4 {
			t.Errorf("%s: no se rehace: %+v", name, got)
		}
	}

	future := `{"version":2,"sessions":[{"id":1,"laps":[{"fuel":5},{"fuel":5},{"fuel":5}]}]}`
	if err := os.WriteFile(c.path(key), []byte(future), 0o600); err != nil {
		t.Fatal(err)
	}
	c.run(consumptionJob{key, consumptionSession{9, laps(3, 4)}})
	if got, _ := os.ReadFile(c.path(key)); read(key) != (livestrategy.Stored{}) || string(got) != future {
		t.Errorf("otra versión: %s", got)
	}
}

// Cambiar de coche o de circuito sin cerrar nunca da el consumo del anterior,
// ni mientras el disco no ha contestado.
func TestConsumoCambiaDeCocheYCircuito(t *testing.T) {
	c := newConsumption(t.TempDir())
	photo := func(vehicle, track string) *domain.Snapshot {
		s := domain.DefaultSnapshot()
		s.Origin.ReceivedAt = time.Second
		s.State.Session = domain.Session{ID: 1, TrackName: domain.Reliable(track), TrackLengthM: domain.Reliable(7000.0)}
		s.State.Player = &domain.Player{Car: 1}
		s.State.Cars = []domain.Car{{ID: 1, Vehicle: vehicle, Class: &domain.Class{Name: "LMP2"}}}
		return &s
	}
	a, b := photo("A", "Spa"), photo("B", "Monza")
	key, _ := livestrategy.KeyOf(a)
	c.run(consumptionJob{key, consumptionSession{1, laps(3, 3)}})
	if got := c.observe(a); got.Fuel != 3 {
		t.Fatalf("%+v", got)
	}
	if got := c.observe(b); got != (livestrategy.Stored{}) {
		t.Fatalf("otro coche: %+v", got)
	}
	for len(c.jobs) > 0 {
		c.run(<-c.jobs)
	}
	if got := c.observe(b); got != (livestrategy.Stored{}) {
		t.Fatalf("otro coche leído: %+v", got)
	}
}

// El consumo se guarda aunque nadie tenga abierta la estrategia.
func TestConsumoSeMideSinQueNadiePida(t *testing.T) {
	a := newStrategist(wants(0), nil)
	a.use = newConsumption(t.TempDir())
	var key livestrategy.Key
	for second := 50; second <= 451; second++ {
		s := domain.DefaultSnapshot()
		s.Origin.ReceivedAt = time.Duration(second) * time.Second
		s.State = domain.State{SourceState: domain.SourceStateLive,
			Session: domain.Session{ID: 1, GamePhase: domain.PhaseGreen, TrackName: domain.Reliable("Spa"), TrackLengthM: domain.Reliable(5000.0)},
			Cars: []domain.Car{{ID: 1, Vehicle: "A", Class: &domain.Class{Name: "LMP2"}, InPits: domain.Reliable(false),
				Laps: domain.Reliable(uint32(second / 100)), LapDistanceM: domain.Reliable(float64(second%100) * 50)}},
			Player: &domain.Player{Car: 1, Fuel: domain.Fuel{CapacityL: domain.Reliable(90.0), LevelL: domain.Reliable(80 - float64(second)/50)}}}
		a.Derive(&s)
		key, _ = livestrategy.KeyOf(&s)
		for len(a.use.jobs) > 0 {
			a.use.run(<-a.use.jobs)
		}
	}
	if file, _ := a.use.load(a.use.path(key)); len(file.Sessions) != 1 || len(file.Sessions[0].Laps) != 3 {
		t.Fatalf("%+v", file.Sessions)
	}
	if got := a.stored.Fuel; got < 1.99 || got > 2.01 {
		t.Fatalf("leído %v", got)
	}
}

// El consumo solo se monta con datos locales y en vivo.
func TestConsumoSoloEnVivo(t *testing.T) {
	root := t.TempDir()
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", root)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if a := newAdvisor(ctx, false, wants(0)); a.use != nil {
		t.Error("una reproducción guarda consumo")
	}
	a := newAdvisor(ctx, true, wants(0))
	if a.use == nil || a.use.dir != filepath.Join(root, "Vantare", "native", "consumo") {
		t.Errorf("en vivo: %+v", a.use)
	}
}

// vuelta es la foto de una carrera: vueltas de 100 s gastando 2 l.
func vuelta(session domain.SessionID, second int, level float64) *domain.Snapshot {
	s := domain.DefaultSnapshot()
	s.Origin.ReceivedAt = time.Duration(second) * time.Second
	s.State = domain.State{SourceState: domain.SourceStateLive,
		Session: domain.Session{ID: session, Kind: domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace}), GamePhase: domain.PhaseGreen,
			TrackName: domain.Reliable("Spa"), TrackLengthM: domain.Reliable(5000.0), LapsTotal: domain.Reliable(uint32(60))},
		Cars: []domain.Car{{ID: 1, Vehicle: "A", Class: &domain.Class{Name: "LMP2"}, InPits: domain.Reliable(false), Position: domain.Reliable(uint32(1)),
			Laps: domain.Reliable(uint32(second / 100)), LapDistanceM: domain.Reliable(float64(second%100) * 50), EstimatedLapS: domain.Reliable(100.0)}},
		Player: &domain.Player{Car: 1, Fuel: domain.Fuel{CapacityL: domain.Reliable(90.0), LevelL: domain.Reliable(level)}}}
	return &s
}

// Lo guardado llega al motor: sin vueltas propias ya avisa de que no se llega.
func TestConsumoLlegaAlConsejo(t *testing.T) {
	for _, saved := range []bool{false, true} {
		a := newStrategist(wantsStrategy, nil)
		a.use = newConsumption(t.TempDir())
		if saved {
			key, _ := livestrategy.KeyOf(vuelta(1, 150, 10))
			a.use.run(consumptionJob{key, consumptionSession{1, laps(5, 2)}})
		}
		var got domain.Strategy
		for second := 150; second <= 220; second++ {
			s := vuelta(1, second, 10-float64(second-150)/50)
			a.Derive(s)
			got = s.State.Player.Strategy.Value
			for len(a.use.jobs) > 0 {
				a.use.run(<-a.use.jobs)
			}
		}
		if (got.Verdict == domain.VerdictStop) != saved {
			t.Errorf("guardado %v: %+v", saved, got)
		}
		// La primera vuelta de la ventana no se enseña mientras mande lo guardado.
		if saved && (got.LastStopLap == 0 || got.FirstStopLap != 0) {
			t.Errorf("ventana: %+v", got)
		}
	}
}

// Cada sesión del juego es una sesión en el archivo, con las 40 últimas vueltas.
func TestConsumoSesionesYTope(t *testing.T) {
	c := newConsumption(t.TempDir())
	var key livestrategy.Key
	for session, seconds := range []int{4650, 451} {
		for second := 50; second <= seconds; second++ {
			s := vuelta(domain.SessionID(session+1), second, 90-float64(second%3000)/50)
			c.observe(s)
			key, _ = livestrategy.KeyOf(s)
			for len(c.jobs) > 0 {
				c.run(<-c.jobs)
			}
		}
	}
	file, _ := c.load(c.path(key))
	if len(file.Sessions) != 2 || len(file.Sessions[0].Laps) != consumptionLaps || len(file.Sessions[1].Laps) != 3 {
		t.Fatalf("%d sesiones: %+v", len(file.Sessions), file.Sessions)
	}
	other := key
	other.Class = "LMP3"
	if c.path(other) == c.path(key) {
		t.Error("la clase no está en el nombre")
	}
}

// Con el disco parado las fotos no esperan.
func TestConsumoNoBloqueaLaFoto(t *testing.T) {
	c := newConsumption(t.TempDir())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for second := 50; second <= 1551; second++ { // más vueltas que sitios en la cola
			c.observe(vuelta(1, second, 90-float64(second)/50))
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("la foto espera al disco")
	}
}

// Una sesión corta no desplaza a una buena.
func TestConsumoSesionesCortas(t *testing.T) {
	c := newConsumption(t.TempDir())
	key := livestrategy.Key{Track: "Spa"}
	c.run(consumptionJob{key, consumptionSession{1, laps(40, 3)}})
	for id := range int64(8) {
		c.run(consumptionJob{key, consumptionSession{id + 2, laps(1, 6)}})
	}
	file, _ := c.load(c.path(key))
	if len(file.Sessions) != consumptionSessions || file.Sessions[0].ID != 1 || c.read.Load().stored.Fuel != 3 {
		t.Fatalf("%+v", file.Sessions)
	}
}

// Sobran archivos: salen los más viejos, y solo los que tienen nuestro nombre.
func TestConsumoTopeDeArchivos(t *testing.T) {
	c := newConsumption(t.TempDir())
	old := time.Now().Add(-time.Hour)
	write := func(name string) string {
		path := filepath.Join(c.dir, name)
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
		return path
	}
	others := []string{write("notas.json"), write(strings.Repeat("a", 32) + ".json.bak")}
	var ours []string
	for i := range consumptionFiles {
		ours = append(ours, write(fmt.Sprintf("%032x.json", i)))
	}
	// Con fecha futura en los demás, el recién guardado tampoco se borra.
	for _, path := range ours {
		if err := os.Chtimes(path, old.Add(48*time.Hour), old.Add(48*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	c.run(consumptionJob{livestrategy.Key{Track: "Spa"}, consumptionSession{1, laps(3, 3)}})
	if locks, _ := filepath.Glob(filepath.Join(c.dir, "*.json.lock")); len(locks) != 0 {
		t.Errorf("quedan bloqueos: %v", locks)
	}
	left := 0
	for _, path := range ours {
		if _, err := os.Stat(path); err == nil {
			left++
		}
	}
	for _, path := range append(others, c.path(livestrategy.Key{Track: "Spa"})) {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}
	if left != consumptionFiles-1 {
		t.Errorf("quedan %d antiguos", left)
	}
}

// Serve pasa --live al consejo y la rutina de disco guarda lo que le llega.
func TestConsumoConElNucleo(t *testing.T) {
	for _, live := range []bool{false, true} {
		root := t.TempDir()
		t.Setenv("VANTARE_NATIVE_DATA_ROOT", root)
		args := Args{Live: live, Simulator: "lmu", Speed: 1, Pipe: fmt.Sprintf("vantare-consumo-%d-%v", os.Getpid(), live)}
		if !live {
			args.Replay = "../../../testdata/rust-port/lmu47-high-rate-60s.tar.gz"
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- Serve(ctx, args, nil) }()
		dir := filepath.Join(root, "Vantare", "native", "consumo")
		exists := func() bool { _, err := os.Stat(dir); return err == nil }
		for wait := time.Now().Add(2 * time.Second); !exists() && time.Now().Before(wait); {
			time.Sleep(20 * time.Millisecond)
		}
		if exists() != live {
			t.Errorf("en vivo %v: carpeta %v", live, exists())
		}
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("el núcleo no cerró")
		}
	}
}

func TestConsumoRutinaDeDisco(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := watchConsumption(ctx, t.TempDir())
	key := livestrategy.Key{Track: "Spa"}
	c.jobs <- consumptionJob{key, consumptionSession{1, laps(3, 3)}}
	for wait := time.Now().Add(5 * time.Second); c.read.Load() == nil; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(wait) {
			t.Fatal("no guarda")
		}
	}
	if _, err := os.Stat(c.path(key)); err != nil {
		t.Fatal(err)
	}
}
