package livestrategy

import (
	"testing"

	"vantare/core/internal/domain"
)

// Un margen que contradice el veredicto no se publica.
func TestPublishedMargin(t *testing.T) {
	for _, tc := range []struct {
		action Action
		margin float64
		want   float64
	}{{Finish, 2, 2}, {Finish, -.1, 0}, {Stop, -2, -2}, {Stop, .1, 0}} {
		a := Advice{Action: tc.action, MarginLaps: tc.margin}
		if got := a.Published(); got.MarginLaps != tc.want {
			t.Errorf("%s con %v: %+v", tc.action, tc.margin, got)
		}
		held := Advice{Action: Waiting, Held: tc.action, MarginLaps: tc.margin}
		if got := held.Published(); got.MarginLaps != tc.want || !got.Held || got.Verdict == domain.VerdictNone {
			t.Errorf("en espera, %s con %v: %+v", tc.action, tc.margin, got)
		}
	}
}
