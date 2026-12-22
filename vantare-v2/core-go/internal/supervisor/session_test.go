package supervisor

import (
	"slices"
	"testing"
	"time"
)

func checkActions(t *testing.T, got []action, want ...action) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("acciones = %v, se esperaban %v", got, want)
	}
}

func TestSessionShutdownOrderAndDeadlines(t *testing.T) {
	for _, grace := range []time.Duration{3 * time.Second, 350 * time.Millisecond} {
		t.Run(grace.String(), func(t *testing.T) {
			now := time.Unix(1, 0)
			s := NewSession([]Policy{CorePolicy(2), ConsumerPolicy(2), PermittedPolicy(2), ObserverPolicy()}, grace, now)
			checkActions(t, s.step(event{kind: tick, permitted: true}, now),
				action{kind: spawn, index: 0}, action{kind: spawn, index: 1}, action{kind: spawn, index: 2}, action{kind: spawn, index: 3})
			for i := range s.children {
				s.step(event{kind: started, index: i}, now)
			}
			checkActions(t, s.step(event{kind: stop, reason: Stopped}, now),
				action{kind: stopWorkers}, action{kind: closeChild, index: 2}, action{kind: closeChild, index: 1}, action{kind: closeChild, index: 3})
			checkActions(t, s.step(event{kind: stop, reason: Failed}, now.Add(time.Millisecond)))
			coreAt := now.Add(grace - min(time.Second, grace/2))
			checkActions(t, s.step(event{kind: tick}, coreAt.Add(-time.Millisecond)))
			checkActions(t, s.step(event{kind: tick}, coreAt), action{kind: closeChild, index: 0})
			checkActions(t, s.step(event{kind: tick}, now.Add(grace)),
				action{kind: forceWorkers}, action{kind: kill, index: 1}, action{kind: kill, index: 2}, action{kind: kill, index: 3})
			for i := 1; i < len(s.children); i++ {
				s.step(event{kind: killed, index: i, success: true}, now.Add(grace))
			}
			checkActions(t, s.step(event{kind: tick}, coreAt.Add(ProducerClose-time.Millisecond)))
			checkActions(t, s.step(event{kind: tick}, coreAt.Add(ProducerClose)), action{kind: kill, index: 0})
			s.step(event{kind: killed, index: 0, success: true}, coreAt.Add(ProducerClose))
			if !s.finished || s.reason != Stopped {
				t.Fatalf("fin=%v motivo=%v", s.finished, s.reason)
			}
		})
	}
}

func TestSessionRestartAndRevocation(t *testing.T) {
	now := time.Unix(1, 0)
	s := NewSession([]Policy{PermittedPolicy(2), ObserverPolicy()}, time.Second, now)
	checkActions(t, s.step(event{kind: tick}, now), action{kind: spawn, index: 1})
	checkActions(t, s.step(event{kind: spawnFailed, index: 1}, now))
	checkActions(t, s.step(event{kind: tick, permitted: true}, now), action{kind: spawn, index: 0})
	s.step(event{kind: started}, now)
	checkActions(t, s.step(event{kind: tick}, now), action{kind: closeChild})
	checkActions(t, s.step(event{kind: tick}, now.Add(time.Second)), action{kind: kill})
	checkActions(t, s.step(event{kind: killed, success: true}, now.Add(time.Second)))
	checkActions(t, s.step(event{kind: tick, permitted: true}, now.Add(time.Second)), action{kind: spawn})
	now = now.Add(time.Second)
	for _, tc := range []struct{ run, delay time.Duration }{
		{0, 250 * time.Millisecond}, {0, 500 * time.Millisecond}, {30 * time.Second, 250 * time.Millisecond}, {0, 500 * time.Millisecond},
	} {
		s.step(event{kind: started}, now)
		now = now.Add(tc.run)
		checkActions(t, s.step(event{kind: exited}, now), action{kind: backoff, delay: tc.delay})
		checkActions(t, s.step(event{kind: tick, permitted: true}, now.Add(tc.delay-time.Millisecond)))
		now = now.Add(tc.delay)
		checkActions(t, s.step(event{kind: tick, permitted: true}, now), action{kind: spawn})
	}
	s.step(event{kind: started}, now)
	checkActions(t, s.step(event{kind: exited}, now), action{kind: stopWorkers})
	if !s.stopping || s.reason != Exhausted {
		t.Fatalf("motivo=%v", s.reason)
	}
}
