package lmu

import (
	"slices"
	"testing"

	"vantare/core/internal/domain"
)

// Cada bandera tiene la edad de su documento: la vieja no arrastra a la nueva.
func TestEachFlagKeepsItsOwnAge(t *testing.T) {
	session := &sessionInfo{globalYellow: true}
	player := &domain.Player{Car: 7}
	yellow := domain.Flag{Kind: domain.FlagKind{Tag: domain.FlagKindYellow}}
	blue := domain.Flag{Kind: domain.FlagKind{Tag: domain.FlagKindBlue}, Scope: domain.FlagScope{Tag: domain.FlagScopeCar, Car: 7}}
	car := when(domain.FlagKindBlue, true)
	for _, tc := range []struct {
		name                          string
		rest                          *sessionInfo
		fresh                         bool
		flag                          optional[domain.FlagKindTag]
		playerFresh, stale, staleWant bool
		want                          []domain.Flag
	}{
		{"las dos al día", session, true, car, true, false, false, []domain.Flag{yellow, blue}},
		{"la del coche vieja", session, true, car, false, false, false, []domain.Flag{yellow}},
		{"la de sesión vieja", session, false, car, true, false, false, []domain.Flag{blue}},
		{"las dos viejas", session, false, car, false, false, true, []domain.Flag{yellow, blue}},
		{"solo la del coche, vieja", nil, false, car, false, false, true, []domain.Flag{blue}},
		{"solo la de sesión, vieja", session, false, optional[domain.FlagKindTag]{}, false, false, true, []domain.Flag{yellow}},
		{"sesión sin banderas y coche viejo", &sessionInfo{}, true, car, false, false, true, []domain.Flag{blue}},
		{"LMU callado", session, true, car, true, true, true, []domain.Flag{yellow, blue}},
	} {
		got := observedFlags(tc.rest, tc.fresh, player, tc.flag, tc.playerFresh, tc.stale)
		want := domain.FromSource(tc.want, true, tc.staleWant)
		if got.Level != want.Level || !slices.Equal(got.Value, want.Value) {
			t.Errorf("%s: %+v, se esperaba %+v", tc.name, got, want)
		}
	}
}
