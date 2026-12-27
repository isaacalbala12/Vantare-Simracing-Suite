package supervisor

import (
	"testing"
	"time"

	"vantare/core/internal/ipc"
)

// El PC va cargado al abrir LMU y la primera pregunta de cuenta no llega a tiempo.
func TestRevision2TheLMUProfileStartsWhenTheFirstReadTimesOut(t *testing.T) {
	f, open := lmuFixture(t)
	good := f.r.observe
	f.see(open, false)
	f.r.observe = timedOut
	f.see(open, true)
	f.r.observe = good
	for range 30 { // un minuto de sondeos con todo ya bien
		f.r.watchLMU()
	}
	if len(f.starts) != 1 {
		t.Errorf("LMU abierto un minuto y el perfil elegido no arrancó (cadenas %d)", len(f.starts))
	}
}

// El antivirus retiene un ejecutable 10 s al arrancar.
func TestRevision2AnExecutableHeldTenSecondsDoesNotCloseVantare(t *testing.T) {
	s := NewSession([]Policy{CorePolicy(5), ConsumerPolicy(5)}, 3*time.Second, epoch)
	start := func(now time.Time, actions []action) {
		for _, a := range actions {
			if a.kind != spawn {
				continue
			}
			kind := started
			if a.index == 1 && now.Sub(epoch) < 10*time.Second {
				kind = spawnFailed
			}
			s.step(event{kind: kind, index: a.index}, now)
		}
	}
	for now := epoch; now.Sub(epoch) < 15*time.Second; now = now.Add(50 * time.Millisecond) {
		start(now, pulse(s, now, false, false))
		if s.stopping {
			t.Fatalf("Vantare entero se cierra a los %v (motivo %d)", now.Sub(epoch), s.reason)
		}
	}
}

// Un módulo opcional que no logra arrancar no debe cerrar la grabación y los overlays.
func TestRevision2AFailingEngineerDoesNotCloseVantare(t *testing.T) {
	s := NewSession([]Policy{CorePolicy(5), ConsumerPolicy(5), PermittedPolicy(5)}, 3*time.Second, epoch)
	for now := epoch; now.Sub(epoch) < 30*time.Second; now = now.Add(50 * time.Millisecond) {
		for _, a := range pulse(s, now, true, false) {
			if a.kind == spawn {
				s.step(event{kind: started, index: a.index}, now)
				if a.index == 2 {
					exit(s, 2, false, now)
				}
			}
		}
		if s.stopping {
			t.Fatalf("Vantare entero se cierra a los %v", now.Sub(epoch))
		}
	}
	_ = ipc.AccessStateActive
}
