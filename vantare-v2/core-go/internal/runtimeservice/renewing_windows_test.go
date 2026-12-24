package runtimeservice

import "testing"

// Entrar en pista no corta una renovación en vuelo, salvo que se eternice.
func TestEnteringTheTrackWaitsForARenewalInFlight(t *testing.T) {
	h := newHarness(t)
	h.helper.block = make(chan struct{})
	h.setInflight(h.helper)
	h.setRenewing(h.clock)
	h.mu.Lock()
	if h.finishForGame() || h.helper.cancelled != 0 {
		t.Fatal("canceló una renovación en vuelo")
	}
	h.clock = h.clock.Add(renewalGrace)
	done := make(chan bool)
	go func() { done <- h.finishForGame() }()
	<-h.helper.block // pasado el plazo, se cancela
	h.mu.Unlock()
	if !<-done {
		t.Fatal("no cerró")
	}
}
