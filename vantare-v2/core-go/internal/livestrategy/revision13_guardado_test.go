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
	for _, laps := range []float64{1.3, 2, 3} {
		without := 0
		for _, scale := range []float64{0, 0.85, 1, 1.15} {
			dry := casiSeco(laps, scale)
			t.Logf("abierto con %.1f vueltas, guardado x%.2f: %d tirados de 450", laps, scale, dry)
			// La primera media vuelta es como sin nada guardado: algún caso no llega a tiempo.
			if scale == 0 {
				without = dry
			} else if dry > without {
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

// mezcla es lo guardado tras tantas vueltas normales como con el consumo al
// doble: el típico queda en el doble.
func mezcla(r r13Race) Stored {
	var laps []Lap
	for i := range 80 {
		fuel := 90 / r.stint * (.97 + .06*float64(i%7)/6)
		if i >= 40 {
			fuel *= 2
		}
		laps = append(laps, Lap{Fuel: fuel})
	}
	return High(laps)
}

// Con gasolina de sobra y pocas vueltas por delante, lo guardado no hace parar
// más que no tener nada: ni acertado, ni un 15 % alto, ni mezclado con sesiones
// al doble de consumo. El acertado además no lo dice.
func TestGuardadoSinOrdenesFalsas(t *testing.T) {
	const seeds = 30
	stores := []func(r13Race) Stored{
		func(r13Race) Stored { return Stored{} },
		func(r r13Race) Stored { return storedFor(r, 1) },
		func(r r13Race) Stored { return storedFor(r, 1.15) },
		mezcla,
	}
	for _, c := range []struct{ laps, left int }{
		{4, 4}, {5, 5}, {6, 6}, {8, 8}, {12, 12}, {30, 3}, {30, 4}, {30, 5},
	} {
		for _, spare := range []float64{.4, .7, 1, 1.5} {
			var said, now, stops [4]int
			for i, stored := range stores {
				for seed := range uint64(seeds) {
					r := r13Race{seed: seed + 1, laps: c.laps, dur: float64(c.laps) * 100, pace: 100, noise: .03, paceNoise: .01, wet: .88,
						stint: float64(c.laps) + spare, rivals: []r13Rival{{pace: 101}}}
					if c.left < c.laps {
						r.open = float64(c.laps-c.left)/float64(c.laps) + .003
					}
					r.stored = stored(r)
					stop, box := 0, 0
					r.see = func(_ float64, _ int, _, _ float64, a Advice) {
						if a.Shown() == Stop {
							stop = 1
							if a.Alert == AlertNow {
								box = 1
							}
						}
					}
					s := r13Run(r)
					said[i], now[i], stops[i] = said[i]+stop, now[i]+box, stops[i]+min(1, s.stops)
				}
			}
			// Con un dato malo se admite un «para ya» suelto al abrir a 3.
			loose := 0
			if c.left == 3 && spare < .5 {
				loose = 1
			}
			if said[1] > said[0] || now[1] > now[0] || stops[1] > stops[0] ||
				now[2] > now[0]+loose || stops[2] > stops[0] || now[3] > now[0]+loose || stops[3] > stops[0] {
				t.Errorf("%d vueltas, quedan %d, sobran %.1f, de %d (sin, acertado, 15 %% alto, mezcla): «no llegas» %v, «para ya» %v, paradas %v",
					c.laps, c.left, spare, seeds, said, now, stops)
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

// carrera es foto de una carrera de 20 vueltas en la que la gasolina da para
// gasto de 2 l.
func carrera(e *Engine, s, level float64, change func(*domain.State)) Advice {
	p := foto(s, func(st *domain.State) {
		st.Session.Kind = domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace})
		st.Session.LapsTotal = domain.Reliable(uint32(20))
		st.Cars[0].Position = domain.Reliable(uint32(1))
		st.Player.Fuel.LevelL = domain.Reliable(level - (s-100)/50)
		if change != nil {
			change(st)
		}
	})
	return e.Update(p, p.Origin.ReceivedAt)
}

// Sin lectura de energía y con el nivel justo, el ruido no hace parpadear.
func TestGuardadoSinEnergiaNoParpadea(t *testing.T) {
	e := New(Config{})
	e.SetStored(Stored{Fuel: 2.05, FuelTypical: 2})
	changes, prev := 0, Action("")
	for n := range 896 {
		s := 120 + float64(n)*.2
		a := carrera(e, s, 38+.02*float64(1-2*(n%2)), func(st *domain.State) { st.Cars[0].Class = &domain.Class{Name: "LMGT3"} })
		if n > 0 && a.Shown() != prev {
			changes++
		}
		prev = a.Shown()
	}
	if changes > 2 {
		t.Errorf("%d cambios", changes)
	}
}

// Lo guardado es de seco: con lluvia o pista mojada no se usa.
func TestGuardadoNoEnMojado(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*domain.State)
		want   Action
	}{
		"seco":         {nil, Stop},
		"lluvia":       {func(s *domain.State) { s.Session.Weather.Rain = domain.Reliable(.3) }, ""},
		"pista húmeda": {func(s *domain.State) { s.Session.Weather.TrackWetness = domain.Reliable(.07) }, ""},
	} {
		e := New(Config{})
		e.SetStored(Stored{Fuel: 2, FuelTypical: 2})
		var a Advice
		for s := 120.0; s <= 190; s++ {
			a = carrera(e, s, 10, c.change)
		}
		if a.Shown() != c.want {
			t.Errorf("%s: %+v", name, a)
		}
		// Una vez mojado no vuelve, aunque seque.
		if c.want == "" {
			for s := 191.0; s <= 198; s++ {
				if a = carrera(e, s, 10, nil); a.Shown() != "" {
					t.Errorf("%s y luego seco: %+v", name, a)
				}
			}
		}
	}
}

// Basta con que no alcance la energía, o la reserva del plan.
func TestGuardadoEnergiaYReserva(t *testing.T) {
	e := New(Config{})
	e.SetStored(Stored{Fuel: 2, FuelTypical: 2, Energy: .08, EnergyTypical: .08})
	var a Advice
	for s := 120.0; s <= 190; s++ {
		a = carrera(e, s, 80, func(st *domain.State) {
			st.Cars[0].Class = &domain.Class{Name: "LMGT3"}
			st.Player.Fuel.Energy = domain.Reliable(.5 - (s-100)/1250)
		})
	}
	if a.Shown() != Stop {
		t.Errorf("energía: %+v", a)
	}
	full := tank{level: 10.5, rate: 2, typical: 2}
	if full.short(5) {
		t.Error("sin reserva llega")
	}
	full.reserve = Reserve{Laps: 1}
	if !full.short(5) {
		t.Error("con la reserva del plan no llega")
	}
}

// La gasolina ya medida por el núcleo dice «para esta vuelta» igual, y en la
// misma foto, haya o no energía guardada: acertada, o tan alta que por ella no
// habría ni ventana.
func TestGuardadoNoTocaElRecursoMedido(t *testing.T) {
	for name, c := range map[string]struct{ stored, energy float64 }{
		"acertada": {.0167, .9}, "inflada": {.03, .025},
	} {
		engines := [2]*Engine{New(Config{}), New(Config{})}
		engines[1].SetStored(Stored{Fuel: 2, FuelTypical: 2, Energy: c.stored, EnergyTypical: c.stored})
		now := 0
		for n := range 600 {
			s := 120 + float64(n)*.2
			var got [2]Advice
			for i, e := range engines {
				got[i] = carrera(e, s, 4.6, func(st *domain.State) {
					st.Cars[0].Class = &domain.Class{Name: "LMGT3"}
					st.Player.Fuel.Energy = domain.Reliable(c.energy - (s-100)/6000)
					st.Player.Fuel.PerLapL = domain.Estimated(2.0)
					for lap := range 3 {
						st.Player.Fuel.History[lap] = domain.FuelLap{Lap: uint32(lap), Liters: 2, Ok: true}
					}
				})
			}
			if got[0].Alert != AlertNow {
				continue // antes de «para esta vuelta» la energía puede pedirlo ya
			}
			now++
			if got[1].Alert != AlertNow || got[0].Shown() != got[1].Shown() || got[0].Fuel.PerLap != got[1].Fuel.PerLap {
				t.Fatalf("%s, %.1f s: sin guardado %+v\ncon él %+v", name, s, got[0], got[1])
			}
		}
		if now == 0 {
			t.Fatal(name, "no llega a «para esta vuelta»")
		}
	}
}
