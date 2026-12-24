package flows

import "testing"

func drop(l *SeriesLosses, index uint64, disconnected bool) {
	l.dropped(index, l.seen(), disconnected)
}

func writing() *SeriesLosses {
	l := &SeriesLosses{}
	l.caughtUp()
	return l
}

func wantCause(t *testing.T, l *SeriesLosses, limit uint64, want LossCause) {
	t.Helper()
	if got := l.before(limit); got != want {
		t.Fatalf("before(%d) = %q, quería %q", limit, got, want)
	}
}

func TestMergingCausesNeverInventsOne(t *testing.T) {
	c, w, m, u := LossCaptureBackpressure, LossWriterDown, LossMixed, LossUnknown
	for _, v := range [][3]LossCause{
		{c, c, c}, {w, w, w}, {m, m, m}, {c, w, m}, {m, c, m}, {m, w, m},
		{u, u, u}, {u, c, u}, {u, w, u}, {u, m, u},
	} {
		if v[0].Merge(v[1]) != v[2] || v[1].Merge(v[0]) != v[2] {
			t.Errorf("merge %v", v)
		}
	}
	for _, name := range []string{"captureBackpressure", "writerDown", "mixed", "unknown"} {
		if string(LossCauseFromName(name)) != name {
			t.Errorf("nombre %q", name)
		}
	}
	if LossCauseFromName("pcBusy") != "" {
		t.Error("nombre ajeno aceptado")
	}
}

func TestAFullQueueIsLoadOnlyWhileNothingSaysStorageWasFailing(t *testing.T) {
	l := writing()
	wantCause(t, l, ^uint64(0), "")
	drop(l, 3, false)
	wantCause(t, l, 3, "")
	wantCause(t, l, 4, LossCaptureBackpressure)
	l.answered()
	l.down()
	wantCause(t, l, 4, LossCaptureBackpressure)

	l = writing()
	drop(l, 3, false)
	drop(l, 4, false)
	l.down()
	wantCause(t, l, 5, LossUnknown)
	l.resumed()
	l.answered()
	wantCause(t, l, 5, LossUnknown)
}

func TestDropsWithStorageDownAndBothCauses(t *testing.T) {
	l := writing()
	l.down()
	drop(l, 5, false)
	l.caughtUp()
	drop(l, 6, false)
	l.answered()
	wantCause(t, l, 7, LossWriterDown)

	l = writing()
	drop(l, 2, false)
	l.answered()
	l.down()
	drop(l, 5, false)
	wantCause(t, l, 5, LossCaptureBackpressure)
	wantCause(t, l, 6, LossMixed)
}

func TestDropsWhileStartingOrCatchingUpAreDoubtForGood(t *testing.T) {
	l := &SeriesLosses{}
	drop(l, 1, false)
	l.answered()
	l.caughtUp()
	wantCause(t, l, 2, LossUnknown)
	drop(l, 9, false)
	l.answered()
	wantCause(t, l, 10, LossUnknown)

	l = writing()
	l.down()
	l.resumed()
	drop(l, 7, false)
	l.answered()
	wantCause(t, l, 8, LossUnknown)

	l = writing()
	l.down()
	l.resumed()
	l.caughtUp()
	drop(l, 3, false)
	wantCause(t, l, 4, LossCaptureBackpressure)
}

func TestADisconnectedWriterIsDown(t *testing.T) {
	for _, l := range []*SeriesLosses{{}, writing()} {
		drop(l, 1, true)
		wantCause(t, l, 2, LossWriterDown)
	}
}
