package livestrategy

import (
	"time"

	"vantare/core/internal/domain"
)

// RaceLaps cuenta, para las fotos, las vueltas que le quedan al piloto en una
// carrera por tiempo, contando la que está en curso. Es el mismo cálculo por
// exceso del consejo, sin necesitar el consumo: puede sobrar una, nunca faltar.
type RaceLaps struct {
	epoch   uint64
	session domain.SessionID
	me      lapTrack
	end     raceEnd
	left    uint32
	at      time.Duration // última vez calculado
	known   bool
}

// Update da un hueco si no es una carrera por tiempo en marcha o si no se sabe.
func (r *RaceLaps) Update(photo *domain.Snapshot) domain.Quality[uint32] {
	s, now := &photo.State, photo.Origin.ReceivedAt
	car := s.PlayerCar()
	if car == nil {
		return domain.Quality[uint32]{}
	}
	if photo.Epoch != r.epoch || s.Session.ID != r.session || car.ID != r.me.car {
		*r = RaceLaps{epoch: photo.Epoch, session: s.Session.ID, me: lapTrack{car: car.ID}}
	}
	_, byLaps := s.Session.LapsTotal.LastKnown()
	_, finished := s.Session.Timing.FinishedAtS.LastKnown()
	if kind, ok := s.Session.Kind.LastKnown(); !ok || kind.Tag != domain.SessionKindRace || byLaps || finished {
		r.known = false
		return domain.Quality[uint32]{}
	}
	if s.SourceState == domain.SourceStateLive && (green(&s.Session) || neutralized(s)) {
		if at, ok := r.me.observe(car, s.Session.TrackLengthM, now); ok {
			if left, reason := r.end.laps(s, now, &r.me, at); reason == "" {
				r.left, r.at, r.known = uint32(left), now, true
				return domain.Estimated(r.left)
			}
		}
	}
	// Junto a meta o en un corte breve sigue valiendo lo último.
	if !r.known || now < r.at || now-r.at > holdLimit {
		r.known = false
		return domain.Quality[uint32]{}
	}
	return domain.FromEstimate(r.left, true, s.SourceState != domain.SourceStateLive)
}
