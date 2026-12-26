package livestrategy

import (
	"time"

	"vantare/core/internal/domain"
)

// RaceLaps cuenta, para las fotos, las vueltas que le quedan al piloto en una
// carrera con límite de tiempo, contando la que está en curso. Es el mismo cálculo
// por exceso del consejo, sin necesitar el consumo: puede sobrar una, nunca faltar.
type RaceLaps struct {
	epoch    uint64
	session  domain.SessionID
	me       lapTrack
	end      raceEnd
	left     uint32
	at       time.Duration // última vez calculado
	known    bool
	total    uint32 // vuelta en que acaba según raceEnd.near; 0, sin ella
	flag     bool   // el líder ya acabó
	flagLaps uint32 // vueltas del piloto entonces
	done     bool   // y el piloto también
}

// Update da un hueco si no es una carrera con límite de tiempo en marcha, si antes
// se acaban las vueltas o si no se sabe.
func (r *RaceLaps) Update(photo *domain.Snapshot) domain.Quality[uint32] {
	s, now := &photo.State, photo.Origin.ReceivedAt
	car := s.PlayerCar()
	if car == nil {
		return domain.Quality[uint32]{}
	}
	if photo.Epoch != r.epoch || s.Session.ID != r.session || car.ID != r.me.car {
		*r = RaceLaps{epoch: photo.Epoch, session: s.Session.ID, me: lapTrack{car: car.ID}}
	}
	if kind, ok := s.Session.Kind.LastKnown(); !ok || kind.Tag != domain.SessionKindRace {
		r.known = false
		return domain.Quality[uint32]{}
	}
	live := s.SourceState == domain.SourceStateLive
	if _, finished := s.Session.Timing.FinishedAtS.LastKnown(); finished {
		if _, byLaps := s.Session.LapsTotal.LastKnown(); byLaps && !r.end.timed {
			return domain.Quality[uint32]{} // la foto ya las trae
		}
		return domain.FromEstimate(r.lastLap(car, s.Session.TrackLengthM, now), true, !live)
	}
	if live && (green(&s.Session) || neutralized(s)) {
		if at, ok := r.me.observe(car, s.Session.TrackLengthM, now); ok {
			left, reason := r.end.laps(s, now, &r.me, at)
			if reason == "" && r.end.timed {
				if near, ok := r.end.near(&r.me, at); ok {
					r.total = at.laps + near
				} else if r.end.fresh {
					r.total = 0
				}
				// Si el líder no se ve un momento, sigue la última cuenta.
				if r.total > at.laps {
					left = min(left, int(r.total-at.laps))
				}
				r.left, r.at, r.known = uint32(left), now, true
				return domain.Estimated(r.left)
			}
			if !r.end.timed {
				r.known = false
			}
		}
	}
	// Junto a meta o en un corte breve sigue valiendo lo último.
	if !r.known || now < r.at || now-r.at > holdLimit {
		r.known = false
		return domain.Quality[uint32]{}
	}
	return domain.FromEstimate(r.left, true, !live)
}

// lastLap: con el líder ya en meta, al piloto le queda la vuelta en curso hasta que
// él también cruza, y luego ninguna.
func (r *RaceLaps) lastLap(car *domain.Car, length domain.Quality[float64], now time.Duration) uint32 {
	// La misma vuelta que situaba la cuenta: el contador puede ir por detrás.
	if at, ok := r.me.observe(car, length, now); ok {
		if !r.flag {
			r.flag, r.flagLaps = true, at.laps
		}
		r.done = r.done || at.laps > r.flagLaps
	}
	if r.done = r.done || car.Done; r.done {
		return 0
	}
	return 1
}
