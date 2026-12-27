package flows

import (
	"math"
	"testing"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
)

// Núcleo y muestreo de verdad, sin mLapStartET. Un refresco perdido ensancha el
// intervalo del cruce y el tiempo oficial mueve el inicio medio segundo a mitad
// de vuelta: la serie de la vuelta ni retrocede, ni repite, ni se rompe.
func TestTheOfficialLapTimeNeverBendsTheSeries(t *testing.T) {
	const length, speed = 4000.0, 80.0
	c := core.New(1)
	f := newFeed(t, 1, 64)
	clock, metres, last := 100.0, length-160, 0.0
	see := func() {
		car := domain.Car{ID: 7, Laps: domain.Reliable(uint32(metres / length)),
			LapDistanceM: domain.Reliable(math.Mod(metres, length)), InPits: domain.Reliable(false)}
		if last > 0 {
			car.LastLapS = domain.Reliable(last)
		}
		o := &domain.Observation{State: domain.State{SourceState: domain.SourceStateLive, Cars: []domain.Car{car},
			Player:  &domain.Player{Car: 7},
			Session: domain.Session{ElapsedS: domain.Reliable(clock), TrackLengthM: domain.Reliable(length)}}}
		if err := c.Observe(o); err != nil {
			t.Fatal(err)
		}
		var photo domain.Photo
		c.Latest(&photo)
		f.series.Observe(&photo.Snapshot)
	}
	run := func(seconds, step float64) {
		for range int(math.Round(seconds / step)) {
			clock, metres = clock+step, metres+speed*step
			see()
		}
	}
	see()
	run(1.6, 0.2) // a 32 m de meta
	run(0.8, 0.8) // el cruce cae en un intervalo de 0,8 s
	cross := clock - 0.4
	second := cross + length/speed
	run(second-clock-0.2, 0.2)
	run(0.8, 0.8)
	run(1, 0.2)
	// El oficial de la vuelta dice que la segunda empezó medio segundo después
	// de lo interpolado: el inicio se retrasa.
	last = length/speed + 0.3
	run(20, 0.2)
	f.series.Flush()
	laps := map[uint32][]LapSample{}
	gaps := map[uint32]bool{}
	for len(f.queue.C) != 0 {
		chunk := f.chunk()
		if err := chunk.validate(); err != nil {
			t.Fatal(err)
		}
		laps[chunk.Block.Lap] = append(laps[chunk.Block.Lap], chunk.Block.Samples...)
		gaps[chunk.Block.Lap] = gaps[chunk.Block.Lap] || chunk.Block.Gap
	}
	got := laps[2]
	if gaps[2] || len(got) < 90 {
		t.Fatalf("vuelta 2: hueco %v, %d muestras", gaps[2], len(got))
	}
	for i := 1; i < len(got); i++ {
		a, b := got[i-1], got[i]
		if b.ElapsedS.Level != domain.QualityReliable || b.ElapsedS.Value <= a.ElapsedS.Value || b.DistanceM.Value <= a.DistanceM.Value {
			t.Fatalf("muestra %d: de %+v a %+v", i, a, b)
		}
	}
	if first := got[0].ElapsedS.Value; first > 0.8 {
		t.Fatalf("la vuelta empieza en %v", first)
	}
	// La vuelta de entrada va como estimada: nadie vio dónde empezó.
	if entry := laps[0]; len(entry) == 0 || entry[0].ElapsedS != domain.Estimated(0.0) {
		t.Fatalf("vuelta de entrada: %+v", entry)
	}
}

// timed es una foto con reloj de sesión; sin elapsed, el coche no trae tiempo.
func timed(lap uint32, clock, distance float64, elapsed domain.Quality[float64]) domain.State {
	s := lapState(lap, distance, 0)
	s.Cars[0].LapElapsedS = elapsed
	s.Session.ElapsedS = domain.Reliable(clock)
	return s
}

// La serie no fecha nada: publica como fiable el tiempo del coche, cuenta como
// estimada la vuelta de entrada y espera a que se feche la siguiente.
func TestSeriesUsesTheCarTimeAndCountsOnlyTheEntryLap(t *testing.T) {
	f := newFeed(t, 1, 8)
	none := domain.Quality[float64]{}
	f.see(timed(0, 100, 600, none))
	f.see(timed(0, 107, 990, none))
	f.see(timed(1, 107.4, 30, none)) // cruce aún sin fechar
	f.see(timed(1, 107.6, 40, domain.Estimated(0.5)))
	f.series.Flush()
	entry, next := f.chunk().Block, f.chunk().Block
	if len(entry.Samples) != 2 || entry.Samples[0].ElapsedS != domain.Estimated(0.0) || entry.Samples[1].ElapsedS != domain.Estimated(7.0) {
		t.Fatalf("entrada: %+v", entry)
	}
	if next.Gap || len(next.Samples) != 1 || next.Samples[0].ElapsedS != domain.Reliable(0.5) {
		t.Fatalf("vuelta nueva: %+v", next)
	}
}
