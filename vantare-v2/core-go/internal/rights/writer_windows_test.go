package rights

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/ipc"
	"vantare/core/internal/license"
	"vantare/core/internal/services"
)

// wire es un cliente en memoria para dispatch.
type wire struct{ in, out bytes.Buffer }

func (w *wire) Read(p []byte) (int, error)  { return w.in.Read(p) }
func (w *wire) Write(p []byte) (int, error) { return w.out.Write(p) }

func ask(t *testing.T, h *Host, command, credential string) ipc.ControlResponse {
	t.Helper()
	c := &wire{}
	must(t, ipc.ControlWrite(&c.in, request(t, ipc.ControlVersion, 1, string(h.nonce), command, credential)))
	if _, err := h.dispatch(c, true); err != nil {
		t.Fatal(err)
	}
	response, err := ipc.ControlRead[ipc.ControlResponse](&c.out)
	must(t, err)
	return response
}

// stalledHost es un anfitrión de pago cuyo disco se queda parado hasta release.
func stalledHost(t *testing.T) (h *Host, renewed string, release func()) {
	t.Helper()
	h = paidHost(t)
	h.nonce = []byte("n")
	h.owner.disk, h.owner.state = newWriter(), &h.stateMu
	stall := make(chan struct{})
	h.owner.disk.do(func() error { <-stall; return nil })
	var once bool
	release = func() {
		if !once {
			once = true
			close(stall)
		}
	}
	t.Cleanup(release)
	now := time.Now().Unix()
	text, keys := ownerKeys(t, now+86400, now-5)
	v, err := PublicKeys(keys)
	must(t, err)
	h.owner.verifier = v
	return h, text, release
}

func promptly(t *testing.T, what string, run func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); run() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal(what, "espera al disco")
	}
}

func TestPublishingDoesNotWaitForTheDisk(t *testing.T) {
	h, _, release := stalledHost(t)
	step := func(tick time.Duration) (kind string) {
		promptly(t, "el avance", func() {
			h.stateMu.Lock()
			defer h.stateMu.Unlock()
			_ = h.advance(tick, true)
			kind = h.policy.State.Kind
		})
		return kind
	}
	start := time.Since(h.start)
	for _, after := range []time.Duration{0, 7 * time.Second, persistLag} {
		before := h.policy.Revision
		if kind := step(start + after); kind != ipc.AccessStateActive || h.policy.Revision == before {
			t.Fatal(after, kind)
		}
	}
	// Fuera de pista, el margen; pasado, se deniega.
	for _, after := range []time.Duration{persistLag + time.Second, storeMargin} {
		if kind := step(start + after); kind != ipc.AccessStateActive {
			t.Fatal(after, kind)
		}
	}
	if kind := step(start + storeMargin + time.Second); kind != ipc.AccessStateUnavailable {
		t.Fatal(kind)
	}
	release()
	for end := time.Now().Add(5 * time.Second); step(start+storeMargin+2*time.Second) != ipc.AccessStateActive; {
		if time.Now().After(end) {
			t.Fatal("no se recupera", h.policy.State)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// waiting espera a que la orden haya encolado su escritura tras la atascada.
func waiting(t *testing.T, w *writer) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		w.mu.Lock()
		queued := w.running != nil && len(w.queue) > 0
		w.mu.Unlock()
		if queued {
			return
		}
		if time.Now().After(end) {
			t.Fatal("la orden no llegó al disco")
		}
	}
}

func TestAnInstallWaitingForTheDiskDoesNotStopReaders(t *testing.T) {
	h, renewed, release := stalledHost(t)
	installed := make(chan ipc.ControlResponse, 1)
	go func() { installed <- ask(t, h, ipc.ControlCommandInstall, renewed) }()
	waiting(t, h.owner.disk)
	promptly(t, "la lectura", func() {
		if p := ask(t, h, ipc.ControlCommandRead, "").Policy; p.State.Kind != ipc.AccessStateActive {
			t.Error(p.State)
		}
	})
	select {
	case r := <-installed:
		t.Fatal("respondió antes de estar en disco", r.Policy.State)
	default:
	}
	release()
	if r := <-installed; r.Error != nil || r.Policy.State.Kind != ipc.AccessStateActive {
		t.Fatal(r.Policy.State, r.Error)
	}
}

// La revocación se ve antes de estar escrita y se responde después.
func TestARevocationIsVisibleWhileTheDiskIsStalled(t *testing.T) {
	h, _, release := stalledHost(t)
	revoked := make(chan ipc.ControlResponse, 1)
	go func() { revoked <- ask(t, h, ipc.ControlCommandInvalidate, "") }()
	waiting(t, h.owner.disk)
	promptly(t, "la lectura", func() {
		if p := ask(t, h, ipc.ControlCommandRead, "").Policy; p.State.Kind != ipc.AccessStateRevoked {
			t.Error(p.State)
		}
	})
	select {
	case <-revoked:
		t.Fatal("respondió antes de estar en disco")
	default:
	}
	release()
	if r := <-revoked; r.Error != nil || r.Policy.State.Kind != ipc.AccessStateRevoked {
		t.Fatal(r.Policy.State, r.Error)
	}
	read, err := h.owner.store.ReadWith("binding", func([]byte) error { return nil })
	if err != nil || read != license.Missing {
		t.Fatal(read, err)
	}
}

// Una sola cola: las marcas seguidas se funden, ninguna adelanta ni es
// adelantada por la escritura de una orden y el cierre las termina todas.
func TestTheWriterKeepsTheOrderAndDrainsOnClose(t *testing.T) {
	w := newWriter()
	stall := make(chan struct{})
	w.do(func() error { <-stall; return nil })
	var order []string
	write := func(name string, err error) func() error {
		return func() error { order = append(order, name); return err }
	}
	must(t, w.mark(0, write("vieja", nil)))
	must(t, w.mark(0, write("marca", nil)))
	done := w.do(write("orden", nil))
	must(t, w.mark(0, write("última", services.ErrStorage)))
	close(stall)
	must(t, <-done)
	w.close()
	if got := strings.Join(order, " "); got != "marca orden última" {
		t.Fatal(got)
	}
	// El fallo de la última marca se arrastra hasta que otra llegue a disco.
	if w.failed != services.ErrStorage {
		t.Fatal(w.failed)
	}
}
