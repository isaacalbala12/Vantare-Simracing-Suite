package livestrategy

import (
	"math"

	"vantare/core/internal/domain"
)

type lapMeter struct {
	lap            uint32
	haveLap, clean bool
	start, last    float64
	history        [10]float64
	count, next    int
}

func (m *lapMeter) interrupt() { m.haveLap, m.clean = false, false }

func (m *lapMeter) observe(lap uint32, level float64, ok, pits bool, epsilon float64) {
	if !ok {
		m.interrupt()
		return
	}
	if !m.haveLap || lap < m.lap || lap-m.lap > 1 {
		m.lap, m.haveLap, m.clean, m.last = lap, true, false, level
		return
	}
	m.clean = m.clean && !pits && level <= m.last+epsilon
	if lap != m.lap {
		if used := m.start - level; m.clean && used > 0 {
			m.history[m.next] = used
			m.next = (m.next + 1) % len(m.history)
			m.count = min(m.count+1, len(m.history))
		}
		m.lap, m.start, m.clean = lap, level, !pits && level <= m.last+epsilon
	}
	m.last = level
}

func (m *lapMeter) used() float64 {
	if !m.clean {
		return 0
	}
	return max(0, m.start-m.last)
}

type samples struct {
	count     int
	low, high float64
}

func (s *samples) add(v float64) {
	if !finite(v) || v <= 0 {
		return
	}
	if s.count == 0 {
		s.low = v
	}
	s.count++
	s.low, s.high = min(s.low, v), max(s.high, v)
}

type tank struct {
	level, capacity, used, rate, spread float64
	reserve                             Reserve
}

func makeTank(level, capacity, used float64, s samples, estimate domain.Quality[float64], reserve Reserve) tank {
	rate, _ := estimate.Current()
	if !finite(rate) || rate < 0 {
		rate = 0
	}
	// Con variación de ±5 %, incluso la menor muestra puede ser un −5 %.
	upper := max(rate*1.05, s.high, s.low*(1.05/0.95))
	return tank{level, capacity, used, upper, s.high - s.low, reserve}
}

func (t tank) valid() bool {
	return finite(t.rate) && finite(t.reserve.Amount) && finite(t.reserve.Laps) &&
		t.reserve.Amount >= 0 && t.reserve.Laps >= 0 && t.reserve.Amount+t.reserve.Laps*t.rate <= t.capacity
}

func (t tank) needed(laps int, factor float64) float64 {
	rate := t.rate * factor
	return max(0, rate-t.used) + float64(laps-1)*rate
}

func (t tank) left() float64 {
	first := max(0, t.rate-t.used)
	if t.level < first {
		return t.level / first
	}
	return 1 + (t.level-first)/t.rate
}

type reach struct{ current, full, final int }

func (t tank) reach(race int, factor float64) reach {
	if t.rate == 0 {
		return reach{race, race, race}
	}
	rate := t.rate * factor
	reserve := t.reserve.Amount + t.reserve.Laps*rate
	if rate == 0 {
		if reserve > t.capacity {
			return reach{}
		}
		return reach{race, race, race}
	}
	current := 0
	if first := t.needed(1, factor); t.level >= first {
		current = 1 + whole((t.level-first)/rate, race)
	}
	return reach{current, whole(t.capacity/rate, race), whole((t.capacity-reserve)/rate, race)}
}

func whole(v float64, limit int) int { return int(math.Floor(min(max(0, v), float64(limit)))) }

func plan(race int, completed uint32, fuel, energy tank) Advice {
	a := Advice{RaceLaps: race, HasEnergy: energy.rate > 0, Action: Finish, Reason: "recursos suficientes", Alert: "ya llegas sin parar"}
	tanks := [2]tank{fuel, energy}
	gauges := [2]*Resource{&a.Fuel, &a.Energy}
	reachAt := func(factor float64) reach {
		r := fuel.reach(race, factor)
		v := energy.reach(race, factor)
		return reach{min(r.current, v.current), min(r.full, v.full), min(r.final, v.final)}
	}
	finishes := func(factor float64) bool {
		for _, t := range tanks {
			if t.rate > 0 && t.level < t.needed(race, factor)+t.reserve.Amount+t.reserve.Laps*t.rate*factor {
				return false
			}
		}
		return true
	}
	a.MarginLaps = math.Inf(1)
	for i, t := range tanks {
		if t.rate == 0 {
			continue
		}
		*gauges[i] = Resource{LapsLeft: t.left(), PerLap: t.rate, Dispersion: t.spread}
		margin := (t.level-t.needed(race, 1)-t.reserve.Amount)/t.rate - t.reserve.Laps
		if margin < a.MarginLaps {
			a.MarginLaps = margin
			if i == 0 {
				a.Reason = "limita el combustible"
			} else {
				a.Reason = "limita la energía virtual"
			}
		}
	}
	if finishes(1) {
		return a
	}
	a.Action, a.Alert = Stop, "vas corto"
	r := reachAt(1)
	last := min(r.current, race-1)
	if last < 1 || r.full < 1 || r.final < 1 {
		a.MinimumStops = -1
		a.Reason = "sin ventana de parada alcanzable con el consumo previsto"
		return a
	}
	a.MinimumStops = 1 + (max(0, race-last-r.final)+r.full-1)/r.full
	first := max(1, race-r.final-(a.MinimumStops-1)*r.full)
	a.FirstStopLap, a.LastStopLap = uint64(completed)+uint64(first), uint64(completed)+uint64(last)
	if last <= 2 {
		a.Alert = "boxes en dos vueltas o antes"
	}
	for i, t := range tanks {
		if t.rate == 0 {
			continue
		}
		target := t.capacity
		if a.MinimumStops == 1 {
			target = float64(race-last)*t.rate + t.reserve.Amount + t.reserve.Laps*t.rate
		}
		gauges[i].Target = target
		gauges[i].Add = max(0, target-max(0, t.level-t.needed(last, 1)))
	}
	canSave := func(factor float64) bool {
		if a.MinimumStops == 1 {
			return finishes(factor)
		}
		r := reachAt(factor)
		return r.current >= 1 && r.final >= 1 && r.current+r.final+(a.MinimumStops-2)*r.full >= race
	}
	if canSave(0) {
		low, high := 0.0, 1.0
		for range 14 {
			mid := (low + high) * 0.5
			if canSave(mid) {
				low = mid
			} else {
				high = mid
			}
		}
		a.SavingPerLap = 1 - low
	}
	return a
}
