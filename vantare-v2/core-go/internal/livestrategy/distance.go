package livestrategy

import (
	"math"

	"vantare/core/internal/domain"
)

const maxRaceLaps = 100000

func lapsRemaining(s *domain.State, player *domain.Car) (int, bool, string) {
	if total, ok := s.Session.LapsTotal.Current(); ok {
		if pos, ok := player.Position.Current(); !ok || pos != 1 {
			// El piloto podría desdoblarse antes de la bandera a cuadros.
			laps, known := player.Laps.Current()
			if !known || laps >= total || total-laps > maxRaceLaps {
				return 0, false, "faltan vueltas restantes del piloto"
			}
			return int(total - laps), false, ""
		}
		laps, known := s.Session.LapsRemaining.Current()
		if !known || laps == 0 || laps > total || laps > maxRaceLaps {
			return 0, false, "faltan vueltas restantes de carrera"
		}
		return int(laps), false, ""
	}
	remaining, ok := s.Session.RemainingS.Current()
	if !ok || !finite(remaining) || remaining < 0 {
		return 0, true, "falta el reloj de carrera"
	}
	var leader *domain.Car
	for i := range s.Cars {
		if pos, ok := s.Cars[i].Position.Current(); ok && pos == 1 {
			leader = &s.Cars[i]
			break
		}
	}
	if leader == nil || s.Session.MissingPosition == 1 {
		return 0, true, "falta el líder"
	}
	if remaining == 0 && leader.ID == player.ID {
		return 1, true, ""
	}
	pace, toLine, ok := crossing(leader)
	if !ok {
		return 0, true, "falta ritmo o progreso del líder"
	}
	// A reloj cero aún queda cruzar meta. Un cruce exactamente en el
	// vencimiento se cuenta como previo para resolver la duda por exceso.
	whole := math.Max(0, 1+math.Floor((remaining-toLine)/pace))
	count := whole + 1
	if leader.ID != player.ID {
		ownPace, ownLine, ok := crossing(player)
		if !ok {
			return 0, true, "falta ritmo o progreso del piloto"
		}
		// El líder puede tardar hasta otra vuelta tras agotarse el reloj.
		slow := pace
		if last, ok := leader.LastLapS.Current(); ok && finite(last) {
			slow = max(slow, last)
		}
		flag := remaining + slow
		count = max(count, 2+math.Floor((flag-ownLine)/ownPace))
	}
	if count > maxRaceLaps {
		return 0, true, "duración de carrera fuera de rango"
	}
	return int(count), true, ""
}

func crossing(c *domain.Car) (pace, toLine float64, ok bool) {
	pits, pitKnown := c.InPits.Current()
	if !pitKnown || pits {
		return 0, 0, false
	}
	var paceKnown bool
	for _, q := range [...]domain.Quality[float64]{c.BestLapS, c.LastLapS} {
		if v, ok := q.Current(); ok && finite(v) && v >= 10 && (!paceKnown || v < pace) {
			pace, paceKnown = v, true
		}
	}
	elapsed, known := c.LapElapsedS.Current()
	if !paceKnown || !known || !finite(elapsed) || elapsed < 0 {
		return 0, 0, false
	}
	if trackTime, ok := c.TrackTimeS.Current(); ok && finite(trackTime) && trackTime >= 0 {
		if native, ok := c.EstimatedLapS.Current(); ok && finite(native) && native > 0 && trackTime <= native {
			elapsed = pace * trackTime / native
		}
	}
	return pace, max(0, pace-elapsed), true
}
