package livestrategy

import (
	"fmt"
	"io"
	"math"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/engineer"
)

func TestRadioEntradaBoxes(t *testing.T) {
	for _, sim := range []string{"lmu", "acc"} {
		for _, entry := range []float64{.85, .94, .98, .03} {
			t.Run(fmt.Sprintf("%s/%g", sim, entry), func(t *testing.T) {
				t.Parallel()
				var minLead = math.Inf(1)
				var sum float64
				var boxes, late int
				var dry, extra [2]int
				for _, timed := range []bool{false, true} {
					for _, seed := range []uint64{1, 2, 3} {
						race := orderRace(seed, 24, timed, 0, .03, 0)
						race.acc, race.pitAt, race.step, race.stint = sim == "acc", entry, .5, 11
						if race.acc {
							race.game = 1
						} else {
							race.ve = .85
						}
						for variant := range 2 {
							score, times, outdated := radioEntrada(t, race, sim, variant == 1)
							dry[variant] += score.dry + score.dryBlind
							extra[variant] += max(0, score.extra)
							if variant == 1 {
								late += outdated
								for _, seconds := range times {
									minLead, sum, boxes = min(minLead, seconds), sum+seconds, boxes+1
								}
							}
						}
					}
				}
				t.Logf("6 carreras por variante, box box %d, antelación mínima %.2f s y media %.2f s, tarde %d, secos base/C %d/%d, extra base/C %d/%d",
					boxes, minLead, sum/float64(boxes), late, dry[0], dry[1], extra[0], extra[1])
				if boxes == 0 || minLead < 15 || late != 0 || dry[1] > dry[0] || extra[1] > extra[0] {
					t.Fatal("regresión en antelación, vueltas sin combustible o paradas")
				}
			})
		}
	}
}

func radioEntrada(t *testing.T, race r13Race, sim string, learned bool) (r13Score, []float64, int) {
	t.Helper()
	radio, err := engineer.NewRadio(engineer.LocaleEs, "")
	if err != nil {
		t.Fatal(err)
	}
	settings := engineer.DefaultSettings()
	settings.Enabled = true
	settings.Families.Fuel, settings.Families.Pitstops, settings.Families.Flags = false, false, false
	settings.Spotter = false
	if _, err := radio.Configure(settings); err != nil {
		t.Fatal(err)
	}
	radio.Seed(race.seed)
	var photo *domain.Snapshot
	var elapsed time.Duration
	var start, heard order
	var leadTimes []float64
	var late int
	var now time.Duration
	var leadByLap = map[uint64]time.Duration{}
	radio.Simulate(&vozOrden{}, func(trace engineer.Trace) {
		switch trace.Intent {
		case engineer.BoxNowOrNext, engineer.BoxThisLap, engineer.BoxBox, engineer.NoStopNeeded:
		default:
			return
		}
		if trace.Kind == engineer.TraceStarted {
			car := photo.State.PlayerCar()
			a := photo.State.Player.Strategy.Value
			lap := uint64(car.Laps.Value) + 1
			target := lap
			if trace.Intent == engineer.BoxBox && uint64(a.LastStopLap) == lap+1 {
				target++
			}
			progress := car.LapDistanceM.Value / 5000
			if progress >= race.pitAt && target == lap && trace.Intent != engineer.NoStopNeeded {
				late++
			}
			start = order{}
			if trace.Intent == engineer.BoxThisLap || trace.Intent == engineer.BoxBox {
				start = order{stop: true, last: target, fuel: a.FuelAddL, energy: a.EnergyAdd, stops: int(a.Stops)}
				if a.LastStopLap == 0 {
					start.fuel = photo.State.Player.Fuel.CapacityL.Value
				}
			}
			if trace.Intent == engineer.BoxBox {
				leadByLap[target] = now
			}
		}
		if trace.Kind == engineer.TraceEnded && trace.Intent != engineer.BoxNowOrNext {
			heard = start
		}
	})
	if learned {
		elapsed = learnRadioEntry(t, radio, sim, race.pitAt)
	}
	race.radio = func(at time.Duration, s *domain.Snapshot, progress float64) {
		now = elapsed + at
		if s == nil {
			if err := radio.Tick(now, io.Discard); err != nil {
				t.Fatal(err)
			}
			return
		}
		photo = s
		s.Origin.Source.Simulator = sim
		s.State.Session.TrackName = domain.Reliable(radioPitTrack)
		s.State.Session.State = domain.Reliable(domain.SessionStateRunning)
		car := s.State.PlayerCar()
		// El sector final empieza al 82 % en este trazado simulado.
		car.CurrentSector.Value = 1
		if progress >= .82 {
			car.CurrentSector.Value = 2
		}
		pace := car.EstimatedLapS.Value
		car.LastSectorsS = []domain.Quality[float64]{domain.Reliable(.41 * pace), domain.Reliable(.41 * pace)}
		s.State.Player.Telemetry.SpeedMps = domain.Reliable(5000 / pace)
		lap := uint64(car.Laps.Value) + 1
		if heard.last < lap || car.InPits.Value {
			heard = order{}
		}
		if start, ok := leadByLap[lap]; ok && progress >= race.pitAt {
			leadTimes = append(leadTimes, (now - start).Seconds())
			delete(leadByLap, lap)
		}
		if err := radio.Ingest(s, &engineer.Applied{}, now, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	race.order = func(Advice) order { return heard }
	score := r13Run(race)
	return score, leadTimes, late
}

const radioPitTrack = "Circuito de prueba"

func learnRadioEntry(t *testing.T, radio *engineer.Radio, sim string, entry float64) (elapsed time.Duration) {
	t.Helper()
	const length = 5000.0
	const speed = 50.0
	practice := domain.Snapshot{Epoch: 5, Origin: domain.Origin{Source: domain.Source{Simulator: sim}}}
	practice.State = domain.State{SourceState: domain.SourceStateLive, Session: domain.Session{
		ID: 1, TrackName: domain.Reliable(radioPitTrack), TrackLengthM: domain.Reliable(length),
		Kind:  domain.Reliable(domain.SessionKind{Tag: domain.SessionKindPractice}),
		State: domain.Reliable(domain.SessionStateRunning),
	}, Cars: []domain.Car{{ID: 2, VelocityMps: domain.Reliable([2]float64{speed, 0})}}}
	if sim == "lmu" {
		// LMU real no publica Session.State, sino GamePhase.
		practice.State.Session.State = domain.Quality[domain.SessionState]{}
		practice.State.Session.GamePhase = domain.PhaseGreen
	}
	dt := 100 * time.Millisecond
	if sim == "lmu" {
		dt = 200 * time.Millisecond
	}
	stepM := speed * dt.Seconds()
	send := func(distance float64, pits bool) {
		elapsed += dt
		practice.Sequence++
		car := &practice.State.Cars[0]
		car.LapDistanceM = domain.Estimated(distance)
		car.InPits = domain.Reliable(pits)
		if err := radio.Ingest(&practice, &engineer.Applied{}, elapsed, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	for pass := range 2 {
		before := length*entry + dt.Seconds()*speed*(-.75+.25*float64(pass))
		after := length*entry + dt.Seconds()*speed*(.25+.25*float64(pass))
		run := .5 * length
		start := math.Mod(before-run+length, length)
		for driven := 0.0; driven < run; driven += stepM {
			send(math.Mod(start+driven, length), false)
		}
		send(before, false)
		send(after, true)
	}
	return elapsed
}
