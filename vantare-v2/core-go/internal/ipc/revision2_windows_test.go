package ipc

import "testing"

// El núcleo se cae y vuelve después de que el reloj haya retrocedido una hora:
// su época (hora de arranque) es menor que la anterior.
func TestRevision2RightsFeedFollowsACoreRestartedAfterAClockStepBack(t *testing.T) {
	const before, after = uint64(1_700_003_600_000), uint64(1_700_000_000_000)
	var cursor cursorRights
	if observeFeed(active(before, 9, before), nil, nil, &cursor, before) == nil {
		t.Fatal("sin derechos de partida")
	}
	for _, minutes := range []uint64{0, 1, 30, 59} {
		now := after + minutes*60_000
		if observeFeed(active(after, 5+minutes, now), nil, nil, &cursor, now) == nil {
			t.Errorf("%d min después del reinicio el núcleo concede y el lector lo ignora", minutes)
		}
	}
}
