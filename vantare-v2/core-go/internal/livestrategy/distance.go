package livestrategy

import (
	"math"
	"time"

	"vantare/core/internal/domain"
)

const (
	maxRaceLaps = 100000
	// Lo que puede alargarse la última vuelta del líder si para en ella.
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
	ran    bool // el reloj se ha visto correr
	over   bool // agotado: ya no se añaden vueltas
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

func (r *raceEnd) estimate(s *domain.State, now time.Duration, me *lapTrack, at position) (float64, string) {
	if total, ok := s.Session.LapsTotal.Current(); ok {
		r.timed = false
		if at.laps >= total {
			return 0, "faltan vueltas restantes de carrera"
		}
		// Un doblado podría desdoblarse antes de la bandera a cuadros.
		return float64(total), ""
	}
	r.timed = true
	clock, ok := s.Session.RemainingS.Current()
	if !ok || !finite(clock) || clock < 0 || (clock == 0 && !r.ran) {
		return 0, "falta el reloj de carrera"
	}
	r.ran, r.over = true, clock == 0
	var leader, second *domain.Car
	for i := range s.Cars {
		switch pos, _ := s.Cars[i].Position.Current(); pos {
		case 1:
			leader = &s.Cars[i]
		case 2:
			second = &s.Cars[i]
		}
	}
	if leader == nil || s.Session.MissingPosition == 1 {
		return 0, "falta el líder"
	}
	if me.fast == 0 {
		return 0, "falta ritmo del piloto"
	}
	mine := float64(at.laps) + at.done
	// Al agotarse el reloj, la carrera acaba en el siguiente paso del líder.
	if leader.ID == me.car {
		return lapsAt(mine, clock, me.fast) + 1, ""
	}
	first, ok := r.leader.observe(leader, s.Session.TrackLengthM, now)
	if !ok || r.leader.fast == 0 {
		return 0, "falta ritmo o progreso del líder"
	}
	// Nadie da más vueltas que el líder.
	most := lapsAt(float64(first.laps)+first.done, clock, r.leader.fast) + 1
	flag := clock + r.leader.slow + pitCushion(second)
	// Salvo que lo releve el propio piloto.
	most = max(most, lapsAt(mine, clock, me.fast)+1)
	return min(most, lapsAt(mine, flag, me.fast)+1), ""
}

// lapsAt son las vueltas completas dentro de unos segundos, a ese ritmo.
func lapsAt(from, seconds, pace float64) float64 {
	return max(math.Floor(from), math.Floor(from+seconds/pace))
}

// pitCushion es lo que el líder puede perder parando en la última vuelta sin
// dejar de serlo: su ventaja sobre el segundo.
func pitCushion(second *domain.Car) float64 {
	if second == nil {
		return lateStopS
	}
	if gap, ok := second.GapLeader.Current(); ok && gap.Kind == domain.GapKindTime && finite(gap.Seconds) {
		return min(lateStopS, max(0, gap.Seconds))
	}
	return lateStopS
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
