package core

import (
	"time"

	"vantare/core/internal/domain"
)

// situation confirma la situación central: 250 ms antes de ocultar y
// recuperación inmediata.
type situation struct {
	candidate domain.DrivingSituation
	since     time.Duration
	pending   bool
	confirmed domain.DrivingSituation
	last      time.Duration
	seen      bool
}

func (s *situation) reset() { *s = situation{} }

func (s *situation) deadline() (time.Duration, bool) {
	return s.since + domain.SituationConfirm, s.pending && s.candidate != s.confirmed
}

// advance confirma dentro del plazo vigente una pausa cuyo estado quedó
// congelado, sin inventar otra adquisición.
func (s *situation) advance(now time.Duration) (domain.DrivingSituation, bool) {
	if s.pending && s.seen && now >= s.last && now-s.last < domain.StallLimit &&
		now-s.since >= domain.SituationConfirm && s.candidate != s.confirmed {
		s.confirmed = s.candidate
		return s.candidate, true
	}
	return 0, false
}

func (s *situation) update(snapshot *domain.Snapshot) {
	state := &snapshot.State
	candidate := domain.DrivingSituationUnknown
	switch state.SourceState {
	case domain.SourceStatePaused:
		candidate = domain.DrivingSituationPaused
	case domain.SourceStateLive:
		switch state.DrivingSituation {
		case domain.DrivingSituationGarage, domain.DrivingSituationReplay, domain.DrivingSituationOnTrack:
			candidate = state.DrivingSituation
		default:
			// Boxes y velocidad no distinguen garaje de una parada: solo el
			// adaptador aporta evidencia de Garage.
			car := state.PlayerCar()
			fast := state.Player != nil && state.Player.Telemetry.SpeedMps.Level == domain.QualityReliable &&
				state.Player.Telemetry.SpeedMps.Value > 0.5
			if fast || (car != nil && car.InPits == domain.Reliable(false)) {
				candidate = domain.DrivingSituationOnTrack
			}
		}
	}
	now := snapshot.Origin.ReceivedAt
	if s.seen && (now < s.last || now-s.last >= domain.StallLimit) {
		s.reset()
	}
	s.last, s.seen = now, true
	if candidate.OffTrack() {
		if !s.pending || s.candidate != candidate || now < s.since {
			s.candidate, s.since, s.pending = candidate, now, true
		}
		if now-s.since >= domain.SituationConfirm {
			s.confirmed = candidate
		}
	} else {
		s.pending = false
		s.confirmed = candidate
	}
	state.DrivingSituation = s.confirmed
}
