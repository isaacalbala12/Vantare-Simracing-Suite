package engineer

import (
	"slices"
	"testing"
	"time"

	"vantare/core/internal/domain"
)

// Con la roja o los cuadros puestos, una amarilla nueva se sigue diciendo, como
// siempre; la verde, no, mientras sigan.
func TestAYellowUnderAHeavierFlagIsStillSaid(t *testing.T) {
	for name, kind := range map[string]domain.FlagKindTag{"roja": domain.FlagKindRed, "cuadros": domain.FlagKindCheckered} {
		heavy := bandera(kind, session)
		b := newFlagLane(t)
		b.run(10 * time.Second)
		b.run(10*time.Second, heavy)
		b.run(100*ms, heavy, yellow(session))
		if !slices.Contains(b.voice.intents, Yellow) {
			t.Error(name, "la amarilla no sale al momento", b.voice.intents)
		}
		b.run(10*time.Second, heavy, yellow(session))
		b.run(15*time.Second, heavy)
		if slices.Contains(b.voice.intents, Green) {
			t.Error(name, "verde con ella puesta", b.voice.intents)
		}
	}
}

// La verde que espera turno se cae si aparece una amarilla, aunque quede atrás.
func TestAPendingGreenDropsWhenAnyYellowAppears(t *testing.T) {
	b := newFlagLane(t)
	b.run(5*time.Second, sector(1))
	b.run(2500 * ms)
	b.r.voice = sized{b.voice, 4 * time.Second}
	b.s.State.Cars = append(b.s.State.Cars, domain.Car{ID: 9, Pose: domain.Reliable(domain.Pose{YM: 3}),
		VelocityMps: domain.Reliable([2]float64{40, 0}), InPits: domain.Reliable(false)})
	b.run(time.Second) // suena el coche y la verde espera
	b.run(8*time.Second, yellow(session), sector(2))
	if slices.Contains(b.voice.intents, Green) || !slices.Contains(b.voice.intents, CarLeft) {
		t.Error(b.voice.intents)
	}
}

// Los tres sectores en amarilla también esperan: dos segundos no son nada.
func TestAllThreeSectorsWaitToo(t *testing.T) {
	b := newFlagLane(t)
	b.s.Origin.Source.Simulator = "lmu"
	b.run(2*time.Second, sector(0), sector(1), sector(2))
	b.run(2 * time.Second)
	b.want()
}

// Uno parado detrás de dos lentos: tras avisar del primero, el segundo no lo
// tapa.
func TestASecondSlowCarDoesNotHideTheStoppedOne(t *testing.T) {
	var a, c float64 = 2200, 2260
	got := rodar(t, nil, func(_, mine float64, lap int) []enPista {
		if lap < 1 || mine < 1000 && a == 2200 {
			return nil
		}
		a += 4 * 0.05
		c += 4 * 0.05
		return []enPista{{d: a, v: 4}, {d: c, v: 4}, {d: 2350, v: 0}}
	}, 110*time.Second)
	if !slices.Equal(got, []Intent{SlowCar, StoppedCar}) {
		t.Error(got)
	}
}
