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
	// Con pocas vueltas la más alta no manda.
	if got := High(append(laps, Lap{Fuel: 4.1})); got.Fuel != 3.1 || got.FuelTypical != 3.1 {
		t.Errorf("tres vueltas: %+v", got)
	}
	// El percentil 90, sin la vuelta absurda ni la de crucero; el típico, la mediana.
	laps = []Lap{{Fuel: 30}, {Fuel: 0.9}}
	for i := range 20 {
		v := 3 + float64(i)/100
		laps = append(laps, Lap{Fuel: v, Energy: v / 90})
	}
	if got := High(laps); got.Fuel != 3.17 || got.FuelTypical != 3.1 || got.Energy != 3.17/90 || got.EnergyTypical != 3.1/90 {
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
		{"amarilla de sesión en fase verde", func(s *domain.State) {
			s.Flags = domain.Reliable([]domain.Flag{{Kind: domain.FlagKind{Tag: domain.FlagKindYellow}, Scope: domain.FlagScope{Tag: domain.FlagScopeSession}}})
		}, 0},
		{"interrumpida", func(s *domain.State) { s.Session.State = domain.Reliable(domain.SessionStateInterrupted) }, 0},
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
	if other := foto(0, nil); true {
		other.Origin.Source.Simulator = "acc"
		if key, _ := KeyOf(other); key == base {
			t.Error("simulador: misma clave")
		}
	}
	// Con modelo, manda sobre la inscripción: otra decoración es el mismo coche.
	model := func(s *domain.State) { s.Player.Model = "Ore" }
	a, _ := KeyOf(foto(0, model))
	b, _ := KeyOf(foto(0, func(s *domain.State) { model(s); s.Cars[0].Vehicle = "Otro #2" }))
	if a != b || a.Vehicle != "Ore" {
		t.Errorf("modelo: %+v %+v", a, b)
	}
	for name, change := range map[string]func(*domain.State){
		"clase":    func(s *domain.State) { s.Cars[0].Class = &domain.Class{Name: "LMP3"} },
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

func TestRecorderEnergia(t *testing.T) {
	var r Recorder
	var laps []Lap
	for s := 50.0; s <= 451; s++ {
		if lap, ok := r.Observe(foto(s, func(st *domain.State) {
			st.Cars[0].Class = &domain.Class{Name: "LMGT3"}
			st.Player.Fuel.Energy = domain.Reliable(0.9 - s/5000)
		})); ok {
			laps = append(laps, lap)
		}
	}
	if len(laps) != 3 || laps[0].Energy < 0.019 || laps[0].Energy > 0.021 {
		t.Fatalf("%+v", laps)
	}
}

// Una vuelta que gasta más de medio depósito es una lectura mala.
func TestRecorderTope(t *testing.T) {
	var r Recorder
	for s := 50.0; s <= 251; s++ {
		if lap, ok := r.Observe(foto(s, func(st *domain.State) { st.Player.Fuel.LevelL = domain.Reliable(90 - (s-50)*.48) })); ok && lap.Fuel > 45 {
			t.Fatalf("%+v", lap)
		}
	}
}
