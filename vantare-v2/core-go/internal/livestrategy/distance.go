package livestrategy

import (
	"math"
	"time"

	"vantare/core/internal/domain"
)

const (
	maxRaceLaps = 100000
	// Lo que puede alargarse la última vuelta del líder si para en ella. Vale
	// también con el segundo pegado: pueden parar los dos.
	lateStopS = 90.0
)

// steady sigue a un valor: hacia el lado malo en el acto; hacia el bueno, solo
// tras sostenerse las vueltas pedidas, y con el peor valor visto entretanto.
type steady struct {
	value, best int64
	since       uint32
	known, wait bool
}

func (s *steady) set(value int64, lap, sustained uint32, worse func(a, b int64) bool) int64 {
	switch {
	case !s.known || worse(value, s.value):
		*s = steady{value: value, known: true}
	case value == s.value:
		s.wait = false
	case !s.wait || worse(value, s.best):
		if !s.wait {
			s.since = lap
		}
		s.best, s.wait = value, true
	}
	if s.wait && lap >= s.since && lap-s.since >= sustained {
		s.value, s.wait = s.best, false
	}
	return s.value
}

func higher(a, b int64) bool { return a > b }
func lower(a, b int64) bool  { return a < b }

// raceEnd calcula por exceso en qué vuelta acaba la carrera del piloto.
type raceEnd struct {
	leader lapTrack
	total  steady
	timed  bool
	ran    bool    // el reloj se ha visto correr
	over   bool    // agotado: ya no se añaden vueltas
	open   bool    // agotado, y el líder aún no ha cruzado
	extra  float64 // vueltas de más que le caben al piloto si el líder se retrasa
	clock  float64
	at     time.Duration
	waved  domain.CarID // el líder al agotarse
	final  uint32       // y sus vueltas
	// De la última foto, si byClock dio dato: dónde va el líder o si es el piloto.
	fresh, leads bool
	first        position
}

// near es la cuenta sin el margen por una parada tardía del líder, para cuando ya
// queda menos de una vuelta de reloj: con él, quien cruza justo detrás leería que le
// falta una vuelta más. Sigue siendo por exceso entre el ritmo rápido y el lento.
func (r *raceEnd) near(me *lapTrack, at position) (uint32, bool) {
	if !r.fresh || !r.timed || r.clock >= me.slow {
		return 0, false
	}
	if r.over && !r.open {
		return 1, true // el líder ya ha cruzado
	}
	mine := at.before()
	end := lapsAt(mine, r.clock, me.fast) + 1
	if !r.leads {
		lead := r.first.before()
		own := end
		for _, pace := range [...]float64{r.leader.fast, r.leader.slow} {
			last := lapsAt(lead, r.clock, pace) + 1
			end = max(end, min(max(last, own), lapsAt(mine, (last-lead)*pace, me.fast)+1))
		}
	}
	return uint32(max(1, end-float64(at.laps))), true
}

// laps devuelve las vueltas que faltan, contando la que está en curso.
func (r *raceEnd) laps(s *domain.State, now time.Duration, me *lapTrack, at position) (int, string) {
	total, reason := r.estimate(s, now, me, at)
	if reason != "" && r.total.known && r.timed && r.total.value > int64(at.laps) {
		return int(r.total.value - int64(at.laps)), "" // el líder no se ve: sigue lo calculado
	}
	if reason != "" {
		return 0, reason
	}
	if total-float64(at.laps) > maxRaceLaps {
		return 0, "duración de carrera fuera de rango"
	}
	value := int64(total)
	if r.over && r.total.known {
		value = min(value, r.total.value)
	}
	r.total.set(value, at.laps, 1, higher)
	return int(max(1, r.total.value-int64(at.laps))), ""
}

// estimate da la vuelta en que acaba. Con límite de vueltas y de tiempo, manda el
// que llegue antes.
func (r *raceEnd) estimate(s *domain.State, now time.Duration, me *lapTrack, at position) (float64, string) {
	total, byLaps := s.Session.LapsTotal.Current()
	if byLaps && at.laps >= total {
		r.timed = false
		return 0, "faltan vueltas restantes de carrera"
	}
	end, reason := r.byClock(s, now, me, at)
	r.timed = !byLaps || reason == "" && end < float64(total)
	if r.timed {
		return end, reason
	}
	r.over, r.extra = false, 0
	// Un doblado podría desdoblarse antes de la bandera a cuadros.
	return float64(total), ""
}

func (r *raceEnd) byClock(s *domain.State, now time.Duration, me *lapTrack, at position) (float64, string) {
	r.fresh = false
	clock, ok := s.Session.RemainingS.Current()
	if !ok || !finite(clock) || clock < 0 || (clock == 0 && !r.ran) {
		return 0, "falta el reloj de carrera"
	}
	// Un cero al que le faltaba más de un minuto no es el final.
	if r.ran && clock == 0 && 0 < r.clock-(now-r.at).Seconds()-60 {
		return 0, "comprobando el reloj de carrera"
	}
	if clock > 0 {
		r.open, r.waved, r.extra = false, 0, 0
	} else if !r.over {
		r.open = true
	}
	if r.open {
		r.extra = 1 // mientras no se sepa dónde va el líder
	}
	r.ran, r.over, r.clock, r.at = true, clock == 0, clock, now
	var leader *domain.Car
	for i := range s.Cars {
		if pos, ok := s.Cars[i].Position.Current(); ok && pos == 1 {
			leader = &s.Cars[i]
			break
		}
	}
	if leader == nil {
		return 0, "falta el líder"
	}
	if me.fast == 0 {
		return 0, "falta ritmo del piloto"
	}
	mine := float64(at.laps) + at.phase
	// Al agotarse el reloj, la carrera acaba en el siguiente paso del líder.
	if leader.ID == me.car {
		r.extra, r.fresh, r.leads = 0, true, true
		return lapsAt(mine, clock, me.fast) + 1, ""
	}
	first, ok := r.leader.observe(leader, s.Session.TrackLengthM, now)
	if !ok || r.leader.fast == 0 {
		return 0, "falta ritmo o progreso del líder"
	}
	if r.open && r.leader.car != r.waved {
		r.final, r.waved = first.laps, r.leader.car
	}
	r.open, r.extra = r.open && first.laps <= r.final, 0
	r.fresh, r.leads, r.first = true, false, first
	// Nadie da más vueltas que el líder.
	most := lapsAt(float64(first.laps)+first.phase, clock, r.leader.fast) + 1
	flag := clock + r.leader.slow + lateStopS
	// Salvo que lo releve el propio piloto.
	most = max(most, lapsAt(mine, clock, me.fast)+1)
	if r.open && r.total.known {
		late := (1-first.phase)*r.leader.slow + lateStopS
		r.extra = min(most, lapsAt(mine, late, me.fast)+1) - float64(r.total.value)
	}
	return min(most, lapsAt(mine, flag, me.fast)+1), ""
}

// before es el avance por tiempo, siempre antes de la meta siguiente: su fase puede
// llegar a 1 sin que el coche haya cruzado.
func (p position) before() float64 { return float64(p.laps) + min(p.phase, 1-1e-6) }

// lapsAt son las vueltas completas dentro de unos segundos, a ese ritmo.
func lapsAt(from, seconds, pace float64) float64 {
	return max(math.Floor(from), math.Floor(from+seconds/pace))
}

// least son las vueltas que quedan como poco si todas fueran así de lentas.
func (r *raceEnd) least(s *domain.State, race int, me *lapTrack, slow float64) int {
	if !r.timed {
		if left, ok := s.Session.LapsRemaining.Current(); ok {
			return max(1, min(race, int(float64(left)*0.7))) // un doblado dará menos que el líder
		}
		return 1
	}
	clock, _ := s.Session.RemainingS.Current()
	return max(1, min(race, int(clock/(me.slow*slow))))
}
