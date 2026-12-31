package livestrategy

import (
	"math/rand/v2"
	"testing"

	"vantare/core/internal/domain"
)

// storedFor es lo que habrían guardado cinco sesiones de esta carrera,
// escalado: 1, acertado.
func storedFor(r r13Race, scale float64) Stored {
	rng := rand.New(rand.NewPCG(r.seed, 49))
	base := 90 / r.stint
	var laps []Lap
	for range 100 {
		lap := Lap{Fuel: scale * base * (1 - r.noise + 2*r.noise*rng.Float64())}
		if r.ve > 0 {
			lap.Energy = lap.Fuel / 90 / r.ve
		}
		laps = append(laps, lap)
	}
	return High(laps)
}

// casiSeco abre Vantare cuando quedan estas vueltas y el piloto solo entra si
// se lo dicen. Cuenta cuántos se quedan tirados con él abierto.
func casiSeco(laps, scale float64) (dry int) {
	for _, f := range r13Families {
		if f.name != "limpia" && f.name != "abierto a mitad" && f.name != "consumo que crece" {
			continue
		}
		for seed := range uint64(150) {
			r := r13Make(f, seed+1)
			r.open, r.openLaps, r.alone = 0.2, laps, true
			if scale > 0 {
				r.stored = storedFor(r, scale)
			}
			s := r13Run(r)
			dry += s.dry + s.dryBlind - s.dryClosed
		}
	}
	return dry
}

func TestGuardadoCasiSeco(t *testing.T) {
	// Con 1,3 vueltas quedan 2 de 450: se abren con el reloj ya a cero y sin
	// reloj el motor no aconseja, haya o no consumo guardado.
	for _, laps := range []float64{2, 3} {
		for _, scale := range []float64{0, 0.85, 1, 1.15} {
			dry := casiSeco(laps, scale)
			t.Logf("abierto con %.1f vueltas, guardado x%.2f: %d tirados de 450", laps, scale, dry)
			if scale > 0 && dry > 0 {
				t.Errorf("abierto con %.1f vueltas, guardado x%.2f: %d tirados", laps, scale, dry)
			}
		}
	}
}

// Con consumo guardado, acertado o un 15 % errado, nadie se queda tirado al
// abrir Vantare a mitad de carrera.
func TestGuardadoAbiertoAMitad(t *testing.T) {
	for _, f := range r13Families {
		if f.name != "abierto a mitad" {
			continue
		}
		for _, scale := range []float64{0.85, 1, 1.15} {
			dry := 0
			for seed := range uint64(150) {
				r := r13Make(f, seed+1)
				r.stored = storedFor(r, scale)
				s := r13Run(r)
				dry += s.dry + s.dryBlind - s.dryClosed
			}
			if dry > 0 {
				t.Errorf("guardado x%.2f: %d tirados", scale, dry)
			}
		}
	}
}

// Con el consumo guardado acertado el consejo no cambia más que sin él.
func TestGuardadoNoSeDesdice(t *testing.T) {
	flips := map[float64]int{}
	for _, f := range r13Families {
		if f.name != "limpia" && f.name != "consumo que crece" && f.name != "para en la primera" {
			continue
		}
		for _, scale := range []float64{0, 1} {
			for seed := range uint64(150) {
				r := r13Make(f, seed+1)
				if scale > 0 {
					r.stored = storedFor(r, scale)
				}
				flips[scale] += r13Run(r).flips
			}
		}
	}
	if flips[1] > flips[0] {
		t.Errorf("con guardado %d cambios de consejo; sin él, %d", flips[1], flips[0])
	}
}

// Con gasolina de sobra y pocas vueltas por delante, el guardado acertado no
// ordena parar más que no tener nada.
func TestGuardadoSinOrdenesFalsas(t *testing.T) {
	const seeds = 30
	for _, c := range []struct{ laps, left int }{
		{4, 4}, {5, 5}, {6, 6}, {8, 8}, {12, 12}, {30, 3}, {30, 4}, {30, 5},
	} {
		for _, spare := range []float64{.4, .7, 1, 1.5} {
			var orders, now [2]int
			for i, scale := range []float64{0, 1} {
				for seed := range uint64(seeds) {
					r := r13Race{seed: seed + 1, laps: c.laps, dur: float64(c.laps) * 100, pace: 100, noise: .03, paceNoise: .01, wet: .88,
						stint: float64(c.laps) + spare, rivals: []r13Rival{{pace: 101}}}
					if c.left < c.laps {
						r.open = float64(c.laps-c.left)/float64(c.laps) + .003
					}
					if scale > 0 {
						r.stored = storedFor(r, scale)
					}
					stop, box := 0, 0
					r.see = func(_ float64, _ int, _, _ float64, a Advice) {
						if a.Shown() == Stop {
							stop = 1
							if a.Alert == AlertNow {
								box = 1
							}
						}
					}
					r13Run(r)
					orders[i], now[i] = orders[i]+stop, now[i]+box
				}
			}
			if orders[1] > orders[0] || now[1] > now[0] {
				t.Errorf("%d vueltas, quedan %d, sobran %.1f: «no llegas» %d y «para ya» %d de %d; sin guardado, %d y %d",
					c.laps, c.left, spare, orders[1], now[1], seeds, orders[0], now[0])
			}
		}
	}
}

// Con una vuelta propia medida, el consejo es el mismo que sin nada guardado.
func TestGuardadoSeOlvidaConUnaVueltaPropia(t *testing.T) {
	for _, energy := range []bool{false, true} {
		var seen [2][]Advice
		for i, stored := range []Stored{{}, {Fuel: 4, Energy: .08, FuelTypical: 4, EnergyTypical: .08}} {
			e := New(Config{})
			e.SetStored(stored)
			for s := 50.0; s <= 700; s++ {
				p := foto(s, func(st *domain.State) {
					st.Session.Kind = domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace})
					st.Session.LapsTotal = domain.Reliable(uint32(20))
					st.Cars[0].Position = domain.Reliable(uint32(1))
					if energy { // sin lectura de energía: solo se mira la gasolina
						st.Cars[0].Class = &domain.Class{Name: "LMGT3"}
					}
					st.Player.Fuel.LevelL = domain.Reliable(43 - s/50)
				})
				if a := e.Update(p, p.Origin.ReceivedAt); s >= 300 {
					seen[i] = append(seen[i], a)
				}
			}
		}
		for n := range seen[0] {
			// La hora del último consejo afirmado puede diferir en la foto del cambio.
			if a, b := seen[0][n], seen[1][n]; a != b {
				t.Fatalf("energía %v, foto %d: sin guardado %+v; con él %+v", energy, n, a, b)
			}
		}
	}
}
