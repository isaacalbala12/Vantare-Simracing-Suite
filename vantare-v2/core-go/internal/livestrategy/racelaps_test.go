package livestrategy

import (
	"testing"
	"time"

	"vantare/core/internal/domain"
)

// timedRace es una foto en la vuelta 5 de una carrera a la que le quedan 15 min.
func timedRace(at time.Duration) *domain.Snapshot {
	return &domain.Snapshot{Epoch: 1, Origin: domain.Origin{ReceivedAt: at}, State: domain.State{
		SourceState: domain.SourceStateLive,
		Session: domain.Session{ID: 1, Kind: domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace}), GamePhase: domain.PhaseGreen,
			TrackLengthM: domain.Reliable(5000.0), RemainingS: domain.Reliable(900.0)},
		Player: &domain.Player{Car: 1},
		Cars: []domain.Car{{ID: 1, Position: domain.Reliable(uint32(1)), Laps: domain.Reliable(uint32(5)),
			LapDistanceM: domain.Reliable(2500.0), EstimatedLapS: domain.Reliable(90.0)}}}}
}

// Lo último aguanta un corte de quince segundos y no pasa a otra época, sesión ni
// coche.
func TestRaceLapsAreHeldBrieflyAndNeverInherited(t *testing.T) {
	blind := func(s *domain.Snapshot) { s.State.Cars[0].Laps = domain.Quality[uint32]{} }
	for name, tc := range map[string]struct {
		at     time.Duration
		change func(*domain.Snapshot)
		held   bool
	}{
		"a los 14 s":          {14 * time.Second, blind, true},
		"a los 16 s":          {16 * time.Second, blind, false},
		"reloj atrás":         {-time.Second, blind, false},
		"otra época":          {time.Second, func(s *domain.Snapshot) { blind(s); s.Epoch = 2 }, false},
		"otra sesión":         {time.Second, func(s *domain.Snapshot) { blind(s); s.State.Session.ID = 2 }, false},
		"otro coche":          {time.Second, func(s *domain.Snapshot) { blind(s); s.State.Player.Car, s.State.Cars[0].ID = 2, 2 }, false},
		"a los 14 s, sin LMU": {14 * time.Second, func(s *domain.Snapshot) { s.State.SourceState = domain.SourceStateStale }, true},
	} {
		var r RaceLaps
		first := r.Update(timedRace(time.Minute))
		if first.Level != domain.QualityEstimated || first.Value < 10 {
			t.Fatalf("sin dato de partida: %+v", first)
		}
		photo := timedRace(time.Minute + tc.at)
		tc.change(photo)
		want := domain.Quality[uint32]{}
		if tc.held {
			want = domain.FromEstimate(first.Value, true, photo.State.SourceState != domain.SourceStateLive)
		}
		if got := r.Update(photo); got != want {
			t.Errorf("%s: %+v, se esperaba %+v", name, got, want)
		}
	}
}
