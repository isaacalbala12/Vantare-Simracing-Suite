package livestrategy

// Revisión 13: simulador independiente del de cmd/lmu-simulado. Física propia,
// verdad propia y un piloto que obedece. Pasa por el núcleo real.

import (
	"fmt"
	"math"
	"math/rand/v2"
	"sort"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
)

type r13Rival struct {
	pace, ahead float64
	better      float64 // fracción que mejora su ritmo hasta el final
	retires     float64 // instante; 0, nunca
	endSlow     float64 // segundos perdidos en la vuelta en que se agota el reloj
}

type r13Race struct {
	seed                   uint64
	dur                    float64
	laps                   int // 0, por tiempo
	pace, stint            float64
	growth                 float64 // consumo extra por vuelta, acumulado
	noise                  float64 // ± del consumo de cada vuelta
	paceNoise              float64
	save                   [2]int // vueltas en que ahorra un 10 %
	rains, yellows, losses [][2]float64
	wet                    float64 // consumo en mojado
	partial                int     // vuelta con repostaje de dos vueltas; 0, nunca
	driver                 float64 // consumo del segundo piloto, tras la primera parada
	through                int     // vuelta con paso por boxes sin repostar
	garage                 int     // vuelta en que vuelve al garaje 60 s
	open                   float64 // fracción de carrera al abrir Vantare
	rivals                 []r13Rival
	sooner                 float64 // cuánto adelanta la parada dentro de la ventana: 1, en la primera vuelta
	noLength               bool
	early                  float64 // s que el contador se adelanta en meta
	zeroLevel              []float64
	clockDead              [2]float64 // el reloj marca 0 entre estos instantes
	ve                     float64    // depósitos de energía por depósito de gasolina; 0, sin energía
	config                 Config
	stored                 Stored  // consumo guardado de otras sesiones
	acc                    bool    // la fuente es ACC
	game                   float64 // su fuelXLap, por el consumo real; 0, no lo da
	mute                   bool    // sin nivel: no hay consejo
	openLaps               float64 // Vantare no se abre hasta que queden estas vueltas
	alone                  bool    // abierto Vantare, el piloto solo entra si se lo dicen
	step                   float64 // s entre fotos
	pitAt                  float64 // entrada para las pruebas de radio, 0 deja el 94 % habitual
	// order, si está, es lo que lee un piloto que solo entra con la orden: en la
	// última vuelta segura, o sin ventana cuando ya no le da para otras dos.
	order      func(Advice) order
	late       float64 // consumo en la segunda mitad; 0, igual
	levelNoise float64 // ± de la lectura del nivel, en vueltas
	see        func(at float64, laps int, done, level float64, a Advice)
	radio      func(now time.Duration, photo *domain.Snapshot, progress float64)
}

type order struct {
	stop, noWindow bool
	last           uint64
	fuel, energy   float64
	stops          int
}

type r13Score struct {
	dry, dryBlind    int // tirado: con consejo a la vista, o sin ninguno
	dryClosed        int // de los ciegos, los de antes de abrir Vantare
	rescue           int // entró por su cuenta porque no había ventana
	falseRuns        int
	falseEnd         int // en la entrada a boxes, sin gasolina para volver a ella
	worst            float64
	windowBad        int
	windowWorst      float64
	flips, silent    int
	photos, stops    int
	hours, left      float64
	odd              map[string]int
	windowNear       int // ídem, a tres vueltas o menos de parar
	broken           int // paró en la ventana y le siguen pidiendo las mismas paradas
	brokenAt         string
	changes          int // todo lo que percibe el piloto fuera de eventos
	extra            int // paradas de más sobre las que hacían falta
	kinds            map[Change]int
	quiet            float64 // horas sin eventos
	note             string
	firstFalse, fact string
}

func (r r13Race) String() string {
	kind := "por tiempo"
	if r.laps > 0 {
		kind = fmt.Sprintf("a %d vueltas", r.laps)
	}
	return fmt.Sprintf("semilla %d, %s %.0f s, vuelta %.1f s, tramo %.1f v, crece %.2f %%/v, lluvias %.0f, amarillas %.0f, rivales %+v, ahorro %v, piloto2 %.2f, abre %.2f",
		r.seed, kind, r.dur, r.pace, r.stint, 100*r.growth, r.rains, r.yellows, r.rivals, r.save, r.driver, r.open)
}

type r13Car struct {
	laps                       int
	done, lapS, crossed        float64
	last, best, stopped, total float64
	gone                       bool
	loose                      bool // ya gastó su vuelta lenta final
}

func r13In(spans [][2]float64, at float64) bool {
	for _, s := range spans {
		if at >= s[0] && at < s[1] {
			return true
		}
	}
	return false
}

func r13Run(r r13Race) (s r13Score) {
	const dt, capacity = 0.5, 90.0
	s.odd, s.kinds = map[string]int{}, map[Change]int{}
	rng := rand.New(rand.NewPCG(r.seed, 13))
	sensor := rand.New(rand.NewPCG(r.seed, 14))
	jitter := func(v float64) float64 { return 1 - v + 2*v*rng.Float64() }
	if r.step == 0 {
		r.step = 2
	}
	entry := r.pitAt
	if entry == 0 {
		entry = .94
	}
	base := capacity / r.stint
	cars := make([]r13Car, 1+len(r.rivals))
	cars[0].lapS = r.pace
	for i, v := range r.rivals {
		cars[i+1].lapS, cars[i+1].done = v.pace, v.ahead
	}
	level, energy := capacity, 1.0
	used := 0.0
	factor, driver := jitter(r.noise), 1.0
	nucleus := core.New(1)
	defer nucleus.Close()
	engine := New(r.config)
	engine.SetStored(r.stored)
	player := domain.Player{Car: 1}
	o := domain.Observation{State: domain.State{SourceState: domain.SourceStateLive, Player: &player, Cars: make([]domain.Car, len(cars)),
		Session: domain.Session{ID: 1, Kind: domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace})}}}
	class := &domain.Class{Name: "LMP2"}
	if r.ve > 0 {
		class.Name = "LMGT3"
	}
	if r.acc {
		class.Name, o.Origin.Source.Simulator = "Pro", "acc"
	}
	if !r.noLength {
		o.State.Session.TrackLengthM = domain.Reliable(5000.0)
	}
	if r.laps > 0 {
		o.State.Session.LapsTotal = domain.Reliable(uint32(r.laps))
	}
	type moment struct {
		at, used, level, done float64
		laps                  int
		a                     Advice
		pits, event           bool
	}
	var seen []moment
	var lapUsed []float64
	var photo domain.Photo
	var advice Advice
	next, flag, end, eventUntil := 0.0, false, false, 0.0
	in, target, addTo, through := false, 0.0, 0.0, false
	garageUntil, decided, promised := 0.0, -1, 0
	zero := r.zeroLevel
	opened := false
	for at := 0.0; !end && at < 3*r.dur+7200; at += dt {
		yellow, wet := r13In(r.yellows, at), r13In(r.rains, at)
		lead := 0
		for i := range cars {
			if !cars[i].gone && (cars[lead].gone || cars[i].total > cars[lead].total) {
				lead = i
			}
		}
		wasFlag := flag
		playerCrossed, playerCross, flagAt := false, 0.0, math.Inf(1)
		for i := range cars {
			c := &cars[i]
			if c.gone {
				continue
			}
			if i > 0 && r.rivals[i-1].retires > 0 && at > r.rivals[i-1].retires {
				c.gone, c.total = true, -1
				continue
			}
			if i > 0 && !c.loose && r.rivals[i-1].endSlow > 0 && at >= r.dur-5 && r.laps == 0 {
				c.stopped, c.loose = r.rivals[i-1].endSlow, true
			}
			if c.stopped > 0 {
				c.stopped -= dt
				continue
			}
			if i == 0 && at < garageUntil {
				continue
			}
			move := dt / c.lapS
			if yellow {
				move /= 1.7
			}
			if wet {
				move /= 1.1
			}
			c.done += move
			if i == 0 {
				use := move * base * factor * driver * (1 + r.growth*float64(c.laps))
				if c.laps >= r.save[0] && c.laps < r.save[1] {
					use *= .9
				}
				if r.late > 0 && at > r.dur/2 {
					use *= r.late
				}
				if yellow {
					use *= .5
				}
				if wet {
					use *= r.wet
				}
				used += use
				level -= use
				if r.ve > 0 {
					energy -= use / capacity / r.ve
				}
			}
			if c.done >= 1 {
				c.done--
				c.laps++
				cross := at + dt - c.done*c.lapS
				c.last, c.crossed = cross-c.crossed, cross
				if c.best == 0 || c.last < c.best {
					c.best = c.last
				}
				pace := r.pace
				if i > 0 {
					pace = r.rivals[i-1].pace * (1 - r.rivals[i-1].better*min(1, at/r.dur))
				}
				c.lapS = pace * jitter(r.paceNoise)
				if i == lead && (r.laps == 0 && cross >= r.dur || r.laps > 0 && c.laps >= r.laps) {
					flag = true
					if !wasFlag {
						flagAt = cross
					}
				}
				if i == 0 {
					lapUsed = append(lapUsed, used)
					factor = jitter(r.noise)
					playerCrossed, playerCross = true, cross
				}
			}
			c.total = float64(c.laps) + c.done
		}
		if playerCrossed && flag && (wasFlag || flagAt <= playerCross) {
			end = true
		}
		me := &cars[0]
		if end {
			break
		}
		if level <= 0 || r.ve > 0 && energy <= 0 {
			if advice.Shown() == "" {
				s.dryBlind++
				if !opened {
					s.dryClosed++
				}
			} else {
				s.dry++
				if s.fact == "" {
					s.fact = fmt.Sprintf("tirado en la vuelta %d (%.0f s): %+v", me.laps+1, at, advice)
				}
			}
			level, energy = capacity, 1
			eventUntil = at + 3*r.pace
		}
		// El piloto decide en la entrada a boxes con lo que lee.
		if !in && me.done > entry && decided != me.laps {
			decided = me.laps
			want := false
			target, addTo, through = 0, 0, false
			first := advice.FirstStopLap
			if first == 0 { // sin primera vuelta publicada
				first = advice.LastStopLap
			}
			when := advice.LastStopLap - uint64(r.sooner*float64(advice.LastStopLap-first))
			perLap := base * driver * (1 + r.growth*float64(me.laps))
			stop := advice.Shown() == Stop
			byWindow := stop && advice.LastStopLap > 0 && when <= uint64(me.laps+1)
			noWindow := r.alone && opened && stop && advice.LastStopLap == 0
			fuelAdd, energyAdd, stops := advice.Fuel.Add, advice.Energy.Add, advice.MinimumStops
			if r.order != nil {
				o := r.order(advice)
				byWindow = o.stop && o.last > 0 && o.last <= uint64(me.laps+1)
				noWindow = o.stop && o.last == 0 && o.noWindow && level < 2.06*perLap
				fuelAdd, energyAdd, stops = o.fuel, o.energy, o.stops
			}
			switch {
			case r.partial > 0 && me.laps == r.partial:
				want, target = true, level+2*base
			case r.through > 0 && me.laps == r.through:
				want, through = true, true
			case byWindow:
				want, addTo = true, fuelAdd
				if promised > 0 && stops >= promised {
					s.broken++
					if s.brokenAt == "" {
						s.brokenAt = fmt.Sprintf("vuelta %d: prometía %d contando la anterior; ahora %+v", me.laps+1, promised, advice)
					}
				}
				promised = stops
				if r.ve > 0 {
					addTo = max(addTo, energyAdd*capacity*r.ve)
				}
			case noWindow: // «no llegas», sin ventana
				want, target = true, capacity
			case level < 1.06*perLap && !(r.alone && opened): // último recurso
				want, target = true, capacity
				s.rescue++
				if s.note == "" {
					s.note = fmt.Sprintf("rescate en la vuelta %d (%.0f s): %+v", me.laps+1, at, advice)
				}
			}
			if want {
				if target == 0 && addTo == 0 && !through {
					s.stops++ // le mandan entrar y no cargar nada: también es una parada
				}
				in = true
				me.stopped = 0
			}
		}
		if in && me.done > .02 && me.done < .5 && (target > 0 || addTo > 0 || through) {
			if !through {
				me.stopped = 40
				if addTo > 0 {
					level = min(capacity, level+addTo)
				} else {
					level = min(capacity, max(level, target))
				}
				if r.ve > 0 {
					energy = min(1, level/capacity/r.ve)
				}
				s.stops++
				if r.driver > 0 && s.stops == 1 {
					driver = r.driver
				}
			}
			target, addTo, through = 0, 0, false
		}
		if in && me.done > .05 && me.done < .5 && me.stopped <= 0 {
			in = false
		}
		if r.garage > 0 && me.laps == r.garage && me.done > .4 {
			r.garage, garageUntil = 0, at+60
			me.done = .02
			level = capacity
			in, target = true, 0
		}
		garage := at < garageUntil
		if in || yellow || garage || r13In(r.losses, at) || wet {
			eventUntil = max(eventUntil, at+3.2*r.pace)
		}
		if at < next || !opened && (at < r.open*r.dur || r.openLaps > 0 && level > r.openLaps*base) {
			continue
		}
		opened = true
		next = at + r.step
		if r13In(r.losses, at) {
			next = at + dt
			nucleus.Tick(time.Duration((at + dt) * float64(time.Second)))
			nucleus.Latest(&photo)
			now := time.Duration((at + dt) * float64(time.Second))
			advice = engine.Update(&photo.Snapshot, now)
			if r.radio != nil {
				r.radio(now, nil, me.done)
			}
			continue
		}
		now := time.Duration((at + dt) * float64(time.Second))
		o.Origin.ReceivedAt = now
		se := &o.State.Session
		se.ElapsedS = domain.Reliable(at + dt)
		se.RemainingS = domain.Quality[float64]{}
		if r.laps == 0 {
			se.RemainingS = domain.Reliable(max(0, r.dur-at-dt))
			if at >= r.clockDead[0] && at < r.clockDead[1] {
				se.RemainingS.Value = 0
			}
		}
		se.GamePhase = domain.PhaseGreen
		if yellow {
			se.GamePhase = domain.PhaseFullCourseYellow
		}
		se.Weather.Rain = domain.Reliable(0.0)
		if wet {
			se.Weather.Rain.Value = .3
		}
		o.State.DrivingSituation = domain.DrivingSituationOnTrack
		if garage {
			o.State.DrivingSituation = domain.DrivingSituationGarage
		}
		order := make([]int, len(cars))
		for i := range order {
			order[i] = i
		}
		sort.SliceStable(order, func(a, b int) bool { return cars[order[a]].total > cars[order[b]].total })
		for p, i := range order {
			c := &cars[i]
			laps := c.laps
			if r.early > 0 && (1-c.done)*c.lapS < r.early {
				laps++
			}
			o.State.Cars[i] = domain.Car{ID: domain.CarID(i + 1), Class: class, Position: domain.Reliable(uint32(p + 1)), Laps: domain.Reliable(uint32(laps)),
				InPits: domain.Reliable(i == 0 && (in || garage)), LapDistanceM: domain.Reliable(math.Mod(c.done, 1) * 5000), EstimatedLapS: domain.Reliable(c.lapS)}
			if i > 0 {
				o.State.Cars[i].EstimatedLapS.Value = r.rivals[i-1].pace
			}
			if c.best > 0 {
				o.State.Cars[i].BestLapS, o.State.Cars[i].LastLapS = domain.Reliable(c.best), domain.Reliable(c.last)
			}
		}
		read := level
		if r.levelNoise > 0 {
			read = max(0, min(capacity, level+base*r.levelNoise*(2*sensor.Float64()-1)))
		}
		if len(zero) > 0 && at >= zero[0] {
			read, zero = 0, zero[1:]
		}
		player.Fuel = domain.Fuel{CapacityL: domain.Reliable(capacity), LevelL: domain.Reliable(read)}
		if r.mute {
			player.Fuel.LevelL = domain.Quality[float64]{}
		}
		if r.game > 0 {
			player.Fuel.PerLapL = domain.Reliable(r.game * base)
		}
		if r.ve > 0 {
			player.Fuel.Energy = domain.Reliable(energy)
		}
		if err := nucleus.Observe(&o); err != nil {
			panic(err)
		}
		nucleus.Latest(&photo)
		advice = engine.Update(&photo.Snapshot, now)
		if r.radio != nil {
			view := photo.Snapshot
			player := *view.State.Player
			view.State.Player = &player
			view.State.Cars = append([]domain.Car(nil), view.State.Cars...)
			player.Strategy = domain.Estimated(advice.Published())
			car := view.State.PlayerCar()
			car.LapElapsedS = domain.Reliable(max(0, at+dt-me.crossed))
			car.CurrentSector = domain.Reliable(uint8(min(2, int(me.done*3))))
			if me.last > 0 {
				car.LastSectorsS = []domain.Quality[float64]{domain.Reliable(me.last / 3), domain.Reliable(me.last / 3)}
			}
			r.radio(now, &view, me.done)
		}
		if r.see != nil {
			r.see(at, me.laps, me.done, level, advice)
		}
		seen = append(seen, moment{at, used, level, me.done, me.laps, advice, in || garage, at < eventUntil})
	}
	// Verdad contra consejo.
	s.left = level / base
	total := len(lapUsed)
	if total == 0 {
		return s
	}
	final := lapUsed[total-1]
	before, badLap, bad := Action(""), -1, false
	s.extra = s.stops - int(math.Ceil(max(0, final+r.config.Fuel.Amount-capacity)/capacity))
	var watch Watcher
	for i := range seen {
		m := &seen[i]
		a := &m.a
		if m.laps >= total {
			break
		}
		if i > 0 {
			s.hours += (m.at - seen[i-1].at) / 3600
		}
		shown := a.Shown()
		if c := watch.See(*a); !m.event && m.laps >= int(r.open*float64(total))+5 {
			if c != 0 {
				s.changes++
				s.kinds[c]++
			}
			if i > 0 {
				s.quiet += (m.at - seen[i-1].at) / 3600
			}
		}
		if !m.pits && m.laps > int(r.open*float64(total))+4 {
			s.photos++
			if shown == "" {
				s.silent++
			}
		}
		if shown != "" && before != "" && shown != before && !m.event {
			s.flips++
		}
		if shown != "" {
			before = shown
		}
		if m.pits {
			before = ""
		}
		lack := (final+r.config.Fuel.Amount-m.used-m.level)/base + r.config.Fuel.Laps*.95
		if a.Action == Finish && lack > .01 {
			if m.done > .9 && !m.pits && m.level/base < 2-m.done {
				s.falseEnd++
			}
			if !bad {
				s.falseRuns++
				if s.firstFalse == "" {
					s.firstFalse = fmt.Sprintf("«llegas» falso en la vuelta %d de %d, faltan %.2f v; decía carrera %d, margen %.2f, %s", m.laps+1, total, lack, a.RaceLaps, a.MarginLaps, a.Confidence)
				}
			}
			bad, s.worst = true, max(s.worst, lack)
		} else if a.Action != Finish || lack <= 0 {
			bad = false
		}
		if l := int(a.LastStopLap); a.Action == Stop && l > 0 && l <= total && m.laps != badLap {
			if short := (lapUsed[l-1] - m.used - m.level) / base; short > .01 {
				badLap = m.laps
				s.windowBad++
				if l-m.laps <= 3 {
					s.windowNear++
				}
				s.windowWorst = max(s.windowWorst, short)
			}
		}
		// Contradicciones que leería el piloto.
		odd := func(ok bool, name string) {
			if ok {
				s.odd[name]++
			}
		}
		odd(shown == Stop && a.MarginLaps > 0, "«no llegas» con margen positivo")
		odd(shown == Finish && a.MarginLaps < 0, "«llegas» con margen negativo")
		odd(a.FirstStopLap > a.LastStopLap, "primera vuelta después de la última")
		odd(shown != "" && a.LastStopLap > 0 && int(a.LastStopLap) <= m.laps, "ventana ya pasada")
		odd(shown == Stop && a.LastStopLap > 0 && int(a.LastStopLap) >= m.laps+a.RaceLaps, "parar al acabar la carrera")
		odd(shown == Stop && a.MinimumStops == -1, "paradas -1")
		odd(shown == Stop && a.FirstStopLap > 0 && a.FirstStopLap <= uint64(m.laps), "primera vuelta ya pasada")
		odd(a.Action == Stop && a.SavingPerLap > .12, "ahorro > 12 %")
		odd(a.Action == Stop && a.SavingPerLap > .5, "ahorro > 50 %")
		odd(!finite(a.MarginLaps) || !finite(a.SavingPerLap), "no finito")
		odd(shown == Stop && a.LastStopLap > 0 && a.Fuel.Add == 0 && a.Energy.Add == 0, "parar y cargar 0")
	}
	return s
}
