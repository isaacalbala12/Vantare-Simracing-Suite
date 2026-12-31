package livestrategy

import (
	"testing"
	"time"

	"vantare/core/internal/domain"
)

func TestHigh(t *testing.T) {
	laps := []Lap{{Fuel: 3}, {Fuel: 3.1}}
	if got := High(laps); got != (Stored{}) {
		t.Errorf("con dos vueltas no hay dato: %+v", got)
	}
	// El alto, sin la vuelta absurda ni la de crucero.
	for _, v := range []float64{3.2, 2.9, 3, 3.05, 30, 0.9} {
		laps = append(laps, Lap{Fuel: v, Energy: v / 90})
	}
	if got := High(laps); got.Fuel != 3.2 || got.Energy != 3.2/90 {
		t.Errorf("%+v", got)
	}
}

// foto es una vuelta de 100 s y 5000 m gastando 2 l.
func foto(s float64, change func(*domain.State)) *domain.Snapshot {
	photo := domain.DefaultSnapshot()
	photo.Origin.ReceivedAt = time.Duration(s * float64(time.Second))
	photo.Origin.Source.Simulator = "lmu"
	photo.State = domain.State{
		SourceState: domain.SourceStateLive, DrivingSituation: domain.DrivingSituationOnTrack,
		Session: domain.Session{ID: 1, GamePhase: domain.PhaseGreen, TrackName: domain.Reliable("Spa"), TrackLengthM: domain.Reliable(5000.0)},
		Cars: []domain.Car{{ID: 1, Vehicle: "Equipo #1", Class: &domain.Class{Name: "LMP2"}, InPits: domain.Reliable(false),
			Laps: domain.Reliable(uint32(s / 100)), LapDistanceM: domain.Reliable(float64(int(s)%100) * 50), EstimatedLapS: domain.Reliable(100.0)}},
		Player: &domain.Player{Car: 1, Fuel: domain.Fuel{CapacityL: domain.Reliable(90.0), LevelL: domain.Reliable(80 - s/50)}},
	}
	if change != nil {
		change(&photo.State)
	}
	return &photo
}

func TestRecorder(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(*domain.State)
		want   int
	}{
		{"limpia", nil, 3},
		{"amarilla general", func(s *domain.State) { s.Session.GamePhase = domain.PhaseFullCourseYellow }, 0},
		{"boxes", func(s *domain.State) { s.Cars[0].InPits = domain.Reliable(true) }, 0},
		{"pista mojada", func(s *domain.State) { s.Session.Weather.TrackWetness = domain.Reliable(0.2) }, 0},
		{"garaje", func(s *domain.State) { s.DrivingSituation = domain.DrivingSituationGarage }, 0},
	} {
		var r Recorder
		var laps []Lap
		for s := 50.0; s <= 451; s += 1 {
			if lap, ok := r.Observe(foto(s, c.change)); ok {
				laps = append(laps, lap)
			}
		}
		if len(laps) != c.want {
			t.Errorf("%s: %d vueltas, se esperaban %d", c.name, len(laps), c.want)
		}
		for _, lap := range laps {
			if lap.Fuel < 1.99 || lap.Fuel > 2.01 {
				t.Errorf("%s: %.3f l", c.name, lap.Fuel)
			}
		}
	}
}

func TestKeyOf(t *testing.T) {
	base, ok := KeyOf(foto(0, nil))
	if !ok {
		t.Fatal("sin clave")
	}
	for name, change := range map[string]func(*domain.State){
		"coche":    func(s *domain.State) { s.Cars[0].Vehicle = "Otro #2" },
		"circuito": func(s *domain.State) { s.Session.TrackName = domain.Reliable("Monza") },
		"trazado":  func(s *domain.State) { s.Session.TrackLengthM = domain.Reliable(4300.0) },
	} {
		if other, ok := KeyOf(foto(0, change)); !ok || other == base {
			t.Errorf("%s: misma clave", name)
		}
	}
	if _, ok := KeyOf(foto(0, func(s *domain.State) { s.Session.TrackName = domain.Quality[string]{} })); ok {
		t.Error("clave sin circuito")
	}
}
