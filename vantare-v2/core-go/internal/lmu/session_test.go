package lmu

import (
	"encoding/binary"
	"math"
	"slices"
	"testing"
	"time"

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

// El reloj que vuelve a cero es otra sesión, también después de 24 h, salvo que
// algún coche conserve vueltas.
func TestSessionRestartAfterTheClockGoesBack(t *testing.T) {
	const row = scoringBase + 42*scoringStride
	for _, tc := range []struct {
		name          string
		before, after float64
		laps          uint16
		restarts      bool
	}{
		{"reinicio corto", 600, 5, 0, true},
		{"reinicio corto con vueltas", 600, 5, 3, true},
		{"tras 24 h sin vueltas", 24*3600 + 90, 5, 0, true},
		{"paso de las 24 h en carrera", 24*3600 + 90, 5, 380, false},
		{"tras 24 h, retroceso a mitad", 24*3600 + 90, 600, 380, true},
	} {
		frame := fixture(t, fixtureRoot+track1420)
		var events []ReplayEvent
		put := func(clock float64, laps uint16) []byte {
			b := slices.Clone(frame)
			binary.LittleEndian.PutUint64(b[1700:], math.Float64bits(clock))
			binary.LittleEndian.PutUint64(b[1708:], math.Float64bits(200000))
			binary.LittleEndian.PutUint16(b[row+100:], laps)
			return b
		}
		for i, b := range [][]byte{put(tc.before, 380), put(tc.after, tc.laps)} {
			events = append(events, ReplayEvent{Kind: ReplayEventShm, At: time.Duration(i) * 100 * time.Millisecond, Frame: b})
		}
		replay := NewReplay("1.4.2.0", events)
		var ids []domain.SessionID
		for _, e := range events {
			o, ok, err := replay.Poll(e.At)
			if !ok || err != nil {
				t.Fatal(err)
			}
			ids = append(ids, o.State.Session.ID)
		}
		if restarted := ids[1] != ids[0]; restarted != tc.restarts {
			t.Errorf("%s: sesiones %v", tc.name, ids)
		}
	}
}

// lapped es la imagen de una carrera en marcha: el primer coche tiene vueltas.
func lapped(frame []byte) []byte {
	binary.LittleEndian.PutUint16(frame[scoringBase+100:], 380)
	return frame
}

func TestSessionRunningFromNativePhase(t *testing.T) {
	for _, kind := range []kind{practice, qualifying, race} {
		for _, phase := range []uint8{0, 3, domain.PhaseGreen, domain.PhaseFullCourseYellow, phaseOver} {
			tr := translator{frame: frame{kind: kind, phase: phase}}
			current := tr.observedSession(nil, false, false).State
			stale := tr.observedSession(nil, false, true).State
			if phase == domain.PhaseGreen || phase == domain.PhaseFullCourseYellow {
				same(t, "sesión en marcha", current, domain.Reliable(domain.SessionStateRunning))
				same(t, "sesión caducada", stale, domain.Stale(domain.SessionStateRunning))
			} else {
				unavailable(t, "sesión sin prueba de estar en marcha", current)
			}
		}
	}
}
