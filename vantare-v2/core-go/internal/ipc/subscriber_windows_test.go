package ipc

import (
	"bytes"
	"errors"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc/pipe"
)

func connect(t testing.TB, name string, demand *Demand, accept func(*Peer) bool) *Subscriber {
	t.Helper()
	s, err := ConnectObserved(name, demand, NewConnectionStatus(), accept)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func nextPhoto(t testing.TB, s *Subscriber) *Photo {
	t.Helper()
	select {
	case p := <-s.Photos():
		return p
	case <-time.After(testWait):
		t.Fatal("el suscriptor debía recibir una foto")
		return nil
	}
}

func expectRevision(t testing.TB, s *Subscriber, epoch, sequence uint64) *Photo {
	t.Helper()
	p := nextPhoto(t, s)
	if p.Snapshot.Epoch != epoch || p.Snapshot.Sequence != sequence {
		t.Fatalf("llegó (%d, %d), se esperaba (%d, %d)", p.Snapshot.Epoch, p.Snapshot.Sequence, epoch, sequence)
	}
	return p
}

func expectNothing(t testing.TB, s *Subscriber, wait time.Duration) {
	t.Helper()
	select {
	case p := <-s.Photos():
		t.Fatalf("foto inesperada (%d, %d)", p.Snapshot.Epoch, p.Snapshot.Sequence)
	case <-time.After(wait):
	}
}

func TestSnapshotsArriveInOrder(t *testing.T) {
	name := pipeName("basic")
	publisher := newPublisher(t, name, anyPeer)
	s := connect(t, name, nil, anyPeer)
	// Publicada antes de que el suscriptor conecte: se le sirve al conectar.
	publish(t, publisher, photo(1, 1))
	expectRevision(t, s, 1, 1)
	publish(t, publisher, photo(1, 2))
	expectRevision(t, s, 1, 2)
	expectNothing(t, s, 100*time.Millisecond)
}

// Las fotos reales llegan idénticas, completas y con demanda de todo.
func TestRealPhotosRoundTripThroughThePipe(t *testing.T) {
	name := pipeName("golden")
	publisher := newPublisher(t, name, anyPeer)
	all := All()
	full, demanded := connect(t, name, nil, anyPeer), connect(t, name, &all, anyPeer)
	eventually(t, "saludos", func() bool { return publisher.demands.revision.Load() == 2 })
	for i, original := range goldenPhotos(t, "lmu47", 500) {
		original.Epoch, original.Sequence = 1, uint64(i)+1
		publish(t, publisher, &original)
		want, err := SnapshotToJSON(&original)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range []*Subscriber{full, demanded} {
			got, err := SnapshotToJSON(expectRevision(t, s, 1, uint64(i)+1).Snapshot)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				at := firstMismatch(got, want)
				t.Fatalf("foto %d distinta en %d: %.120s / %.120s", i, at, got[at:], want[at:])
			}
		}
	}
}

func TestDrivingSituationChangesKeepTheDemandedPipeConnected(t *testing.T) {
	name := pipeName("situation")
	var connections atomic.Int32
	publisher := newPublisher(t, name, func(*Peer) bool { connections.Add(1); return true })
	demand := demandOf(t, 16, SessionClock)
	demand.Request(Weather, 250)
	demand.Request(Flags, 0) // cada revisión llega aunque no venza otra señal
	demand.Request(TrackName, 5000)
	s := connect(t, name, &demand, anyPeer)
	eventually(t, "saludo con demanda", func() bool { return publisher.DemandSource().Mask() == demand.Mask() })
	current := *photo(1, 1)
	current.State.SourceState = domain.SourceStateLive
	current.State.DrivingSituation = domain.DrivingSituationOnTrack
	send := func() {
		copied := current
		publish(t, publisher, &copied)
	}
	send()
	expectRevision(t, s, 1, 1)
	for _, situation := range []domain.DrivingSituation{domain.DrivingSituationGarage,
		domain.DrivingSituationOnTrack, domain.DrivingSituationUnknown, domain.DrivingSituationReplay} {
		current.State.DrivingSituation = situation
		current.Sequence++
		current.State.Session.TrackName = domain.Reliable("rehidratada " + string(rune('a'+current.Sequence)))
		send()
		got := expectRevision(t, s, 1, current.Sequence)
		if connections.Load() != 1 {
			t.Fatal("reconexión", situation)
		}
		if got.Snapshot.State.DrivingSituation != situation || got.Demand != demand ||
			got.Snapshot.State.Session.TrackName != current.State.Session.TrackName {
			t.Fatalf("%v: %+v", situation, got.Snapshot.State.Session.TrackName)
		}
	}
}

func TestTheRecordingNoticeRepeatsOnEveryDemandedPhoto(t *testing.T) {
	name := pipeName("recording")
	publisher := newPublisher(t, name, anyPeer)
	demand := demandOf(t, 0, SessionInfo)
	demand.Request(TrackName, 5000)
	demanded := connect(t, name, &demand, anyPeer)
	eventually(t, "saludo con demanda", func() bool { return publisher.DemandSource().Mask() == demand.Mask() })
	full := connect(t, name, nil, anyPeer)
	degraded := &RecordingEvent{StartedAtMs: 1_700_000_000_000, State: "degraded"}
	stopped := &RecordingEvent{StartedAtMs: 1_700_000_000_000, State: "stopped"}
	same := func(got, want *RecordingEvent) bool {
		return got == nil && want == nil || got != nil && want != nil && *got == *want
	}
	sequence := uint64(0)
	for _, step := range []struct {
		notice *RecordingEvent
		photos int
	}{{nil, 1}, {degraded, 5}, {stopped, 3}, {nil, 2}} {
		publisher.SetRecordingEvent(step.notice)
		for range step.photos {
			sequence++
			publish(t, publisher, photo(1, sequence))
			if got := expectRevision(t, demanded, 1, sequence).Recording; !same(got, step.notice) {
				t.Fatal(sequence, got)
			}
			if got := expectRevision(t, full, 1, sequence).Recording; got != nil {
				t.Fatal("las fotos completas no llevan aviso")
			}
		}
	}
	// Un consumidor atrasado ve el aviso de la foto más nueva.
	for _, notice := range []*RecordingEvent{degraded, stopped} {
		sequence++
		publisher.SetRecordingEvent(notice)
		publish(t, publisher, photo(1, sequence))
	}
	latest := nextPhoto(t, demanded)
	for latest.Snapshot.Sequence != sequence {
		latest = nextPhoto(t, demanded)
	}
	if !same(latest.Recording, stopped) {
		t.Fatal(latest.Recording)
	}
}

func TestHeartbeatsAdvanceActivityWithoutRepeatingTheLastPhoto(t *testing.T) {
	name := pipeName("activity")
	publisher := newPublisher(t, name, anyPeer)
	s := connect(t, name, nil, anyPeer)
	publish(t, publisher, photo(1, 1))
	expectRevision(t, s, 1, 1)
	activity := s.Activity()
	expectNothing(t, s, 2*time.Second)
	if s.Activity() <= activity {
		t.Fatal("sin latidos")
	}
}

func TestSlowConsumerSeesTheLatestAndNeverBlocksThePublisher(t *testing.T) {
	const last = 1500
	name := pipeName("slow")
	publisher := newPublisher(t, name, anyPeer)
	s := connect(t, name, nil, anyPeer)
	slowest := make(chan time.Duration, 1)
	go func() {
		var worst time.Duration
		for sequence := uint64(1); sequence <= last; sequence++ {
			began := time.Now()
			publisher.Publish(photo(1, sequence))
			worst = max(worst, time.Since(began))
			time.Sleep(time.Millisecond)
		}
		slowest <- worst
	}()
	var previous uint64
	seen := 0
	for previous != last {
		p := nextPhoto(t, s)
		if p.Snapshot.Sequence <= previous {
			t.Fatal("revisiones no crecientes")
		}
		previous = p.Snapshot.Sequence
		seen++
		time.Sleep(40 * time.Millisecond) // mucho más lento que el productor
	}
	if seen >= last/4 {
		t.Fatal("el consumidor lento debía saltarse fotos, vio", seen)
	}
	if worst := <-slowest; worst > 100*time.Millisecond {
		t.Fatal("publish esperó al consumidor:", worst)
	}
}

func TestReconnectionKeepsTheCursorAndANewEpochStartsOver(t *testing.T) {
	name := pipeName("reconnect")
	s := connect(t, name, nil, anyPeer)
	first := newPublisher(t, name, anyPeer)
	publish(t, first, photo(7, 3))
	expectRevision(t, s, 7, 3)
	first.Close()

	// Misma época: el cursor sigue valiendo, no se repite (7, 3).
	second := newPublisher(t, name, anyPeer)
	publish(t, second, photo(7, 3))
	expectNothing(t, s, 1200*time.Millisecond)
	publish(t, second, photo(7, 4))
	expectRevision(t, s, 7, 4)
	second.Close()

	// Productor reiniciado: época nueva, y su secuencia vuelve a empezar.
	third := newPublisher(t, name, anyPeer)
	publish(t, third, photo(8, 1))
	expectRevision(t, s, 8, 1)
	publish(t, third, photo(8, 2))
	expectRevision(t, s, 8, 2)
}

func TestPeersAreIdentified(t *testing.T) {
	name := pipeName("peers")
	var mu sync.Mutex
	var seen []Peer
	record := func(p *Peer) bool {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, *p)
		return true
	}
	publisher := newPublisher(t, name, record)
	s := connect(t, name, nil, record)
	publish(t, publisher, photo(1, 1))
	expectRevision(t, s, 1, 1)
	image, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 {
		t.Fatal(seen)
	}
	for _, p := range seen {
		if p.PID != uint32(os.Getpid()) || !p.IsImage(image) {
			t.Fatalf("%+v", p)
		}
	}
}

func TestARefusedPeerReceivesNothing(t *testing.T) {
	refuse := func(*Peer) bool { return false }
	for _, c := range []struct {
		name             string
		server, consumer func(*Peer) bool
	}{{"el productor rechaza", refuse, anyPeer}, {"el suscriptor no confía", anyPeer, refuse}} {
		t.Run(c.name, func(t *testing.T) {
			name := pipeName("refused")
			publisher := newPublisher(t, name, c.server)
			s := connect(t, name, nil, c.consumer)
			publish(t, publisher, photo(1, 1))
			expectNothing(t, s, 800*time.Millisecond)
			if s.Activity() != 0 {
				t.Fatal("hubo saludo")
			}
		})
	}
}

func TestConnectedConsumersUnionDemandAndReconnectHydrates(t *testing.T) {
	name := pipeName("demand")
	publisher := newPublisher(t, name, anyPeer)
	source := publisher.DemandSource()
	publish(t, publisher, photo(1, 1))
	pedals, delta := demandOf(t, 0, Pedals), demandOf(t, 0, Delta)
	wait := func(mask uint64) {
		t.Helper()
		eventually(t, "demanda no aceptada", func() bool { return source.Mask() == mask })
	}
	first := connect(t, name, &pedals, anyPeer)
	wait(pedals.Mask())
	publish(t, publisher, photo(1, 2))
	got := expectRevision(t, first, 1, 2) // la anterior a la demanda no se sirve
	if got.SignalState(Delta) != NotRequested || got.SignalState(Pedals) != Requested {
		t.Fatal(got.Demand)
	}
	second := connect(t, name, &delta, anyPeer)
	wait(pedals.Mask() | delta.Mask())
	publish(t, publisher, photo(1, 3))
	if got := expectRevision(t, second, 1, 3); got.Demand != delta {
		t.Fatal(got.Demand)
	}
	second.Close()
	wait(pedals.Mask())
	revision := source.Revision()
	if err := first.SetDemand(pedals); err != nil || source.Revision() != revision {
		t.Fatal("la misma demanda no reconecta:", err)
	}
	if err := first.SetDemand(demandOf(t, 6000, Delta)); err != nil {
		t.Fatal(err) // la cadencia se recorta a 5 s al pedirla
	}
	if err := first.SetDemand(delta); err != nil {
		t.Fatal(err)
	}
	wait(delta.Mask())
	publish(t, publisher, photo(1, 4))
	got = nextPhoto(t, first)
	for got.Snapshot.Sequence != 4 {
		got = nextPhoto(t, first)
	}
	if got.SignalState(Pedals) != NotRequested || got.Demand != delta {
		t.Fatal(got.Demand)
	}
}

func TestEmptyDemandKeepsHeartbeatsWhileAcquisitionContinues(t *testing.T) {
	name := pipeName("empty")
	publisher := newPublisher(t, name, anyPeer)
	source := publisher.DemandSource()
	s := connect(t, name, &Demand{}, anyPeer)
	eventually(t, "saludo pendiente", func() bool { return s.Activity() > 0 })
	revision, activity := source.Revision(), s.Activity()
	sequence := uint64(0)
	eventually(t, "sin latido entre fotos no pedidas", func() bool {
		sequence++
		publisher.Publish(photo(1, sequence))
		return s.Activity() != activity
	})
	if s.NextPhoto() != nil || source.Revision() != revision {
		t.Fatal("foto o reconexión espuria")
	}
}

func TestSubscriberRefusesWhatItCannotHonour(t *testing.T) {
	if _, err := Connect("nadie", nil); err == nil {
		t.Fatal("sin comprobación del par")
	}
	if _, err := ConnectRequested("nadie", DemandFromMask(1<<Gaps), anyPeer); err == nil {
		t.Fatal("demanda sin identidad de coches")
	}
	s := connect(t, pipeName("closed"), nil, anyPeer)
	s.Close()
	s.Close()
	if err := s.SetDemand(All()); !errors.Is(err, os.ErrClosed) {
		t.Fatal(err)
	}
	if s.NextPhoto() != nil || s.Activity() != 0 {
		t.Fatal("cerrado y entregando")
	}
}

// scripted sirve a mano una conexión por cada guion y deja que el suscriptor
// decida. Devuelve cuando el suscriptor ha cortado todas.
func scripted(t *testing.T, name string, scripts ...func(*pipe.Pipe, HelloMessage)) <-chan struct{} {
	t.Helper()
	stop, err := pipe.NewEvent()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := pipe.NewListener(name, stop, testWait)
	if err != nil {
		t.Fatal(err)
	}
	first, err := listener.Instance()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		server := first
		for i, script := range scripts {
			if server == nil {
				if server, err = listener.Instance(); err != nil {
					t.Error(err)
					return
				}
			}
			if err := server.Accept(); err != nil {
				t.Error(err)
				return
			}
			hello, err := ReadMessage(server)
			if err != nil || hello.Hello == nil {
				t.Errorf("guion %d sin saludo: %v", i, err)
				return
			}
			script(server, *hello.Hello)
			if _, err := ReadMessage(server); !errors.Is(err, io.EOF) && !stop.IsSet() {
				t.Errorf("guion %d: el suscriptor no cortó: %v", i, err)
			}
			server.Close()
			server = nil
		}
	}()
	t.Cleanup(func() { stop.Set(); <-done; stop.Close() })
	return done
}

func send(t *testing.T, server *pipe.Pipe, messages ...sentMessage) {
	for _, m := range messages {
		if err := WriteMessage(server, m); err != nil {
			t.Error(err)
		}
	}
}

func welcome() sentMessage { return sentMessage{Welcome: &WelcomeMessage{DTOVersion}} }

func TestIncompatibleServerReconnectsWithoutPublishing(t *testing.T) {
	name := pipeName("old-server")
	old := func(server *pipe.Pipe, _ HelloMessage) {
		send(t, server, sentMessage{Welcome: &WelcomeMessage{8}})
	}
	rejected := func(server *pipe.Pipe, _ HelloMessage) {
		send(t, server, sentMessage{Reject: &RejectMessage{"no"}})
	}
	done := scripted(t, name, old, rejected, old)
	s := connect(t, name, nil, anyPeer)
	<-done
	if !s.Incompatible() || s.NextPhoto() != nil {
		t.Fatal("un productor incompatible publicó o no se diagnosticó")
	}
	// El diagnóstico sobrevive a los reintentos sin productor.
	time.Sleep(2 * retry)
	if !s.Incompatible() {
		t.Fatal("el reintento borró el diagnóstico")
	}
	publisher := newPublisher(t, name, anyPeer)
	publish(t, publisher, photo(1, 1))
	expectRevision(t, s, 1, 1)
	if s.Incompatible() {
		t.Fatal("una foto compatible no retiró el diagnóstico")
	}
}

func TestSubscriberCutsOnProtocolViolations(t *testing.T) {
	demand := demandOf(t, 0, SessionInfo, TrackName)
	only := demandOf(t, 0, SessionInfo)
	other := demandOf(t, 0, Weather)
	s := photo(1, 1)
	full := func() sentMessage { return demandMessage(s, demand, demand, nil) }
	dto := SnapshotToDTO(s, All())
	cases := []struct {
		name     string
		demand   *Demand
		messages []sentMessage
	}{
		{"saludo sin Welcome", nil, []sentMessage{{Ping: unitVariant}}},
		{"foto completa con demanda", &demand, []sentMessage{welcome(), {Snapshot: &dto}}},
		{"foto con demanda sin pedirla", nil, []sentMessage{welcome(), full()}},
		{"demanda distinta", &only, []sentMessage{welcome(), full()}},
		{"señal no solicitada", &demand, []sentMessage{welcome(), demandMessage(s, demand, other, nil)}},
		{"primera entrega parcial", &demand, []sentMessage{welcome(), demandMessage(s, demand, only, nil)}},
		{"mensaje inesperado", nil, []sentMessage{welcome(), welcome()}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			name := pipeName("violation")
			done := scripted(t, name, func(server *pipe.Pipe, _ HelloMessage) { send(t, server, c.messages...) })
			subscriber := connect(t, name, c.demand, anyPeer)
			select {
			case <-done:
			case <-time.After(IOTimeout / 2): // cortar, no agotar el plazo de silencio
				t.Fatal("el suscriptor no cortó")
			}
			if subscriber.NextPhoto() != nil {
				t.Fatal("publicó lo que debía rechazar")
			}
		})
	}
}

func TestAChangeOfScopeDemandsFullHydration(t *testing.T) {
	demand := demandOf(t, 0, SessionInfo, TrackName)
	only := demandOf(t, 0, SessionInfo)
	name := pipeName("scope")
	got := make(chan struct{})
	done := scripted(t, name, func(server *pipe.Pipe, _ HelloMessage) {
		send(t, server, welcome(), demandMessage(photo(1, 1), demand, demand, nil))
		<-got
		// Parcial aceptada: el nombre retenido sigue.
		send(t, server, demandMessage(photo(1, 2), demand, only, nil))
		<-got
		moved := photo(1, 3)
		moved.State.Session.ID = 9
		send(t, server, demandMessage(moved, demand, only, nil))
	})
	s := connect(t, name, &demand, anyPeer)
	expectRevision(t, s, 1, 1)
	got <- struct{}{}
	if held := expectRevision(t, s, 1, 2).Snapshot.State.Session.TrackName.Value; held != "pista 1/1" {
		t.Fatal(held)
	}
	got <- struct{}{}
	<-done
	if s.NextPhoto() != nil {
		t.Fatal("aceptó una sesión nueva sin hidratar")
	}
}
