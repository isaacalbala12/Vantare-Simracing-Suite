package main

import (
	"math"
	"math/rand/v2"
	"slices"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/livestrategy"
)

type strategyScenario struct {
	duration    time.Duration
	timed, late bool
	seed        uint64
	config      livestrategy.Config
	stint       float64 // vueltas de un depósito
	calm        bool    // sin neutralizaciones, lluvia ni repostajes a medias
	obey        bool    // el piloto para en la última vuelta de la ventana y carga lo dicho
	pace        float64 // s por vuelta del piloto
	neutral     [][2]float64
	rivals      []strategyRival
}

// strategyRival es otro coche de la parrilla general.
type strategyRival struct {
	pace     float64 // s por vuelta
	ahead    float64 // vueltas de ventaja al empezar
	every    int     // para cada tantas vueltas; 0, nunca
	atTheEnd bool    // para en su última vuelta
	retires  float64 // instante en que abandona; 0, nunca
}

type strategyCar struct {
	laps        int
	done        float64
	lapS        float64 // lo que tarda esta vuelta en verde
	stopped     float64 // s que le quedan parado
	crossed     float64 // último paso por meta
	last, best  float64
	total       float64 // laps+done
	gone, flag  bool
	justCrossed bool
}

const strategyRain = .25

// simulateStrategy corre una carrera acelerada. El motor solo recibe las fotos
// publicadas hasta ahora; el medidor lo compara después con lo que pasó.
func simulateStrategy(s strategyScenario, write func(time.Duration, livestrategy.Advice) error) (score strategyScore, err error) {
	if s.stint == 0 {
		s.stint = 28
	}
	if s.pace == 0 {
		s.pace = 100
	}
	const capacity, step = 100.0, 0.4
	fuelRate, energyRate := capacity/s.stint, 1.02/s.stint
	rng := rand.New(rand.NewPCG(s.seed, 3049))
	around := func(v, share float64) float64 { return v * (1 - share + 2*share*rng.Float64()) }
	limit := s.duration.Seconds()
	lapsTotal := int(limit / s.pace)
	neutral, rain := s.neutral, [][2]float64(nil)
	if !s.calm {
		if neutral == nil {
			for at := around(1500, .6); at < limit; at += around(9000, .5) {
				neutral = append(neutral, [2]float64{at, at + around(420, .5)})
			}
		}
		for at := around(1200, .4); at < limit; at += around(9000, .3) {
			rain = append(rain, [2]float64{at, at + around(3000, .3)})
		}
	}
	in := func(spans [][2]float64, at float64) bool {
		return slices.ContainsFunc(spans, func(x [2]float64) bool { return at >= x[0] && at < x[1] })
	}

	nucleus := core.New(1)
	defer nucleus.Close()
	engine := livestrategy.New(s.config)
	meter := strategyMeter{reserveLaps: s.config.Fuel.Laps}
	var photo domain.Photo
	cars := make([]strategyCar, 1+len(s.rivals))
	for i := range cars {
		pace := s.pace
		if i > 0 {
			pace = s.rivals[i-1].pace
			cars[i].done = s.rivals[i-1].ahead
		}
		cars[i].lapS = around(pace, .01)
	}
	fuel, energy := capacity, 1.0
	var used [2]float64
	useFuel, useEnergy := around(fuelRate, .05), around(energyRate, .05)
	inPits, neutralLap, flagged, pitLap := false, false, false, -1
	var target, load [2]float64
	stops, noisy, eventEnds := uint32(0), 0, -1
	eventKind := ""
	player := domain.Player{Car: 1}
	o := domain.Observation{State: domain.State{
		SourceState: domain.SourceStateLive, Player: &player, Cars: make([]domain.Car, len(cars)),
		Session: domain.Session{ID: 1, Kind: domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace}), TrackLengthM: domain.Reliable(5000.0)},
	}}
	if !s.timed {
		o.State.Session.LapsTotal = domain.Reliable(uint32(lapsTotal))
	}
	photos := s.pace / 20
	next := 0.0
	order := make([]int, len(cars))
	for i := range order {
		order[i] = i
	}
	me := &cars[0]
	var advice livestrategy.Advice
	finished := false
	for at := 0.0; !finished; at += step {
		yellow, wet := in(neutral, at), in(rain, at)
		slices.SortStableFunc(order, func(a, b int) int { return compara(cars[b].total, cars[a].total) })
		leader := order[0]
		for i := range cars {
			c := &cars[i]
			c.justCrossed = false
			if c.gone {
				continue
			}
			if c.stopped > 0 {
				c.stopped -= step
				continue
			}
			move := step / c.lapS
			if yellow {
				move /= 1.6
			}
			if wet {
				move /= 1.08
			}
			c.done += move
			if i == 0 {
				share := move
				if yellow {
					share *= .6
				}
				fuel, energy = fuel-share*useFuel, energy-share*useEnergy
				used[0], used[1] = used[0]+share*useFuel, used[1]+share*useEnergy
			}
			c.total = float64(c.laps) + c.done
			if c.done < 1 {
				continue
			}
			c.done, c.justCrossed = c.done-1, true
			c.laps++
			cross := at + step - c.done*c.lapS
			c.last, c.crossed = cross-c.crossed, cross
			if c.best == 0 || c.last < c.best {
				c.best = c.last
			}
			pace := s.pace
			if i > 0 {
				r := s.rivals[i-1]
				pace = r.pace
				if r.every > 0 && c.laps%r.every == 0 || r.atTheEnd && at < limit && at+1.2*pace >= limit {
					c.stopped = 60
				}
				c.gone = r.retires > 0 && at > r.retires
				if c.gone {
					c.total = -1
				}
			}
			c.lapS = around(pace, .01)
		}
		if s.timed && at+step >= limit && !flagged && cars[leader].justCrossed {
			flagged = true
		} else if !s.timed && cars[leader].laps >= lapsTotal {
			flagged = true
		}
		neutralLap = neutralLap || yellow
		if me.justCrossed {
			meter.lap(used, neutralLap)
			neutralLap = yellow
			finished = flagged
			useFuel, useEnergy = around(fuelRate, .05), around(energyRate, .05)
			if pitLap == me.laps {
				me.stopped = 45
			}
		}
		if fuel <= 0 || energy <= 0 {
			score.dry++
			fuel, energy = capacity, 1 // sigue para poder medir el resto
		}
		// Parada: dentro en el último tramo y hasta salir de la calle.
		if !inPits && me.done > .93 && pitLap < me.laps+1 {
			var want bool
			target = [2]float64{capacity, 1}
			if s.obey && advice.Shown() != "" {
				if want = advice.Shown() == livestrategy.Stop && advice.LastStopLap > 0 && advice.LastStopLap <= uint64(me.laps+1); want {
					target, load = [2]float64{}, [2]float64{advice.Fuel.Add, advice.Energy.Add}
				}
			} else {
				left := min(fuel/fuelRate, energy/energyRate)
				want = left < 1.4 && !flagged
				if !s.calm && me.laps == 5 { // a medias
					want, target = true, [2]float64{fuel + 2*fuelRate, energy + 2*energyRate}
				}
			}
			if want {
				pitLap, inPits = me.laps+1, true
			}
		}
		if inPits && me.laps == pitLap && me.stopped <= 0 && me.done > .001 && target[0]+load[0]+load[1] > 0 {
			fuel, energy = min(capacity, max(fuel+load[0], target[0])), min(1, max(energy+load[1], target[1]))
			target, load = [2]float64{}, [2]float64{}
			stops++
		}
		if inPits && me.laps == pitLap && me.done > .05 {
			inPits = false
		}
		if inPits || yellow || wet != (noisy == 1) {
			eventEnds, eventKind = me.laps+2, "boxes"
			if yellow {
				eventKind = "neutral"
			} else if !inPits {
				eventKind, eventEnds = "lluvia", me.laps+5
			}
			noisy = 0
			if wet {
				noisy = 1
			}
		} else if me.laps >= eventEnds {
			eventKind = ""
		} else if eventKind == "neutral" {
			eventKind = "tras neutral"
		}
		if at < next || finished {
			continue
		}
		next += photos
		if s.late && at < limit/2 {
			continue
		}
		now := seconds(at + step)
		o.Origin.ReceivedAt = now
		session := &o.State.Session
		session.ElapsedS, session.RemainingS = domain.Reliable(at+step), domain.Quality[float64]{}
		if s.timed {
			session.RemainingS = domain.Reliable(max(0, limit-at-step))
		}
		session.GamePhase = domain.PhaseGreen
		if yellow {
			session.GamePhase = domain.PhaseFullCourseYellow
		}
		session.Weather.Rain = domain.Reliable(0.0)
		if wet {
			session.Weather.Rain.Value = strategyRain
		}
		slices.SortStableFunc(order, func(a, b int) int { return compara(cars[b].total, cars[a].total) })
		for p, i := range order {
			c := &cars[i]
			pits := c.stopped > 0
			if i == 0 {
				pits = inPits
			}
			o.State.Cars[i] = domain.Car{ID: domain.CarID(i + 1), Class: &domain.Class{Name: "Hyper"}, Position: domain.Reliable(uint32(p + 1)), Laps: domain.Reliable(uint32(c.laps)),
				InPits: domain.Reliable(pits), LapDistanceM: domain.Reliable(math.Mod(c.done, 1) * 5000), LapElapsedS: domain.Reliable(at + step - c.crossed),
				EstimatedLapS: domain.Reliable(c.lapS)}
			if c.best > 0 {
				o.State.Cars[i].BestLapS, o.State.Cars[i].LastLapS = domain.Reliable(c.best), domain.Reliable(c.last)
			}
			if ahead := cars[order[0]].total - c.total; ahead >= 1 {
				o.State.Cars[i].GapLeader = domain.Reliable(domain.GapLaps(uint32(ahead)))
			} else {
				o.State.Cars[i].GapLeader = domain.Reliable(domain.GapTime(ahead * c.lapS))
			}
		}
		o.State.Cars[0].PitStops = domain.Reliable(stops)
		player.Fuel = domain.Fuel{CapacityL: domain.Reliable(capacity), LevelL: domain.Reliable(fuel), Energy: domain.Reliable(energy)}
		if err = nucleus.Observe(&o); err != nil {
			return score, err
		}
		nucleus.Latest(&photo)
		advice = engine.Update(&photo.Snapshot, now)
		if err = write(now, advice); err != nil {
			return score, err
		}
		started := float64(0)
		if s.late {
			started = limit / 2
		}
		meter.seen = append(meter.seen, strategyMoment{at: at, laps: me.laps, used: used, level: [2]float64{fuel, energy}, event: eventKind, pits: inPits,
			warmup: at < started+5.2*s.pace, advice: advice})
	}
	dry := score.dry
	score = meter.score()
	score.dry = dry
	return score, write(seconds(me.crossed), livestrategy.Advice{Action: livestrategy.Waiting, Reason: "fin de la carrera simulada"})
}
