package livestrategy

import (
	"math"

	"vantare/core/internal/domain"
)

// spent es el gasto real desde que se abre, sin esperar a meta.
type spent struct {
	on                bool // hay un tramo en marcha
	from, start, last float64
	per               float64 // el último medido; 0, aún ninguno
}

// measure sigue el tramo y da el último gasto medido, con media vuelta como
// poco. Un repostaje o un hueco empiezan otro tramo sin olvidar el anterior.
func (s *spent) measure(at position, level float64, ok bool, epsilon float64) float64 {
	pos := float64(at.laps) + at.done
	if !ok || !at.measured || !s.on || level > s.last+epsilon || pos < s.from {
		*s = spent{ok && at.measured, pos, level, level, s.per}
		return s.per
	}
	s.last = level
	if n := pos - s.from; n >= spentLaps && s.start > level {
		s.per = (s.start - level) / n
	}
	return s.per
}

// limit no deja que lo guardado pase de lo que el coche está gastando: el alto,
// con holgura; el típico, que decide si se dice algo, sin ella. Sin gasto
// medido no se usa.
func limit(high, typical *float64, per float64) {
	if per <= 0 {
		*high, *typical = 0, 0
	} else {
		*high, *typical = min(*high, per*spentSlack*storedMargin), min(*typical, per)
	}
}

// lapMeter mide el gasto de cada vuelta entre dos pasos por meta.
type lapMeter struct {
	at           position
	known, clean bool
	start, last  float64
	history      [20]float64
	laps         [20]uint32
	count, next  int
}

func (m *lapMeter) interrupt() { m.known, m.clean = false, false }

// plunges dice si el nivel cae a cero cuando quedaba más de media vuelta.
func (m *lapMeter) plunges(level, perLap float64) bool {
	return level == 0 && m.known && perLap > 0 && m.last > perLap/2
}

func (m *lapMeter) observe(at position, level float64, ok, pits bool, epsilon float64) {
	if !ok {
		m.interrupt()
		return
	}
	previous := m.at
	m.at = at
	if !m.known || at.laps < previous.laps || at.laps-previous.laps > 1 {
		m.known, m.clean, m.last = true, false, level
		return
	}
	fits := !pits && level <= m.last+epsilon
	m.clean = m.clean && fits
	if at.laps != previous.laps {
		// El nivel al cruzar se reparte entre las dos fotos que lo rodean.
		line := level
		if gap := 1 - previous.done + at.done; at.measured && previous.measured && gap > 0 {
			line = m.last + (level-m.last)*(1-previous.done)/gap
			fits = fits && gap < 0.3
		}
		if used := m.start - line; m.clean && fits && used > 0 {
			m.history[m.next], m.laps[m.next] = used, previous.laps
			m.next = (m.next + 1) % len(m.history)
			m.count = min(m.count+1, len(m.history))
		}
		m.start, m.clean = line, fits
	}
	m.last = level
}

// used es lo gastado en la vuelta en curso; negativo si no se ha visto entera.
func (m *lapMeter) used() float64 {
	if !m.clean {
		return -1
	}
	return max(0, m.start-m.last)
}

// samples son las vueltas de from a until, sin incluir until.
func (m *lapMeter) samples(from, until uint32) (s samples) {
	for i := range m.count { // de antigua a reciente
		if i = (m.next - m.count + i + len(m.history)) % len(m.history); m.laps[i] >= from && m.laps[i] < until {
			s.add(m.history[i])
		}
	}
	return s
}

// keep olvida las vueltas anteriores a una dada.
func (m *lapMeter) keep(from uint32) {
	old := *m
	m.count, m.next = 0, 0
	for i := range old.count {
		if old.laps[i] >= from {
			m.history[m.next], m.laps[m.next] = old.history[i], old.laps[i]
			m.next++
			m.count++
		}
	}
	m.next %= len(m.history)
}

// samples resume medidas en el orden en que se hicieron.
type samples struct {
	count     int
	sum, sq   float64
	low, high float64
	recent    [5]float64
}

func (s *samples) add(v float64) {
	if !finite(v) || v <= 0 {
		return
	}
	if s.count == 0 {
		s.low = v
	}
	s.recent[s.count%len(s.recent)] = v
	s.count++
	s.sum, s.sq = s.sum+v, s.sq+v*v
	s.low, s.high = min(s.low, v), max(s.high, v)
}

// typical da la media y cuánto se separa de ella una vuelta cualquiera. Si
// lo último es claramente más alto, manda lo último.
func (s *samples) typical() (mean, sigma float64) {
	if s.count == 0 {
		return 0, 0
	}
	share := lapSpread
	if s.count >= spreadLaps {
		share = leastSpread
	}
	mean = s.sum / float64(s.count)
	sigma = max(share*mean, math.Sqrt(max(0, s.sq/float64(s.count)-mean*mean)))
	if n := min(s.count, len(s.recent)); n >= minSamples {
		last := 0.0
		for _, v := range s.recent[:n] {
			last += v
		}
		mean = max(mean, last/float64(n)-0.9*sigma)
	}
	return mean, sigma
}

// doubt es lo que la suma de n vueltas puede apartarse de n medias: el azar de
// esas vueltas y el error de la media, con tres desviaciones.
func doubt(sigma float64, n, count float64) float64 {
	return 3 * sigma * math.Sqrt(n+n*n/max(1, count))
}

const (
	// cushionLaps cubre lo que se mueve el cálculo entre dos fotos.
	cushionLaps = 0.15
	// Desviación supuesta: la de un consumo que varía ±5 % y, con bastantes
	// vueltas para medirla, un mínimo.
	lapSpread, leastSpread, spreadLaps = 0.029, 0.015, 8
	// fillLaps se añade a la carga: tras parar, el consejo no debe ser volver.
	fillLaps = 0.1
	// leaveLaps es lo que un depósito lleno no da: la salida de boxes y lo que
	// se mueve el cálculo. Sin él, tras llenar aún faltaría la misma parada.
	leaveLaps = 0.3
	// storedMargin es lo que se añade al consumo guardado, que ya es el alto.
	storedMargin = 1.05
	// Con spentLaps vueltas medidas desde que se abrió, el típico guardado no
	// pasa de lo gastado por spentSlack.
	spentLaps, spentSlack = 0.5, 1.10
	// maxSaving es lo más que alguien ahorra de verdad por vuelta.
	maxSaving = 0.12
)

type tank struct {
	level, capacity, rate, spread float64
	sigma, count                  float64 // de las vueltas medidas
	used                          float64 // en esta vuelta; negativo, sin medir
	at                            position
	reserve                       Reserve
	cut                           bool    // la reserva no cabía
	stored                        bool    // el consumo es el guardado
	typical                       float64 // entonces, el consumo sin márgenes
}

func makeTank(level, capacity, used float64, at position, s samples, estimate domain.Quality[float64], stored, typical float64, reserve Reserve) tank {
	rate, sigma := s.typical()
	if v, ok := estimate.Current(); ok && finite(v) && s.count < minSamples && v > rate {
		rate, sigma = v, max(sigma, lapSpread*v)
	}
	// Lo guardado solo entra sin ninguna vuelta propia.
	own, fromStored := rate, false
	if v := stored * storedMargin; s.count == 0 && finite(v) && v > rate {
		rate, sigma, fromStored = v, max(sigma, lapSpread*v), true
	}
	// Una reserva que apenas deja tanda pediría parar sin fin: medio depósito
	// como mucho.
	cut := reserve.Amount+reserve.Laps*rate > capacity/2
	if cut {
		reserve = Reserve{Amount: capacity / 2}
	}
	return tank{level: level, capacity: capacity, rate: rate, spread: s.high - s.low, sigma: sigma, count: float64(s.count), used: used, at: at, reserve: reserve, cut: cut, stored: fromStored, typical: max(own, typical)}
}

// short dice si no se llega ni con el consumo sin márgenes: el típico de lo
// guardado, o el propio de la carrera si es mayor.
func (t tank) short(laps int) bool {
	rate, left := t.rate, 1.0
	if t.stored {
		rate = t.typical
	}
	if rate <= 0 {
		return false
	}
	if t.at.measured {
		left = 1 - t.at.done
	}
	return t.level < rate*(float64(laps-1)+left+t.reserve.Laps)+t.reserve.Amount
}

// atLeast sube el consumo si unas vueltas aparte dan claramente más.
func (t *tank) atLeast(measured samples) {
	if rate, sigma := measured.typical(); rate > 0 {
		t.rate = max(t.rate, rate-1.5*sigma/math.Sqrt(float64(measured.count)))
	}
}

func (t tank) valid() bool {
	return finite(t.rate) && finite(t.reserve.Amount) && finite(t.reserve.Laps) &&
		t.reserve.Amount >= 0 && t.reserve.Laps >= 0 && t.spare(1) <= t.capacity
}

// first es lo que queda por gastar en la vuelta en curso.
func (t tank) first(factor float64) float64 {
	rate := t.rate * factor
	if t.used < 0 {
		if !t.at.measured {
			return rate
		}
		return min(rate, rate*(1.05-t.at.done))
	}
	left := max(0, rate-t.used)
	if t.at.measured { // si va gastando de más, manda lo que falta de vuelta
		left = max(left, rate*(0.9-t.at.done))
	}
	return left
}

func (t tank) needed(laps int, factor float64) float64 {
	return t.first(factor) + t.over(float64(laps-1), factor)
}

// over es el gasto de n vueltas enteras, por exceso.
func (t tank) over(n, factor float64) float64 {
	return (n*t.rate + doubt(t.sigma, n, t.count)) * factor
}

// within son las vueltas enteras que caben seguro en una cantidad.
func (t tank) within(amount, factor float64, limit int) int {
	low, high := 0, max(0, limit)
	if rate := t.rate * factor; rate > 0 {
		high = int(min(float64(high), max(0, amount/rate)))
	}
	for low < high {
		mid := (low + high + 1) / 2
		if t.over(float64(mid), factor) <= amount {
			low = mid
		} else {
			high = mid - 1
		}
	}
	return low
}

// spare es lo que tiene que sobrar al acabar.
func (t tank) spare(factor float64) float64 {
	return t.reserve.Amount + (t.reserve.Laps+cushionLaps)*t.rate*factor
}

// surelyShort dice que ni gastando siempre tan poco alcanza el nivel.
func (t tank) surelyShort(laps int, factor float64) bool {
	return t.level < t.rate*factor*(float64(laps-1)+1-t.at.done)
}

func (t tank) left() float64 {
	first := t.first(1)
	if t.level < first {
		return t.level / first
	}
	return 1 + (t.level-first)/t.rate
}

type reach struct{ current, full, final int }

func (t tank) reach(race int, factor float64) reach {
	if t.rate == 0 {
		return reach{race, maxRaceLaps, maxRaceLaps}
	}
	current := 0
	if first := t.first(factor) + cushionLaps*t.rate*factor; t.level >= first {
		current = 1 + t.within(t.level-first, factor, race)
	}
	full := t.capacity - leaveLaps*t.rate
	return reach{current, t.within(full, factor, maxRaceLaps), t.within(full-t.spare(factor), factor, maxRaceLaps)}
}

// window frena los vaivenes de la ventana: la última vuelta alcanzable y las
// paradas empeoran en el acto y mejoran cuando se sostiene.
type window struct{ reach, stops steady }

func plan(race int, completed uint32, fuel, energy tank, w *window) Advice {
	a := Advice{RaceLaps: race, HasEnergy: energy.rate > 0, Action: Finish, Reason: "recursos suficientes", Alert: AlertFinish}
	tanks := [2]tank{fuel, energy}
	gauges := [2]*Resource{&a.Fuel, &a.Energy}
	reachAt := func(factor float64) reach {
		r := fuel.reach(race, factor)
		v := energy.reach(race, factor)
		return reach{min(r.current, v.current), min(r.full, v.full), min(r.final, v.final)}
	}
	finishes := func(factor float64) bool {
		for _, t := range tanks {
			if t.rate > 0 && t.level < t.needed(race, factor)+t.spare(factor) {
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
		margin := (t.level - t.needed(race, 1) - t.spare(1)) / t.rate
		if margin < a.MarginLaps {
			a.MarginLaps = margin
			if i == 0 {
				a.Reason = reasonFuel
			} else {
				a.Reason = reasonEnergy
			}
		}
	}
	if finishes(1) {
		return a
	}
	a.Action, a.Alert = Stop, AlertShort
	r := reachAt(1)
	last := min(r.current, race-1)
	if last > 1 {
		last = max(1, min(last, int(w.reach.set(int64(completed)+int64(last), completed, 1, lower)-int64(completed))))
	}
	if last < 1 || r.full < 1 || r.final < 1 {
		a.MinimumStops = -1
		a.Reason = reasonNoWindow
		return a
	}
	stops := 1 + (max(0, race-last-r.final)+r.full-1)/r.full
	a.MinimumStops = int(w.stops.set(int64(stops), completed, confirmLaps, higher))
	first := int64(completed) + int64(race-r.final-(a.MinimumStops-1)*r.full)
	a.FirstStopLap, a.LastStopLap = uint64(max(1, first)), uint64(completed)+uint64(last)
	switch last {
	case 1:
		a.Alert = AlertNow
	case 2:
		a.Alert = AlertSoon
	}
	for i, t := range tanks {
		if t.rate == 0 {
			continue
		}
		add := t.capacity - max(0, t.level-t.needed(last, 1))
		if a.MinimumStops == 1 {
			add = min(add, max(0, t.over(float64(race-last), 1)+t.spare(1)+fillLaps*t.rate-max(0, t.level-t.needed(last, 1))))
		}
		gauges[i].Add = add
	}
	canSave := func(factor float64) bool {
		if a.MinimumStops == 1 {
			return finishes(factor)
		}
		r := reachAt(factor)
		return r.current >= 1 && r.final >= 1 && r.current+r.final+(a.MinimumStops-2)*r.full >= race
	}
	if low, high := 1-maxSaving, 1.0; canSave(low) {
		for range 10 {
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
