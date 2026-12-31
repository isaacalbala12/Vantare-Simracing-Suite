package hubhost

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/transport"
)

type fakeCore struct {
	status    module.CoreStatus
	source    bool
	sent      []uint32
	cancelled []uint32
	replies   []fakeReply
	refuse    error
}

type fakeReply struct {
	id    uint32
	reply any
	err   error
}

func (c *fakeCore) Status(time.Time) module.CoreStatus { return c.status }
func (c *fakeCore) SourceConnected(time.Time) bool     { return c.source }
func (c *fakeCore) Policy() any                        { return nil }
func (c *fakeCore) AccountObservation() any            { return nil }
func (c *fakeCore) Cancel(id uint32)                   { c.cancelled = append(c.cancelled, id) }
func (c *fakeCore) Request(id uint32, _ any, _ time.Time) error {
	if c.refuse == nil {
		c.sent = append(c.sent, id)
	}
	return c.refuse
}
func (c *fakeCore) Continue(id uint32, command any, at time.Time) error {
	return c.Request(id, command, at)
}
func (c *fakeCore) Background(id uint32, command any) error {
	return c.Request(id, command, time.Time{})
}
func (c *fakeCore) Reply(time.Time) (uint32, any, error, bool) {
	if len(c.replies) == 0 {
		return 0, nil, nil, false
	}
	r := c.replies[0]
	c.replies = c.replies[1:]
	return r.id, r.reply, r.err, true
}

// remoteModule pide algo a los servicios; con "slow" encadena y tiene plazo.
type remoteModule struct{}

func (remoteModule) Methods() []string { return []string{"fast", "slow"} }
func (remoteModule) Topics() []string  { return nil }
func (remoteModule) Request(_ module.Host, _ uint32, method string, _ json.RawMessage) (any, error) {
	done := func(_ module.Host, reply any, err error) (any, error) { return reply, err }
	remote := &module.Remote{Done: done}
	if method == "slow" {
		remote.Deferred = true
		remote.Done = func(_ module.Host, reply any, err error) (any, error) {
			if reply == "next" {
				return &module.Remote{Done: done}, nil
			}
			return reply, err
		}
	}
	return remote, nil
}

type rig struct {
	t    *testing.T
	core *fakeCore
	s    *Session
	out  bytes.Buffer
	now  time.Time
	eof  bool
}

func newRig(t *testing.T, controlled bool) *rig {
	r := &rig{t: t, now: time.Now()}
	r.core = &fakeCore{status: module.CoreStatus{Rights: module.Connected, Services: module.Connected}}
	s, err := NewSession(Options{Core: r.core, Out: &r.out, Controlled: controlled,
		Modules: []module.Module{remoteModule{}, transport.Module{}}})
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return r.now }
	t.Cleanup(s.Close)
	r.s = s
	r.send(`{"kind":"hello","version":74}`)
	return r
}

func (r *rig) send(message string) bool {
	r.t.Helper()
	more, err := r.s.Receive([]byte(message))
	if err != nil {
		r.t.Fatal(err)
	}
	return more
}

func (r *rig) tick() bool {
	r.t.Helper()
	alive, err := r.s.Tick(r.now, func() bool { return r.eof })
	if err != nil {
		r.t.Fatal(err)
	}
	return alive
}

func (r *rig) take() (messages []string) {
	var reader Reader
	for r.out.Len() > 0 || len(reader.pending) > 0 {
		m, err := reader.take()
		if err != nil {
			r.t.Fatal(err)
		}
		if m != nil {
			messages = append(messages, string(m))
			continue
		}
		reader.pending = append(reader.pending, r.out.Next(r.out.Len())...)
	}
	return messages
}

func (r *rig) expect(want ...string) {
	r.t.Helper()
	got := r.take()
	if len(got) != len(want) {
		r.t.Fatalf("got %q, want %q", got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			r.t.Errorf("got %s, want %s", got[i], want[i])
		}
	}
}

func (r *rig) request(id string, method string) {
	r.send(`{"kind":"request","id":` + id + `,"request":{"method":"` + method + `"}}`)
}

func TestCloseCodes(t *testing.T) {
	for name, c := range map[string]struct {
		source, live, session, accept bool
		code                          uint8
	}{
		"ventana sin juego": {accept: true, code: 0},
		"ventana con juego": {source: true, accept: true, code: 11},
		"ventana en pista":  {live: true, session: true, accept: true, code: 11},
		// Aún sin fotos: el Hub se suelta, no se lleva los overlays.
		"ventana en garaje": {session: true, accept: true, code: 11},
	} {
		r := newRig(t, false)
		r.core.source, r.core.status.Live, r.core.status.Session = c.source, c.live, c.session
		r.tick()
		r.take()
		r.request("1", "window.close")
		r.expect(`{"kind":"closeRequested","reason":"window"}`)
		if r.send(`{"kind":"closeAnswer","allow":true}`) {
			t.Fatal(name, "still serving")
		}
		r.s.SettleClose(r.now)
		if r.s.ExitCode() != c.code {
			t.Errorf("%s: %d", name, r.s.ExitCode())
		}
	}
}

// En el garaje el Hub sigue; al salir a rodar se cierra solo.
func TestTheHubStaysInTheGarageAndLeavesOnTrack(t *testing.T) {
	r := newRig(t, false)
	r.tick()
	r.core.status.Session = true
	r.now = r.now.Add(time.Second)
	r.tick()
	r.expect()
	r.core.status.Live = true
	r.now = r.now.Add(time.Second)
	r.tick()
	r.expect(`{"kind":"closeRequested","reason":"live"}`)
}

// Una segunda X llega a la interfaz: es ella la que decide no esperar más.
func TestASecondWindowCloseReachesTheInterface(t *testing.T) {
	r := newRig(t, false)
	r.tick()
	r.take()
	r.request("1", "window.close")
	r.expect(`{"kind":"closeRequested","reason":"window"}`)
	r.request("2", "window.close")
	r.expect(`{"kind":"closeRequested","reason":"window"}`)
}

func TestLiveAndOwnerEOFOutrankTheWindow(t *testing.T) {
	r := newRig(t, true)
	r.tick()
	r.request("1", "window.close")
	r.take()
	r.core.status.Live = true
	r.now = r.now.Add(time.Second)
	r.tick()
	r.expect(`{"kind":"closeRequested","reason":"live"}`)
	if r.s.ExitCode() != 11 || !r.send(`{"kind":"closeAnswer","allow":false}`) || r.s.ExitCode() != 11 {
		t.Fatal("a forced close is not refused")
	}
	// El dueño suelta el control: salida normal, sin otro aviso.
	r.eof = true
	if !r.tick() {
		t.Fatal("two seconds left")
	}
	r.expect()
	if r.s.ExitCode() != 0 {
		t.Fatal(r.s.ExitCode())
	}
	r.now = r.now.Add(2*time.Second + time.Millisecond)
	if r.tick() {
		t.Fatal("the grace is over")
	}
}

func TestRefusedWindowCloseIsForgotten(t *testing.T) {
	r := newRig(t, false)
	r.core.source = true
	r.tick()
	r.request("1", "window.close")
	r.send(`{"kind":"closeAnswer","allow":false}`)
	r.s.SettleClose(r.now)
	if r.s.ExitCode() != 0 || r.s.closing != "" {
		t.Fatal(r.s.ExitCode())
	}
}

func TestOneOperationPerKindAndTheReplyRetiresIt(t *testing.T) {
	r := newRig(t, false)
	r.tick()
	r.take()
	r.request("1", "fast")
	r.request("2", "fast")
	r.expect(`{"kind":"failure","id":2,"error":{"kind":"busy"}}`)
	r.core.replies = []fakeReply{{id: 1, reply: map[string]int{"n": 1}}}
	r.tick()
	r.expect(`{"kind":"response","id":1,"result":{"method":"fast","n":1}}`)
	r.core.refuse = module.ErrCoreUnavailable
	r.request("3", "fast")
	r.expect(`{"kind":"failure","id":3,"error":{"kind":"coreUnavailable"}}`)
}

func TestADeferredRequestExpiresOnceAndStaysReserved(t *testing.T) {
	for name, lose := range map[string]func(*rig){
		"plazo":     func(r *rig) { r.now = r.now.Add(45 * time.Second) },
		"servicios": func(r *rig) { r.core.status.Services = module.Unavailable },
	} {
		r := newRig(t, false)
		r.tick()
		r.take()
		r.request("7", "slow")
		r.core.replies = []fakeReply{{id: 7, reply: "next"}}
		r.tick()
		r.expect()
		if len(r.core.sent) != 2 {
			t.Fatal(name, r.core.sent)
		}
		lose(r)
		r.tick()
		r.expect(`{"kind":"failure","id":7,"error":{"kind":"coreUnavailable"}}`)
		if len(r.core.cancelled) != 1 {
			t.Fatal(name, "not cancelled")
		}
		r.request("7", "slow")
		r.expect(`{"kind":"failure","id":7,"error":{"kind":"busy"}}`)
		r.core.replies = []fakeReply{{id: 7, reply: map[string]int{}}}
		r.tick()
		r.expect()
		r.request("7", "slow")
		if len(r.core.sent) != 3 {
			t.Fatal(name, "not released", r.core.sent)
		}
	}
}

func TestTheSessionRefusesWhatItDoesNotKnow(t *testing.T) {
	for _, message := range []string{
		`{"kind":"ready","extra":true}`,
		`{"kind":"request","id":1,"request":{"method":"arbitrary"}}`,
		`{"kind":"request","id":1,"request":{"method":"core.get","extra":true}}`,
		`{"kind":"request","id":1,"id":2,"request":{"method":"core.get"}}`,
		`{"kind":"request","id":1,"request":{"method":"core.get","method":"core.get"}}`,
		`{"kind":"ready","kind":"ready"}`,
		`{"kind":"subscribe","topic":"core","topic":"core"}`,
		`{"kind":"subscribe","topic":"nope"}`,
		`{"kind":"nope"}`,
		`{"kind":"hello","version":1,"extra":true}`,
	} {
		r := newRig(t, false)
		if _, err := r.s.Receive([]byte(message)); err == nil {
			t.Error(message)
		}
	}
	var out bytes.Buffer
	s, _ := NewSession(Options{Core: &fakeCore{}, Out: &out})
	if _, err := s.Receive([]byte(`{"kind":"ready"}`)); err == nil {
		t.Error("before hello")
	}
	if _, err := s.Receive([]byte(`{"kind":"hello","version":73}`)); err == nil || !bytes.Contains(out.Bytes(), []byte(`"expected":74,"found":73`)) {
		t.Error("version", out.String())
	}
}

func TestClosingIsPendingUntilTheUIAnswers(t *testing.T) {
	r := newRig(t, false)
	r.tick()
	if r.s.Closing() {
		t.Fatal("nothing pending")
	}
	r.request("1", "window.close")
	if !r.s.Closing() {
		t.Fatal("pending")
	}
	r.send(`{"kind":"closeAnswer","allow":false}`)
	if r.s.Closing() {
		t.Fatal("refused")
	}
}

func TestEachScreenNotesItsFailuresInItsSection(t *testing.T) {
	for method, section := range map[string]string{
		"account.get": "services", "report.send": "services", "draft.load": "services", "mail.get": "services",
		"diagnostics.copy": "privacy", "window.minimize": "", "studio.get": "",
	} {
		var out bytes.Buffer
		s, err := NewSession(Options{Core: &fakeCore{}, Out: &out})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Reply(1, method, nil, module.ErrUnsupported); err != nil {
			t.Fatal(err)
		}
		events := s.Observed().Events
		if (section == "") != (len(events) == 0) || section != "" && events[0].Section != section {
			t.Error(method, events)
		}
	}
}

// Rust cierra la sesión (frame.rs); aquí se rechaza esa petición y la sesión
// sigue. Nada se cambia por «�» ni llega al núcleo.
func TestBrokenTextRejectsOnlyThatRequest(t *testing.T) {
	deep := func(n int) string { return strings.Repeat("[", n) + strings.Repeat("]", n) }
	for name, message := range map[string]string{
		"media pareja": `{"kind":"request","id":7,"request":{"method":"fast","x":"\ud83c"}}`,
		"en una clave": `{"kind":"request","id":7,"request":{"method":"fast","\udf00":1}}`,
		"utf-8 roto":   "{\"kind\":\"request\",\"id\":7,\"request\":{\"method\":\"fast\",\"x\":\"\xff\"}}",
	} {
		r := newRig(t, false)
		if more, err := r.s.Receive([]byte(message)); err != nil || !more {
			t.Fatal(name, "cierra la sesión", err)
		}
		if got := r.take(); len(got) != 1 || !strings.Contains(got[0], `"kind":"failure","id":7`) ||
			!strings.Contains(got[0], "rejected") {
			t.Error(name, got)
		}
		if len(r.core.sent) != 0 {
			t.Error(name, "reached the core")
		}
	}
	// Sin id no hay a quién contestar, y el exceso de anidamiento no lo escribe
	// ninguna pantalla: se cierra como siempre.
	for name, message := range map[string]string{
		"sin id":       `{"kind":"subscribe","topic":"\ud83c"}`,
		"128 anidados": `{"kind":"request","id":1,"request":{"method":"fast","x":` + deep(126) + `}}`,
	} {
		r := newRig(t, false)
		if _, err := r.s.Receive([]byte(message)); err == nil || len(r.core.sent) != 0 {
			t.Error(name, "accepted")
		}
	}
	r := newRig(t, false)
	r.send(`{"kind":"request","id":1,"request":{"method":"fast","x":` + deep(125) + `}}`)
}

// Al pedir el cierre se contesta lo que ya no llegará, antes de closeRequested; y
// la X recalcula su código al resolverse: el juego puede haberse ido (#2935).
func TestAClosingRequestAnswersWhatWaitsAndTheWindowIsSettledLater(t *testing.T) {
	r := newRig(t, false)
	r.core.source = true
	r.send(`{"kind":"request","id":1,"request":{"method":"slow"}}`)
	r.take()
	if err := r.s.RequestClose(module.CloseWindow); err != nil {
		t.Fatal(err)
	}
	got := r.take()
	if len(got) != 2 || !strings.Contains(got[0], `"kind":"failure","id":1`) || !strings.Contains(got[1], "closeRequested") {
		t.Fatal(got)
	}
	if r.s.ExitCode() != exitDetach {
		t.Fatal(r.s.ExitCode())
	}
	r.core.source = false
	r.s.SettleClose(r.now)
	if r.s.ExitCode() != 0 {
		t.Fatal(r.s.ExitCode())
	}
}
