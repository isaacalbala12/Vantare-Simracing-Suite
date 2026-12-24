package main

import (
	"math"
	"math/rand/v2"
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
}

type strategyTruth struct {
	fuel, energy, seconds float64
	wet, neutral          bool
}

type strategyScore struct {
	limitError, loadError                          float64
	falseFinish, changes, windows, loads, finishes int
	neutral, rain, pit                             int
}

// Escenario acelerado con un solo coche. El oráculo usa las cantidades de
// cada vuelta futura; el motor solo recibe las fotos publicadas hasta ahora.
func simulateStrategy(s strategyScenario, write func(time.Duration, livestrategy.Advice) error) (score strategyScore, err error) {
	const pace, capacity, fuelRate, energyRate = 100.0, 25.0, 3.2, 0.12
	rng := rand.New(rand.NewPCG(s.seed, 3049))
	var truth []strategyTruth
	elapsed := 0.0
	for lap := 0; ; lap++ {
		v := strategyTruth{fuel: fuelRate * (.95 + .10*rng.Float64()), energy: energyRate * (.95 + .10*rng.Float64()), seconds: pace}
		v.neutral = lap == 2 || lap == 3 || (s.duration.Seconds()-elapsed > 1200 && (lap%103 == 30 || lap%103 == 31))
		v.wet = lap >= 7 && (lap-7)%93 < 35
		if v.neutral {
			v.seconds, v.fuel, v.energy = 135, v.fuel*.62, v.energy*.55
		}
		truth = append(truth, v)
		elapsed += v.seconds
		if (s.timed && elapsed > s.duration.Seconds()) || (!s.timed && lap+1 >= int(s.duration.Seconds()/pace)) {
			break
		}
	}
	nucleus := core.New(1)
	defer nucleus.Close()
	engine := livestrategy.New(s.config)
	var photo domain.Photo
	fuel, energy, last, elapsed := capacity, 1.0, 0.0, 0.0
	var stops uint32
	car := domain.Car{ID: 1, Position: domain.Reliable(uint32(1)), BestLapS: domain.Reliable(pace)}
	player := domain.Player{Car: 1, Fuel: domain.Fuel{CapacityL: domain.Reliable(capacity)}}
	o := domain.Observation{State: domain.State{
		SourceState: domain.SourceStateLive, Player: &player, Cars: []domain.Car{car},
		Session: domain.Session{ID: 1, Kind: domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace}),
			State: domain.Reliable(domain.SessionStateRunning), TrackLengthM: domain.Reliable(5000.0)},
	}}
	if !s.timed {
		o.State.Session.LapsTotal = domain.Reliable(uint32(len(truth)))
	}
	var old livestrategy.Advice
	for lap, v := range truth {
		shortFill := s.duration > 20*time.Minute && len(truth)-lap == 8
		pit := lap == 5 || shortFill || ((fuel < 2*fuelRate || energy < 2*energyRate) && lap+1 < len(truth))
		addFuel, addEnergy := 19.0, .84
		if shortFill {
			addFuel, addEnergy = max(0, 4*fuelRate-fuel), max(0, 4*energyRate-energy)
		}
		addFuel, addEnergy = min(addFuel, capacity-fuel), min(addEnergy, 1-energy)
		for step := range 5 {
			progress := float64(step) / 5
			at := elapsed + progress*v.seconds
			now := time.Duration(at * float64(time.Second))
			inPits := pit && step >= 3
			currentFuel, currentEnergy := fuel-progress*v.fuel, energy-progress*v.energy
			if pit && step == 4 {
				currentFuel += addFuel
				currentEnergy += addEnergy
			}
			if s.late && at < s.duration.Seconds()/2 {
				continue
			}
			o.Origin.ReceivedAt = now
			car := &o.State.Cars[0]
			car.Laps, car.InPits, car.PitStops = domain.Reliable(uint32(lap)), domain.Reliable(inPits), domain.Reliable(stops)
			car.LapElapsedS, car.LapDistanceM = domain.Reliable(progress*v.seconds), domain.Reliable(progress*5000)
			if last > 0 {
				car.LastLapS = domain.Reliable(last)
			}
			player.Fuel.LevelL, player.Fuel.Energy = domain.Reliable(currentFuel), domain.Reliable(currentEnergy)
			session := &o.State.Session
			session.ElapsedS = domain.Reliable(at)
			session.RemainingS = domain.Reliable(max(0, s.duration.Seconds()-at))
			session.GamePhase = domain.PhaseGreen
			if v.neutral {
				session.GamePhase = domain.PhaseFullCourseYellow
			}
			session.Weather.Rain = domain.Reliable(0.0)
			if v.wet {
				session.Weather.Rain.Value = .25
			}
			if err = nucleus.Observe(&o); err != nil {
				return score, err
			}
			nucleus.Latest(&photo)
			a := engine.Update(&photo.Snapshot, now)
			if err = write(now, a); err != nil {
				return score, err
			}
			if a.Action != old.Action || a.Alert != old.Alert || a.Reason != old.Reason {
				score.changes++
			}
			old = a
			if a.Action == livestrategy.Waiting {
				switch {
				case v.neutral:
					score.neutral++
				case inPits:
					score.pit++
				case a.Reason == "cambio de lluvia: esperando una vuelta limpia":
					score.rain++
				}
				continue
			}
			remainingFuel, remainingEnergy := -progress*v.fuel, -progress*v.energy
			lastReachable := lap
			for i := lap; i < len(truth); i++ {
				remainingFuel += truth[i].fuel
				remainingEnergy += truth[i].energy
				if i+1 < len(truth) && remainingFuel <= currentFuel && (s.config.FuelOnly || remainingEnergy <= currentEnergy) {
					lastReachable = i + 1
				}
			}
			reserveFuel := s.config.Fuel.Amount + s.config.Fuel.Laps*truth[len(truth)-1].fuel
			reserveEnergy := s.config.Energy.Amount + s.config.Energy.Laps*truth[len(truth)-1].energy
			if a.Action == livestrategy.Finish {
				score.finishes++
				if remainingFuel+reserveFuel > currentFuel || (!s.config.FuelOnly && remainingEnergy+reserveEnergy > currentEnergy) {
					score.falseFinish++
				}
			}
			// Una neutralización futura es todavía desconocida. Su ahorro no
			// forma parte de la verdad contra la que se mide la ventana en verde.
			if step != 0 || a.LastStopLap == 0 || hasNeutral(truth[lap:min(len(truth), lap+9)]) {
				continue
			}
			score.windows++
			score.limitError = max(score.limitError, math.Abs(float64(a.LastStopLap)-float64(lastReachable)))
			if a.MinimumStops != 1 || a.LastStopLap >= uint64(len(truth)) || hasNeutral(truth[a.LastStopLap:]) {
				continue
			}
			score.loads++
			f, e := reserveFuel, reserveEnergy
			for _, next := range truth[a.LastStopLap:] {
				f += next.fuel
				e += next.energy
			}
			score.loadError = max(score.loadError, math.Abs(a.Fuel.Target-f)/fuelRate)
			if !s.config.FuelOnly {
				score.loadError = max(score.loadError, math.Abs(a.Energy.Target-e)/energyRate)
			}
		}
		fuel, energy = fuel-v.fuel, energy-v.energy
		if pit {
			fuel, energy = fuel+addFuel, energy+addEnergy
			stops++
		}
		elapsed, last = elapsed+v.seconds, v.seconds
	}
	return score, write(time.Duration(elapsed*float64(time.Second)), livestrategy.Advice{Action: livestrategy.Waiting, Reason: "fin de la carrera simulada"})
}

func hasNeutral(laps []strategyTruth) bool {
	for _, v := range laps {
		if v.neutral {
			return true
		}
	}
	return false
}
