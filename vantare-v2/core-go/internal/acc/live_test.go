package acc

// En vivo con páginas simuladas y un servidor UDP propio en loopback: nunca abre
// ACC ni lee su configuración real.

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/adapter"
	"vantare/core/internal/domain"
)

const ms = time.Millisecond

// fakeGame imita a Windows: la memoria de un juego cerrado sigue viva mientras
// quede un handle abierto.
type fakeGame struct {
	running        bool
	pages          [3][]byte
	handles, opens int
}

type fakePage struct {
	game   *fakeGame
	bytes  []byte
	closed bool
}

func (p *fakePage) stable(bool) ([]byte, error) { return slices.Clone(p.bytes), nil }
func (p *fakePage) Close() error                { p.closed = true; p.game.handles--; return nil }

func (g *fakeGame) open(kind int) (pageSource, error) {
	g.opens++
	if !g.running && g.handles == 0 {
		return nil, errors.New("no existe")
	}
	g.handles++
	return &fakePage{game: g, bytes: g.pages[kind]}, nil
}

// start abre una sesión nueva del juego.
func (g *fakeGame) start() {
	g.running = true
	static := make([]byte, 820)
	putWide(static, 0, "1.9")
	putWide(static, 30, "1.10")
	putWide(static, 134, "monza")
	putWide(static, 200, "Ana")
	putWide(static, 266, "Prueba")
	g.pages = [3][]byte{make([]byte, 800), make([]byte, 1588), static}
	g.tick(1)
}

// tick escribe en las mismas páginas, como el juego.
func (g *fakeGame) tick(packet int32) {
	p, graphics := g.pages[pagePhysics], g.pages[pageGraphics]
	putI(p, 0, packet)
	putF(p, 4, 0.75)
	putI(graphics, 0, packet)
	putI(graphics, 4, 2)
	putI(graphics, 1216, 3)
}

type server struct {
	t    *testing.T
	conn *net.UDPConn
	peer *net.UDPAddr
}

func newServer(t *testing.T) (*server, string) {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	path := filepath.Join(t.TempDir(), "broadcasting.json")
	text := fmt.Sprintf(`{"updListenerPort":%d,"connectionPassword":"de-prueba"}`, conn.LocalAddr().(*net.UDPAddr).Port)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return &server{t: t, conn: conn}, path
}

// expect lee el siguiente datagrama del adaptador y comprueba su tipo. Las
// repeticiones de las peticiones de lista y pista se saltan.
func (s *server) expect(kind byte) []byte {
	s.t.Helper()
	buffer := make([]byte, 512)
	_ = s.conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, peer, err := s.conn.ReadFromUDP(buffer)
	for err == nil && n > 0 && buffer[0] != kind && (buffer[0] == 10 || buffer[0] == 11) {
		n, peer, err = s.conn.ReadFromUDP(buffer)
	}
	if err != nil || n == 0 || buffer[0] != kind {
		s.t.Fatalf("se esperaba el mensaje %d: %v %v", kind, buffer[:n], err)
	}
	s.peer = peer
	return buffer[:n]
}

func (s *server) silent() {
	s.t.Helper()
	_ = s.conn.SetReadDeadline(time.Now().Add(100 * ms))
	buffer := make([]byte, 512)
	if n, _, err := s.conn.ReadFromUDP(buffer); err == nil {
		s.t.Fatalf("no se esperaba nada: %v", buffer[:n])
	}
}

// send manda y espera a que el adaptador lo tenga en su cola.
func (s *server) send(a *Acc, datagrams ...[]byte) {
	s.t.Helper()
	want := len(a.socket.received) + len(datagrams)
	for _, d := range datagrams {
		if _, err := s.conn.WriteToUDP(d, s.peer); err != nil {
			s.t.Fatal(err)
		}
	}
	for deadline := time.Now().Add(2 * time.Second); len(a.socket.received) < want; time.Sleep(ms) {
		if time.Now().After(deadline) {
			s.t.Fatal("el datagrama no llegó")
		}
	}
}

func ack(id int32, ok int) []byte {
	m := message{1}
	m.i32(id)
	m.u8(ok)
	m.u8(0)
	m.text("")
	return m
}

func listOf(connection int32, indices ...int) []byte {
	m := message{4}
	m.i32(connection)
	m.u16(len(indices))
	for _, i := range indices {
		m.u16(i)
	}
	return m
}

func entryOf(index int, name string) []byte {
	m := message{6}
	m.u16(index)
	m.u8(0)
	m.text("Equipo")
	m.i32(7)
	m.u8(0)
	m.u8(0)
	m.u16(0)
	m.u8(1)
	m.text(name)
	m.text("Prueba")
	m.text("PRU")
	m.u8(0)
	m.u16(0)
	return m
}

func carAt(index int) []byte {
	g := &generator{r: newRand()}
	m := message{3}
	m.u16(index)
	m.u16(0)
	m.u8(1)
	m.u8(3)
	m.f32(1)
	m.f32(2)
	m.f32(0)
	m.u8(1)
	m.u16(0)
	m.u16(index + 1)
	m.u16(1)
	m.u16(0)
	m.f32(0.5)
	m.u16(2)
	m.i32(0)
	for range 3 {
		g.lap(&m, 90_000, 0)
	}
	return m
}

func live(t *testing.T, game *fakeGame, config string) *Acc {
	t.Helper()
	a := newLive(game.open, func() (string, error) { return config, nil })
	t.Cleanup(func() { _ = a.Close() })
	return a
}

func poll(t *testing.T, a *Acc, now time.Duration) (domain.Observation, bool) {
	t.Helper()
	o, ok, err := a.Poll(now)
	if err != nil {
		t.Fatalf("%v: %v", now, err)
	}
	return o, ok
}

func throttle(o domain.Observation) domain.Quality[float64] { return o.State.Player.Telemetry.Throttle }

func carOf(t *testing.T, o domain.Observation, id domain.CarID) domain.Car {
	t.Helper()
	i := slices.IndexFunc(o.State.Cars, func(c domain.Car) bool { return c.ID == id })
	if i < 0 {
		t.Fatalf("sin el coche %d: %+v", id, o.State.Cars)
	}
	return o.State.Cars[i]
}

func TestClosedGameIsDisconnectedWithoutFastPolling(t *testing.T) {
	game := &fakeGame{}
	s, config := newServer(t)
	a := live(t, game, config)
	for now := time.Duration(0); now < 3*time.Second; now += 16 * ms {
		if _, ok, err := a.Poll(now); ok || !errors.Is(err, adapter.ErrDisconnected) {
			t.Fatalf("%v: %v %v", now, ok, err)
		}
	}
	// Tres intentos de tres páginas en tres segundos.
	if game.opens != 9 {
		t.Fatalf("%d aperturas", game.opens)
	}
	if next, ok := a.NextPoll(); !ok || next < 3*time.Second || next > 4*time.Second {
		t.Fatalf("siguiente sondeo %v", next)
	}
	s.silent() // sin juego no se registra en el broadcasting
}

func TestBroadcastingOffStillReadsThePlayerAndCanBeTurnedOn(t *testing.T) {
	game := &fakeGame{}
	game.start()
	s, path := newServer(t)
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	a := live(t, game, path)
	o, ok := poll(t, a, 0)
	if !ok || throttle(o) != domain.Reliable(0.75) || len(o.State.Cars) != 1 || o.State.Cars[0].Driver.Name != "Ana Prueba" {
		t.Fatalf("%v %+v", ok, o.State)
	}
	if a.socket != nil || o.Origin.Source != (domain.Source{Simulator: "acc", Kind: domain.SourceKindLive}) {
		t.Fatalf("socket %v, origen %+v", a.socket, o.Origin.Source)
	}
	if err := os.WriteFile(path, text, 0o600); err != nil {
		t.Fatal(err)
	}
	// La configuración se relee como mucho una vez por segundo.
	game.tick(2)
	poll(t, a, 500*ms)
	s.silent()
	game.tick(3)
	poll(t, a, retryInterval)
	s.expect(1)
}

// connect deja registrado, con la lista y la entrada del coche 5.
func connect(t *testing.T, a *Acc, s *server) {
	t.Helper()
	poll(t, a, 0)
	if m := s.expect(1); !bytes.Contains(m, []byte("de-prueba")) || !bytes.Equal(m[len(m)-2:], []byte{0, 0}) {
		t.Fatalf("registro %v", m)
	}
	s.send(a, ack(42, 1))
	poll(t, a, 5*ms)
	s.expect(10)
	s.expect(11)
	s.send(a, listOf(42, 3, 5), entryOf(5, "Rival"), carAt(5))
}

func TestBroadcastingRegistersRequestsAndReconnects(t *testing.T) {
	game := &fakeGame{}
	game.start()
	s, config := newServer(t)
	a := live(t, game, config)
	connect(t, a, s)
	o, ok := poll(t, a, 10*ms)
	rival := carOf(t, o, 5)
	if !ok || rival.Driver.Name != "Rival Prueba" || rival.Number != "7" || rival.Position != domain.Reliable(uint32(6)) {
		t.Fatalf("%v %+v", ok, rival)
	}
	// UDP parado con la memoria viva: los rivales caducan y el jugador no.
	packet := int32(1)
	var last domain.Observation
	for now := 400 * ms; now <= 1600*ms; now += 400 * ms {
		packet++
		game.tick(packet)
		last, _ = poll(t, a, now)
	}
	if carOf(t, last, 5).Position != domain.Stale(uint32(6)) || throttle(last) != domain.Reliable(0.75) ||
		last.State.SourceState != domain.SourceStateLive {
		t.Fatalf("%+v %+v", carOf(t, last, 5), last.State.SourceState)
	}
	// Dos segundos de silencio: se da de baja y vuelve a registrarse.
	game.tick(packet + 1)
	poll(t, a, 2100*ms)
	s.expect(9)
	if a.socket != nil {
		t.Fatal("el socket sigue abierto")
	}
	game.tick(packet + 2)
	poll(t, a, 3200*ms)
	s.expect(1)
}

func TestMemoryStoppedWithUDPAliveKeepsTheGrid(t *testing.T) {
	game := &fakeGame{}
	game.start()
	s, config := newServer(t)
	a := live(t, game, config)
	connect(t, a, s)
	poll(t, a, 10*ms)
	var o domain.Observation
	for now := 500 * ms; now <= 3500*ms; now += 500 * ms {
		s.send(a, carAt(5))
		var ok bool
		if o, ok = poll(t, a, now); !ok {
			t.Fatalf("%v: sin foto", now)
		}
	}
	if carOf(t, o, 5).Position != domain.Reliable(uint32(6)) || throttle(o) != domain.Stale(0.75) ||
		o.State.SourceState != domain.SourceStateLive || o.State.Session.ID != 1 {
		t.Fatalf("%+v %v %v", carOf(t, o, 5), throttle(o), o.State.SourceState)
	}
}

func TestRejectedRegistrationBacksOffAndRecovers(t *testing.T) {
	game := &fakeGame{}
	game.start()
	s, config := newServer(t)
	a := live(t, game, config)
	poll(t, a, 0)
	s.expect(1)
	s.send(a, ack(42, 0))
	poll(t, a, 100*ms)
	s.silent()
	for now := 500 * ms; now < 10_100*ms; now += 500 * ms {
		game.tick(int32(now / ms))
		poll(t, a, now)
	}
	s.silent() // a los 2 s ya habría reintentado sin la espera
	game.tick(99_999)
	poll(t, a, 10_200*ms)
	s.expect(1)
	s.send(a, ack(43, 1))
	poll(t, a, 10_210*ms)
	s.expect(10)
}

func TestExpiryIsPublishedOnce(t *testing.T) {
	game := &fakeGame{}
	game.start()
	a := live(t, game, filepath.Join(t.TempDir(), "no-existe.json"))
	poll(t, a, 0)
	published := 0
	for now := 5 * ms; now < 1900*ms; now += 5 * ms {
		if o, ok := poll(t, a, now); ok {
			published++
			if throttle(o) != domain.Stale(0.75) || now != shmTTL {
				t.Fatalf("%v %v", now, throttle(o))
			}
		}
	}
	if published != 1 {
		t.Fatalf("%d fotos sin datos nuevos", published)
	}
}

func TestPausedGameKeepsItsSessionAndPollsSlowly(t *testing.T) {
	game := &fakeGame{}
	game.start()
	a := live(t, game, filepath.Join(t.TempDir(), "no-existe.json"))
	for now := time.Duration(0); now < 6*time.Second; now += 16 * ms {
		poll(t, a, now)
	}
	if next, _ := a.NextPoll(); next < 6*time.Second || !a.present() {
		t.Fatalf("siguiente %v", next)
	}
	now := 6 * time.Second
	poll(t, a, now+200*ms)
	if next, _ := a.NextPoll(); next != now+200*ms+idleInterval {
		t.Fatalf("siguiente %v", next)
	}
	game.tick(2)
	o, ok := poll(t, a, now+400*ms)
	if !ok || throttle(o) != domain.Reliable(0.75) || o.State.Session.ID != 1 {
		t.Fatalf("%v %v sesión %d", ok, throttle(o), o.State.Session.ID)
	}
	if next, _ := a.NextPoll(); next != now+400*ms+readInterval {
		t.Fatalf("siguiente %v", next)
	}
}

func TestClosingTheGameDisconnectsAndTheNextOneIsAnotherSession(t *testing.T) {
	game := &fakeGame{}
	game.start()
	s, config := newServer(t)
	a := live(t, game, config)
	connect(t, a, s)
	poll(t, a, 10*ms)
	game.running = false
	var gone time.Duration
	for now := 20 * ms; now < 5*time.Second && gone == 0; now += 16 * ms {
		if _, _, err := a.Poll(now); errors.Is(err, adapter.ErrDisconnected) {
			gone = now
		}
	}
	if gone == 0 || gone > 3500*ms || game.handles != 0 || a.socket != nil {
		t.Fatalf("cerrado visto en %v, handles %d", gone, game.handles)
	}
	game.start()
	o, ok := poll(t, a, gone+1100*ms)
	if !ok || o.State.Session.ID != 2 || len(o.State.Cars) != 1 {
		t.Fatalf("%v sesión %d, %d coches", ok, o.State.Session.ID, len(o.State.Cars))
	}
}

func TestSessionRestartClearsTheGrid(t *testing.T) {
	game := &fakeGame{}
	game.start()
	s, config := newServer(t)
	a := live(t, game, config)
	connect(t, a, s)
	poll(t, a, 10*ms)
	putI(game.pages[pageGraphics], 1320, 1)
	game.tick(2)
	o, ok := poll(t, a, 20*ms)
	if !ok || o.State.Session.ID != 2 || len(o.State.Cars) != 1 {
		t.Fatalf("%v sesión %d, %d coches", ok, o.State.Session.ID, len(o.State.Cars))
	}
	game.tick(3)
	poll(t, a, 1100*ms)
	s.expect(10) // pide la lista de la sesión nueva
}

func TestUnknownStaticPageIsRejectedAndRecovers(t *testing.T) {
	game := &fakeGame{}
	game.start()
	s, config := newServer(t)
	a := live(t, game, config)
	static := game.pages[pageStatic]
	good := slices.Clone(static)
	clear(static[:30])
	putWide(static, 0, "9.9")
	if _, _, err := a.Poll(0); !errors.As(err, new(adapter.RejectedError)) {
		t.Fatalf("%v", err)
	}
	s.expect(1)
	s.send(a, ack(42, 1))
	if _, _, err := a.Poll(idleInterval); !errors.As(err, new(adapter.RejectedError)) || a.t.connection == nil {
		t.Fatalf("%v: el UDP debe drenarse también", err)
	}
	copy(static, good)
	if o, ok := poll(t, a, 2*idleInterval); !ok || throttle(o).Level == domain.QualityUnavailable {
		t.Fatalf("%v %+v", ok, o.State)
	}
}
