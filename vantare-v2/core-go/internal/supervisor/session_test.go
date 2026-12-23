package supervisor

import (
	"slices"
	"testing"
	"time"
)

var epoch = time.Unix(1_000, 0)

func checkActions(t *testing.T, got []action, want ...action) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("acciones = %v, se esperaban %v", got, want)
	}
}

func spawnOf(i int) action { return action{kind: spawn, index: i} }
func closeOf(i int) action { return action{kind: closeChild, index: i} }
func killOf(i int) action  { return action{kind: kill, index: i} }

var (
	stopW  = action{kind: stopWorkers}
	forceW = action{kind: forceWorkers}
)

func pulse(s *Session, now time.Time, permitted, done bool) []action {
	return s.step(event{kind: tick, permitted: permitted, workersDone: done}, now)
}
func exit(s *Session, i int, success bool, now time.Time) []action {
	return s.step(event{kind: exited, index: i, success: success}, now)
}
func reap(s *Session, i int, now time.Time) []action {
	return s.step(event{kind: killed, index: i, success: true}, now)
}
func start(s *Session, i int, now time.Time) { s.step(event{kind: started, index: i}, now) }
func halt(s *Session, reason Reason, now time.Time) []action {
	return s.step(event{kind: stop, reason: reason}, now)
}

// running is core, overlays, Engineer and diagnostics, all alive.
func running(t *testing.T, grace time.Duration) *Session {
	t.Helper()
	s := NewSession([]Policy{CorePolicy(2), ConsumerPolicy(2), PermittedPolicy(2), ObserverPolicy()}, grace, epoch)
	checkActions(t, pulse(s, epoch, true, false), spawnOf(0), spawnOf(1), spawnOf(2), spawnOf(3))
	for i := range 4 {
		start(s, i, epoch)
	}
	return s
}

func checkFinished(t *testing.T, s *Session, reason Reason) {
	t.Helper()
	if !s.finished || s.reason != reason {
		t.Fatalf("fin=%v motivo=%v, se esperaba %v", s.finished, s.reason, reason)
	}
}

func TestStopClosesConsumersInPolicyOrderAndKeepsOneDeadline(t *testing.T) {
	grace := 3 * time.Second
	s := running(t, grace)
	checkActions(t, halt(s, Stopped, epoch), stopW, closeOf(2), closeOf(1), closeOf(3))
	checkActions(t, halt(s, Failed, epoch.Add(time.Second)))
	if s.reason != Stopped || !s.deadline.Equal(epoch.Add(grace)) {
		t.Fatal("un segundo stop renovó el plazo o cambió el motivo")
	}
	checkActions(t, pulse(s, epoch.Add(1999*time.Millisecond), false, false))
	checkActions(t, pulse(s, epoch.Add(2*time.Second), false, false), closeOf(0))
	checkActions(t, pulse(s, epoch.Add(grace), false, false), forceW, killOf(1), killOf(2), killOf(3))
	for i := 1; i < 4; i++ {
		reap(s, i, epoch.Add(grace))
	}
	// #2873: the core has its own margin since it was asked to close.
	closed := epoch.Add(2 * time.Second)
	checkActions(t, pulse(s, closed.Add(ProducerClose-time.Millisecond), false, false))
	checkActions(t, pulse(s, closed.Add(ProducerClose), false, false), killOf(0))
	reap(s, 0, closed.Add(ProducerClose))
	checkFinished(t, s, Stopped)
}

func TestCoreKeepsClosingWhileStorageSaves(t *testing.T) {
	s := running(t, 3*time.Second)
	halt(s, Stopped, epoch)
	for _, i := range []int{1, 2, 3} {
		exit(s, i, true, epoch)
	}
	checkActions(t, pulse(s, epoch, false, true), closeOf(0))
	checkActions(t, pulse(s, epoch.Add(10*time.Second), false, true))
	checkActions(t, exit(s, 0, true, epoch.Add(12*time.Second)))
	checkFinished(t, s, Stopped)
}

func TestOnlyTheCoreHasItsOwnCloseWindow(t *testing.T) {
	// flows.CloseLimits of the product: storage gives up 1 s before the kill.
	if ProducerClose != 16*time.Second || CorePolicy(1).CloseWindow != ProducerClose || PreviousWait != ProducerClose+2*time.Second {
		t.Fatal("margen del productor")
	}
	for _, p := range []Policy{ConsumerPolicy(1), PermittedPolicy(1), ObserverPolicy()} {
		if p.CloseWindow != 0 {
			t.Fatalf("%+v", p)
		}
	}
}

func TestShortGraceReservesHalfForTheProducer(t *testing.T) {
	s := running(t, 350*time.Millisecond)
	halt(s, Stopped, epoch)
	checkActions(t, pulse(s, epoch.Add(174*time.Millisecond), false, false))
	checkActions(t, pulse(s, epoch.Add(175*time.Millisecond), false, false), closeOf(0))
	if wait := s.waitFor(epoch.Add(340 * time.Millisecond)); wait > 10*time.Millisecond {
		t.Fatal(wait)
	}
}

func TestCleanupFinishesConsumersAndWorkersBeforeTheCore(t *testing.T) {
	s := running(t, 3*time.Second)
	halt(s, Stopped, epoch)
	for _, i := range []int{1, 3, 2} {
		checkActions(t, exit(s, i, true, epoch))
	}
	checkActions(t, pulse(s, epoch, false, true), closeOf(0))
	checkActions(t, exit(s, 0, true, epoch))
	checkFinished(t, s, Stopped)
}

func TestRevocationDoesNotStopTheSession(t *testing.T) {
	grace := 3 * time.Second
	s := running(t, grace)
	checkActions(t, pulse(s, epoch, false, false), closeOf(2))
	checkActions(t, exit(s, 2, false, epoch))
	if s.stopping {
		t.Fatal("la revocación paró la sesión")
	}
	checkActions(t, pulse(s, epoch, true, false), spawnOf(2))
	start(s, 2, epoch)
	pulse(s, epoch, false, false)
	checkActions(t, pulse(s, epoch.Add(grace), false, false), killOf(2))
	reap(s, 2, epoch.Add(grace))
	if s.stopping {
		t.Fatal("la revocación forzada paró la sesión")
	}
}

func TestDeniedChildrenAndObservers(t *testing.T) {
	s := NewSession([]Policy{PermittedPolicy(2), ObserverPolicy()}, time.Second, epoch)
	checkActions(t, pulse(s, epoch, false, false), spawnOf(1))
	s.step(event{kind: spawnFailed, index: 1}, epoch)
	checkActions(t, pulse(s, epoch.Add(30*time.Second), false, false))
	if s.stopping {
		t.Fatal("un observador paró la sesión")
	}
	checkActions(t, pulse(s, epoch.Add(30*time.Second), true, false), spawnOf(0))
}

func TestSuccessfulExitOfARequiredChildStopsTheSession(t *testing.T) {
	for _, i := range []int{0, 1} {
		s := running(t, 3*time.Second)
		if actions := exit(s, i, true, epoch); !slices.Contains(actions, stopW) {
			t.Fatal(actions)
		}
		if !s.stopping || s.reason != Finished || s.reasonIndex != i {
			t.Fatal(s.reason, s.reasonIndex)
		}
	}
}

func TestCrashesBackOffRunOutAndRecover(t *testing.T) {
	now := epoch
	s := NewSession([]Policy{ConsumerPolicy(20)}, time.Second, now)
	pulse(s, now, true, false)
	start(s, 0, now)
	crash := func(ran time.Duration) time.Duration {
		now = now.Add(ran)
		actions := exit(s, 0, false, now)
		if len(actions) != 1 || actions[0].kind != backoff {
			t.Fatal(actions)
		}
		delay := actions[0].delay
		checkActions(t, pulse(s, now.Add(delay-time.Millisecond), true, false))
		now = now.Add(delay)
		checkActions(t, pulse(s, now, true, false), spawnOf(0))
		start(s, 0, now)
		return delay
	}
	for i, want := range []time.Duration{250, 500, 1000, 2000, 4000, 8000, 8000} {
		if got := crash(0); got != want*time.Millisecond {
			t.Fatalf("reinicio %d: %v", i, got)
		}
	}
	if got := crash(30*time.Second - time.Millisecond); got != 8*time.Second {
		t.Fatal(got)
	}
	if got := crash(30 * time.Second); got != 250*time.Millisecond {
		t.Fatal("una ejecución estable no devolvió el presupuesto", got)
	}
}

func TestSpawnFailuresExhaustTheBudgetAndCancelPendingStarts(t *testing.T) {
	s := NewSession([]Policy{CorePolicy(0), ConsumerPolicy(2)}, time.Second, epoch)
	pulse(s, epoch, true, false)
	checkActions(t, s.step(event{kind: spawnFailed, index: 0}, epoch), stopW)
	if s.reason != Exhausted || s.reasonIndex != 0 || s.children[1].state != reaped {
		t.Fatal(s.reason, s.children[1].state)
	}
}

func TestNonzeroExitDuringARequestedCloseDoesNotRestart(t *testing.T) {
	s := running(t, 3*time.Second)
	halt(s, Failed, epoch)
	for _, i := range []int{1, 2, 3} {
		checkActions(t, exit(s, i, false, epoch))
	}
	checkActions(t, pulse(s, epoch, false, true), closeOf(0))
	exit(s, 0, false, epoch)
	checkFinished(t, s, Failed)
}

func TestKillsAreEmittedOnceAndLateEventsAreIgnored(t *testing.T) {
	s := running(t, time.Second)
	pulse(s, epoch, false, false)
	deadline := epoch.Add(time.Second)
	checkActions(t, pulse(s, deadline, false, false), killOf(2))
	checkActions(t, pulse(s, deadline, false, false))
	checkActions(t, exit(s, 2, false, deadline))
	if s.children[2].state != waiting {
		t.Fatal(s.children[2].state)
	}
	checkActions(t, reap(s, 2, deadline))
	checkActions(t, pulse(s, deadline, true, false), spawnOf(2))
	checkActions(t, exit(s, 2, true, deadline))
	checkActions(t, reap(s, 2, deadline))
	if s.children[2].state != spawning {
		t.Fatal("un evento tardío tocó un hijo reprogramado")
	}
	start(s, 2, deadline)
	halt(s, Stopped, deadline)
	at := deadline.Add(time.Second)
	checkActions(t, pulse(s, at, false, true), closeOf(0), killOf(1), killOf(2), killOf(3))
	checkActions(t, pulse(s, at, false, true))
	for i := range 4 {
		exit(s, i, false, at)
		checkActions(t, reap(s, i, at))
		checkActions(t, exit(s, i, true, at))
	}
	checkFinished(t, s, Stopped)
}

func TestDuplicateExitCannotSpendBudget(t *testing.T) {
	s := NewSession([]Policy{ConsumerPolicy(2)}, time.Second, epoch)
	pulse(s, epoch, true, false)
	start(s, 0, epoch)
	exit(s, 0, false, epoch)
	before := s.children[0]
	checkActions(t, exit(s, 0, true, epoch))
	checkActions(t, exit(s, 0, false, epoch))
	checkActions(t, reap(s, 0, epoch))
	if s.children[0] != before || s.stopping {
		t.Fatalf("%+v != %+v", s.children[0], before)
	}
}

func TestExitAfterRevocationKillDuringStopIsNotRescheduled(t *testing.T) {
	for _, success := range []bool{false, true} {
		s := NewSession([]Policy{PermittedPolicy(2)}, time.Second, epoch)
		checkActions(t, pulse(s, epoch, true, true), spawnOf(0))
		start(s, 0, epoch)
		checkActions(t, pulse(s, epoch, false, true), closeOf(0))
		at := epoch.Add(time.Second)
		checkActions(t, pulse(s, at, false, true), killOf(0))
		halt(s, Stopped, at)
		checkActions(t, exit(s, 0, success, at))
		checkFinished(t, s, Stopped)
		checkActions(t, pulse(s, at.Add(time.Second), true, true))
	}
}

func TestFailedRevocationKillIsRetried(t *testing.T) {
	s := NewSession([]Policy{PermittedPolicy(2)}, time.Second, epoch)
	pulse(s, epoch, true, false)
	start(s, 0, epoch)
	pulse(s, epoch, false, false)
	at := epoch.Add(time.Second)
	checkActions(t, pulse(s, at, false, false), killOf(0))
	checkActions(t, s.step(event{kind: killed, index: 0}, at))
	checkActions(t, pulse(s, at.Add(time.Second), false, false), killOf(0))
}

func TestHubCloseKeepsTheSessionAndOpenHubRestartsOnlyTheHub(t *testing.T) {
	s := NewSession([]Policy{CorePolicy(1), ConsumerPolicy(1)}, 3*time.Second, epoch)
	checkActions(t, pulse(s, epoch, false, false), spawnOf(0), spawnOf(1))
	start(s, 0, epoch)
	start(s, 1, epoch)
	checkActions(t, s.step(event{kind: detached, index: 1}, epoch))
	if s.stopping || s.children[0].state != alive || s.children[1].state != reaped {
		t.Fatal("cerrar el Hub tocó la sesión")
	}
	checkActions(t, s.step(event{kind: openHub, index: 1}, epoch), spawnOf(1))
	if s.children[0].state != alive {
		t.Fatal("abrir el Hub tocó el núcleo")
	}
}

// El presupuesto de un opcional no vuelve a cero a los 30 s y, agotado, no
// para nada; tampoco lo hace salir bien.
func TestAnOptionalChildNeverStopsTheSession(t *testing.T) {
	s := NewSession([]Policy{CorePolicy(0), OptionalPolicy(2)}, 3*time.Second, epoch)
	pulse(s, epoch, false, false)
	start(s, 0, epoch)
	now := epoch
	for attempt := range 2 {
		start(s, 1, now)
		now = now.Add(time.Minute)
		delay := 250 * time.Millisecond << attempt
		checkActions(t, exit(s, 1, false, now), action{backoff, 1, delay})
		now = now.Add(delay)
		checkActions(t, pulse(s, now, false, false), spawnOf(1))
	}
	start(s, 1, now)
	checkActions(t, exit(s, 1, false, now.Add(time.Minute)), action{kind: giveUp, index: 1})
	checkActions(t, pulse(s, now.Add(time.Hour), false, false))
	if s.stopping {
		t.Fatal("el opcional paró la sesión")
	}
	s = NewSession([]Policy{OptionalPolicy(2)}, time.Second, epoch)
	pulse(s, epoch, false, false)
	start(s, 0, epoch)
	checkActions(t, exit(s, 0, true, epoch))
	checkActions(t, pulse(s, epoch.Add(time.Hour), false, false))
	if s.stopping {
		t.Fatal("salir bien paró la sesión")
	}
}

// Ni el arranque fallido ni la muerte al arrancar por un archivo retenido gastan
// reinicios, durante dos minutos; después cuentan como cualquier fallo.
func TestAHeldFileIsAwaitedForTwoMinutes(t *testing.T) {
	for _, kind := range []eventKind{spawnFailed, exited} {
		s := NewSession([]Policy{CorePolicy(2)}, time.Second, epoch)
		now := epoch
		for !s.stopping && now.Sub(epoch) < 5*time.Minute {
			for _, a := range pulse(s, now, false, false) {
				if a.kind != spawn {
					continue
				}
				if kind == exited {
					start(s, 0, now)
				}
				s.step(event{kind: kind, index: 0, held: true}, now)
			}
			now = now.Add(50 * time.Millisecond)
		}
		if waited := now.Sub(epoch); waited < heldWait || waited > heldWait+10*time.Second {
			t.Fatalf("tipo %d: se rindió a los %v", kind, waited)
		}
	}
}

// Otra retención tras una ejecución estable tiene sus dos minutos enteros.
func TestALaterHoldGetsItsOwnWait(t *testing.T) {
	s := NewSession([]Policy{CorePolicy(1)}, time.Second, epoch)
	later := epoch.Add(time.Hour)
	pulse(s, epoch, false, false)
	start(s, 0, epoch)
	s.step(event{kind: exited, index: 0, held: true}, epoch)
	pulse(s, epoch.Add(heldRetry), false, false)
	start(s, 0, epoch.Add(heldRetry))
	exit(s, 0, false, later)
	pulse(s, later.Add(time.Second), false, false)
	start(s, 0, later.Add(time.Second))
	s.step(event{kind: exited, index: 0, held: true}, later.Add(time.Second))
	if s.stopping {
		t.Fatal("la segunda retención no tuvo su espera")
	}
}

// El Engineer que termina solo no se lleva la grabación por delante.
func TestAnEngineerThatEndsByItselfDoesNotStopTheSession(t *testing.T) {
	s := running(t, 3*time.Second)
	exit(s, 2, true, epoch)
	if s.stopping || s.children[2].state != reaped {
		t.Fatal(s.stopping, s.children[2].state)
	}
}

// crashLoop deja que el hijo i caiga nada más arrancar durante d y devuelve sus
// esperas.
func crashLoop(s *Session, i int, d time.Duration) (delays []time.Duration) {
	for now := epoch; now.Sub(epoch) < d && !s.stopping; now = now.Add(50 * time.Millisecond) {
		for _, a := range pulse(s, now, true, false) {
			if a.kind != spawn {
				continue
			}
			start(s, a.index, now)
			if a.index == i {
				for _, b := range exit(s, i, false, now) {
					if b.kind == backoff {
						delays = append(delays, b.delay)
					}
				}
			}
		}
	}
	return delays
}

func TestOverlaysThatKeepCrashingAreRetriedEveryThirtySeconds(t *testing.T) {
	s := NewSession([]Policy{CorePolicy(5), ConsumerPolicy(5)}, time.Second, epoch)
	delays := crashLoop(s, 1, 10*time.Minute)
	if s.stopping || len(delays) < 20 || delays[len(delays)-1] != persistentDelay {
		t.Fatal(s.stopping, delays)
	}
	if !slices.IsSorted(delays) {
		t.Fatal("la espera no crece", delays)
	}
}

func TestAHubThatKeepsCrashingIsLeftUntilTheUserReopens(t *testing.T) {
	s := NewSession([]Policy{CorePolicy(5), HubPolicy(2)}, time.Second, epoch)
	if delays := crashLoop(s, 1, time.Minute); s.stopping || len(delays) != 2 || s.children[1].state != reaped {
		t.Fatal(s.stopping, delays, s.children[1].state)
	}
	checkActions(t, s.step(event{kind: openHub, index: 1}, epoch.Add(time.Hour)), spawnOf(1))
}

func TestAnUnconfirmedVersionClosesWhenItsHubOrOverlaysKeepCrashing(t *testing.T) {
	for _, policy := range []Policy{ConsumerPolicy(2), HubPolicy(2)} {
		s := NewSession([]Policy{CorePolicy(2), Essential(policy)}, time.Second, epoch)
		crashLoop(s, 1, time.Minute)
		if !s.stopping || s.reason != Exhausted {
			t.Fatal("el instalador no llegaría a rechazar la versión")
		}
	}
}
