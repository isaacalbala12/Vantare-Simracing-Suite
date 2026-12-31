package app

import (
	"os"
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

	for name, broken := range map[string]string{"a medias": string(data[:len(data)/2]), "basura": "\x00\x01", "enorme": strings.Repeat(" ", consumptionLimit+1)} {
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
