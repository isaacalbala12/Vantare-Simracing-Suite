package main

import (
	"fmt"
	"math"
	"slices"
	"time"

	"vantare/core/internal/livestrategy"
)

// strategyMeter compara cada consejo con lo que pasó después en la carrera.
type strategyMeter struct {
	reserveLaps float64
	fuelOnly    bool
	seen        []strategyMoment
	lapUsed     [][2]float64 // gasto acumulado al completar cada vuelta
	lapNeutral  []bool
}

type strategyMoment struct {
	at           float64
	laps         int
	used, level  [2]float64 // combustible y energía
	event        string     // boxes, neutralización, lluvia o corte; vacío fuera de ellos
	pits, warmup bool
	advice       livestrategy.Advice
}

type strategyScore struct {
	falseFinish, falseHeld, finishes                     int
	worst                                                float64 // vueltas que faltaron en el peor «llegas» falso
	limit, limitNear, load, loadNear, raceLaps, raceNear []float64
	changes                                              map[livestrategy.Change]int
	events                                               map[livestrategy.Change]int // dentro de eventos
	roundTrips                                           int
	hours                                                float64 // fuera de eventos
	raceHours                                            float64
	photos, silent, held, neutral                        int
	neutralSilent, surelyStop                            int
	dry                                                  int // se quedó tirado haciendo caso
}

func (s *strategyScore) add(o strategyScore) {
	s.falseFinish += o.falseFinish
	s.falseHeld += o.falseHeld
	s.finishes += o.finishes
	s.worst = max(s.worst, o.worst)
	s.limit, s.limitNear = append(s.limit, o.limit...), append(s.limitNear, o.limitNear...)
	s.load, s.loadNear = append(s.load, o.load...), append(s.loadNear, o.loadNear...)
	s.raceLaps, s.raceNear = append(s.raceLaps, o.raceLaps...), append(s.raceNear, o.raceNear...)
	if s.changes == nil {
		s.changes, s.events = map[livestrategy.Change]int{}, map[livestrategy.Change]int{}
	}
	for k, v := range o.changes {
		s.changes[k] += v
	}
	for k, v := range o.events {
		s.events[k] += v
	}
	s.roundTrips += o.roundTrips
	s.hours += o.hours
	s.raceHours += o.raceHours
	s.photos += o.photos
	s.silent += o.silent
	s.held += o.held
	s.neutral += o.neutral
	s.neutralSilent += o.neutralSilent
	s.surelyStop += o.surelyStop
	s.dry += o.dry
}

// perHour son los cambios fuera de eventos que percibe el piloto, por hora sin
// eventos y por hora de carrera.
func (s *strategyScore) perHour() (clean, race float64) {
	total := 0
	for _, n := range s.changes {
		total += n
	}
	return float64(total) / max(s.hours, 1e-9), float64(total) / max(s.raceHours, 1e-9)
}

func (s *strategyScore) String() string {
	c := func(m map[livestrategy.Change]int) string {
		return fmt.Sprintf("acción %d, esta vuelta %d, ventana %d, aviso %d, aparece %d", m[livestrategy.ChangeAction], m[livestrategy.ChangeNow],
			m[livestrategy.ChangeWindow], m[livestrategy.ChangeAlert], m[livestrategy.ChangeVisible])
	}
	share := func(n, of int) float64 { return 100 * float64(n) / float64(max(1, of)) }
	clean, race := s.perHour()
	return fmt.Sprintf(`llegas %d, falsos %d (en espera %d), peor %.2f v; tirados %d
  cambios por hora sin eventos %.2f, de carrera %.2f, en %.1f h (%s), ida y vuelta %d; en eventos: %s
  límite %s | a ≤10 v %s
  carga %s | a ≤3 v de parar %s
  vueltas de carrera %s | a ≤30 v del final %s
  sin consejo %.2f %%, en espera %.2f %%; en neutral sin consejo %.1f %%, «no llegas» seguro %.1f %%`,
		s.finishes, s.falseFinish, s.falseHeld, s.worst, s.dry, clean, race, s.hours, c(s.changes), s.roundTrips, c(s.events),
		spread(s.limit), spread(s.limitNear), spread(s.load), spread(s.loadNear), spread(s.raceLaps), spread(s.raceNear),
		share(s.silent, s.photos), share(s.held, s.photos), share(s.neutralSilent, s.neutral), share(s.surelyStop, s.neutral))
}

// spread resume errores con signo: positivo es por el lado prudente.
func spread(v []float64) string {
	if len(v) == 0 {
		return "sin medidas"
	}
	size := make([]float64, len(v))
	for i, x := range v {
		size[i] = math.Abs(x)
	}
	slices.Sort(size)
	return fmt.Sprintf("p50 %.2f p95 %.2f máx %.2f, optimista %.2f (%d)", size[len(size)/2], size[len(size)*95/100], size[len(size)-1], max(0, -slices.Min(v)), len(v))
}

func (m *strategyMeter) lap(used [2]float64, neutral bool) {
	m.lapUsed, m.lapNeutral = append(m.lapUsed, used), append(m.lapNeutral, neutral)
}

// score se llama al acabar: len(lapUsed) son las vueltas de la carrera.
func (m *strategyMeter) score() (s strategyScore) {
	s.changes, s.events = map[livestrategy.Change]int{}, map[livestrategy.Change]int{}
	total := len(m.lapUsed)
	kinds := 2
	if m.fuelOnly {
		kinds = 1
	}
	rate := [2]float64{}
	for k := range kinds {
		rate[k] = m.lapUsed[total-1][k] / float64(total)
		for i := 1; i < total; i++ { // la vuelta en verde, no la media
			rate[k] = max(rate[k], m.lapUsed[i][k]-m.lapUsed[i-1][k])
		}
	}
	if n := len(m.seen); n > 0 {
		s.raceHours = (m.seen[n-1].at - m.seen[0].at) / 3600
	}
	var watch livestrategy.Watcher
	type flip struct {
		lap          int
		action       livestrategy.Action
		window, when uint64
	}
	var flips []flip
	lastLap := -1
	for i := range m.seen {
		x := &m.seen[i]
		a := &x.advice
		if x.laps >= total {
			break
		}
		shown := a.Shown()
		change := watch.See(*a)
		if change&livestrategy.ChangeAction != 0 {
			if n := len(flips); n > 0 && x.laps-flips[n-1].lap < 3 {
				s.roundTrips++
			}
			flips = append(flips, flip{lap: x.laps, action: shown})
		}
		if x.pits {
			flips = flips[:0]
		}
		where := s.changes
		if x.event != "" || x.warmup {
			where = s.events
		} else if i > 0 {
			s.hours += min(60, x.at-m.seen[i-1].at) / 3600
		}
		for bit := livestrategy.ChangeVisible; bit <= livestrategy.ChangeAlert; bit <<= 1 {
			if change&bit != 0 {
				where[bit]++
			}
		}
		if !x.pits && !x.warmup {
			s.photos++
			if shown == "" {
				s.silent++
			} else if a.Action == livestrategy.Waiting {
				s.held++
			}
			if x.event == "neutral" {
				s.neutral++
				if shown == "" {
					s.neutralSilent++
				} else if a.Action == livestrategy.Stop {
					s.surelyStop++
				}
			}
		}
		if shown == livestrategy.Finish {
			s.finishes++
			lacking := 0.0
			for k := range kinds {
				need := m.lapUsed[total-1][k] - x.used[k] + m.reserveLaps*(m.lapUsed[total-1][k]-m.lapUsed[total-2][k])
				lacking = max(lacking, (need-x.level[k])/rate[k])
			}
			if lacking > 1e-6 {
				s.worst = max(s.worst, lacking)
				if a.Action == livestrategy.Finish {
					s.falseFinish++
				} else {
					s.falseHeld++
				}
			}
		}
		if a.Action == livestrategy.Waiting || x.laps == lastLap {
			continue
		}
		lastLap = x.laps
		s.raceLaps = append(s.raceLaps, float64(a.RaceLaps-(total-x.laps)))
		if total-x.laps <= 30 {
			s.raceNear = append(s.raceNear, float64(a.RaceLaps-(total-x.laps)))
		}
		if a.LastStopLap == 0 {
			continue
		}
		reachable, clean := x.laps, true
		for reachable+1 < total {
			next := m.lapUsed[reachable]
			if next[0]-x.used[0] > x.level[0] || (kinds == 2 && next[1]-x.used[1] > x.level[1]) {
				break
			}
			clean = clean && !m.lapNeutral[reachable]
			reachable++
		}
		if !clean || reachable+1 == total {
			// Le alcanza hasta el final, o el ahorro de una neutralización
			// futura no se podía saber.
			continue
		}
		// Quedarse a 0 vueltas no es alcanzable: la ventana avisa con una.
		e := float64(max(reachable, x.laps+1)) - float64(a.LastStopLap)
		s.limit = append(s.limit, e)
		if reachable-x.laps <= 10 {
			s.limitNear = append(s.limitNear, e)
		}
		stop := int(a.LastStopLap)
		if a.MinimumStops != 1 || stop >= total || slices.Contains(m.lapNeutral[stop:], true) {
			continue
		}
		worst := math.Inf(-1)
		for k := range kinds {
			need := m.lapUsed[total-1][k] - m.lapUsed[stop-1][k] + m.reserveLaps*(m.lapUsed[total-1][k]-m.lapUsed[total-2][k])
			add := a.Fuel.Add
			if k == 1 {
				add = a.Energy.Add
			}
			left := x.level[k] - (m.lapUsed[stop-1][k] - x.used[k])
			if over := (left + add - need) / rate[k]; math.Abs(over) > math.Abs(worst) || math.IsInf(worst, 0) {
				worst = over
			}
		}
		s.load = append(s.load, worst)
		if stop-x.laps <= 3 {
			s.loadNear = append(s.loadNear, worst)
		}
	}
	return s
}

func seconds(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }
