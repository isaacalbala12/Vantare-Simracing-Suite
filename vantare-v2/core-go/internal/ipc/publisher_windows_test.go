package ipc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc/pipe"
)

const testWait = 10 * time.Second

var testPipes atomic.Uint64

func pipeName(tag string) string {
	return fmt.Sprintf("vantare-test-go-%s-%d-%d", tag, os.Getpid(), testPipes.Add(1))
}

func photo(epoch, sequence uint64) *domain.Snapshot {
	s := domain.DefaultSnapshot()
	s.Epoch, s.Sequence = epoch, sequence
	s.State.Session.TrackName = domain.Reliable(fmt.Sprintf("pista %d/%d", epoch, sequence))
	return &s
}

func anyPeer(*Peer) bool { return true }

func demandOf(t testing.TB, intervalMS uint16, signals ...Signal) Demand {
	t.Helper()
	var demand Demand
	for _, signal := range signals {
		demand.Request(signal, intervalMS)
	}
	return demand
}

func newPublisher(t testing.TB, name string, accept func(*Peer) bool) *Publisher {
	t.Helper()
	publisher, err := NewPublisher(name, accept)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { publisher.Close() })
	return publisher
}

func publish(t testing.TB, p *Publisher, s *domain.Snapshot) {
	t.Helper()
	if err := p.Publish(s); err != nil {
		t.Fatal(err)
	}
}

func eventually(t testing.TB, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(testWait); !done(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal(what)
		}
	}
}

// rawClient es un cliente sin Subscriber: lo que un par defectuoso u hostil
// puede hacer.
func rawClient(t testing.TB, name string) *pipe.Pipe {
	t.Helper()
	stop, err := pipe.NewEvent()
	if err != nil {
		t.Fatal(err)
	}
	client, err := pipe.Connect(name, stop, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close(); stop.Close() })
	return client
}

func greet(t testing.TB, name string, demand *Demand) *pipe.Pipe {
	t.Helper()
	client := rawClient(t, name)
	hello := &HelloMessage{MinVersion: DTOVersion, MaxVersion: DTOVersion, Demand: demand}
	if err := WriteMessage(client, sentMessage{Hello: hello}); err != nil {
		t.Fatal(err)
	}
	if answer, err := ReadMessage(client); err != nil || answer.Welcome == nil {
		t.Fatalf("saludo: %v", err)
	}
	return client
}

// nextBody es el cuerpo del siguiente marco que no sea un latido.
func nextBody(t testing.TB, client *pipe.Pipe) []byte {
	t.Helper()
	for {
		var header [4]byte
		if _, err := io.ReadFull(client, header[:]); err != nil {
			t.Fatal(err)
		}
		body := make([]byte, binary.LittleEndian.Uint32(header[:]))
		if _, err := io.ReadFull(client, body); err != nil {
			t.Fatal(err)
		}
		if string(body) != `"ping"` {
			return body
		}
	}
}

// wireBody codifica el mensaje con el codificador de DTO, oráculo independiente
// del camino directo del publicador.
func wireBody(t testing.TB, m sentMessage) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := WriteMessage(&out, m); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()[4:]
}

func expectBody(t testing.TB, client *pipe.Pipe, want sentMessage) {
	t.Helper()
	got, expected := nextBody(t, client), wireBody(t, want)
	if !bytes.Equal(got, expected) {
		at := firstMismatch(got, expected)
		t.Fatalf("bytes distintos en %d: %.120s / %.120s", at, got[at:], expected[at:])
	}
}

func demandMessage(s *domain.Snapshot, requested, delivered Demand, event *RecordingEvent) sentMessage {
	return sentMessage{DemandSnapshot: &sentDemand{SnapshotToDTO(s, delivered), requested, delivered, event}}
}

func TestRecordingNoticeTravelsOnlyWithDemandedPhotos(t *testing.T) {
	name := pipeName("notice")
	publisher := newPublisher(t, name, anyPeer)
	all := All()
	full, demanded := greet(t, name, nil), greet(t, name, &all)
	event := &RecordingEvent{StartedAtMs: 1_700_000_000_000, State: "degraded"}
	for sequence, notice := range []*RecordingEvent{nil, event, nil} {
		s := photo(1, uint64(sequence)+1)
		publisher.SetRecordingEvent(notice)
		publish(t, publisher, s)
		dto := SnapshotToDTO(s, all)
		expectBody(t, full, sentMessage{Snapshot: &dto})
		expectBody(t, demanded, demandMessage(s, all, all, notice))
	}
}

func TestRecordingNoticeWithPartialDeliveriesAndAfterSkippedPhotos(t *testing.T) {
	name := pipeName("partial")
	publisher := newPublisher(t, name, anyPeer)
	// Una señal tan lenta que no vuelve a tocar, y otra en cada foto.
	slow := demandOf(t, 5000, TrackName)
	mixed := slow
	mixed.Request(SessionInfo, 0)
	frequent, rare := greet(t, name, &mixed), greet(t, name, &slow)
	notice := &RecordingEvent{StartedAtMs: 1_700_000_000_000, State: "stopped"}
	publisher.SetRecordingEvent(notice)
	only := demandOf(t, 0, SessionInfo)
	for sequence := uint64(1); sequence <= 3; sequence++ {
		s := photo(1, sequence)
		publish(t, publisher, s)
		// La primera entrega hidrata todo; las siguientes son parciales.
		delivered := mixed
		if sequence > 1 {
			delivered = only
		}
		expectBody(t, frequent, demandMessage(s, mixed, delivered, notice))
		if sequence == 1 {
			expectBody(t, rare, demandMessage(s, slow, slow, notice))
		}
	}
	// Al lento no le toca ni la 2 ni la 3: al cambiar de sesión recibe la 4.
	s := photo(1, 4)
	s.State.Session.ID = 7
	publish(t, publisher, s)
	expectBody(t, rare, demandMessage(s, slow, slow, notice))
}

func TestIncompatibleVersionIsRejectedInTheHandshake(t *testing.T) {
	name := pipeName("version")
	newPublisher(t, name, anyPeer)
	client := rawClient(t, name)
	if err := WriteMessage(client, sentMessage{Hello: &HelloMessage{MinVersion: 99, MaxVersion: 100}}); err != nil {
		t.Fatal(err)
	}
	want := `{"reject":{"reason":"versiones 99..=100 no soportadas"}}`
	if got := nextBody(t, client); string(got) != want {
		t.Fatalf("%s", got)
	}
	if _, err := ReadMessage(client); !errors.Is(err, io.EOF) {
		t.Fatalf("el productor no cerró: %v", err)
	}
}

func TestBadFirstMessageClosesTheConnection(t *testing.T) {
	name := pipeName("hostile")
	publisher := newPublisher(t, name, anyPeer)
	header := binary.LittleEndian.AppendUint32(nil, MaxMessage+1)
	framed := func(body string) []byte {
		return append(binary.LittleEndian.AppendUint32(nil, uint32(len(body))), body...)
	}
	hello := func(demand string) []byte {
		return framed(fmt.Sprintf(`{"hello":{"min_version":%d,"max_version":%d,"demand":%s}}`, DTOVersion, DTOVersion, demand))
	}
	for label, first := range map[string][]byte{
		"enorme":                 header,
		"no es Hello":            framed(`"ping"`),
		"no es JSON":             framed(`hola`),
		"cuerpo vacío":           framed(""),
		"cadencia de más de 5 s": hello(`{"delta":5001}`),
		"coches sin identidad":   hello(`{"gaps":0}`),
		"señal desconocida":      hello(`{"inventada":0}`),
		"cursor mal formado":     framed(`{"hello":{"min_version":11,"max_version":11,"cursor":{"epoch":1}}}`),
	} {
		t.Run(label, func(t *testing.T) {
			client := rawClient(t, name)
			if _, err := client.Write(first); err != nil {
				t.Fatal(err)
			}
			if _, err := ReadMessage(client); !errors.Is(err, io.EOF) {
				t.Fatalf("se esperaba el cierre: %v", err)
			}
		})
	}
	if publisher.DemandSource().Mask() != 0 {
		t.Fatal("un saludo rechazado dejó demanda")
	}
}

func TestSilentClientDoesNotHoldUpShutdown(t *testing.T) {
	name := pipeName("silent")
	publisher := newPublisher(t, name, anyPeer)
	rawClient(t, name)
	time.Sleep(100 * time.Millisecond) // ya en su plazo de saludo (5 s)
	began := time.Now()
	publisher.Close()
	if elapsed := time.Since(began); elapsed > 2*time.Second {
		t.Fatal(elapsed)
	}
}

func TestSilentClientIsDroppedAtTheHandshakeDeadline(t *testing.T) {
	name := pipeName("mute")
	newPublisher(t, name, anyPeer)
	client := rawClient(t, name)
	client.SetTimeout(testWait)
	began := time.Now()
	if _, err := ReadMessage(client); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	if elapsed := time.Since(began); elapsed < IOTimeout-time.Second || elapsed > IOTimeout+2*time.Second {
		t.Fatal(elapsed)
	}
}

func TestClientThatNeverReadsBlocksNeitherPublishNorShutdown(t *testing.T) {
	name := pipeName("stalled")
	publisher := newPublisher(t, name, anyPeer)
	greet(t, name, nil)
	var slowest time.Duration
	for sequence := uint64(1); sequence <= 30; sequence++ {
		s := photo(1, sequence)
		s.State.Session.TrackName = domain.Reliable(strings.Repeat("x", 300_000))
		began := time.Now()
		publish(t, publisher, s)
		slowest = max(slowest, time.Since(began))
		time.Sleep(5 * time.Millisecond)
	}
	if slowest > 50*time.Millisecond {
		t.Fatal(slowest)
	}
	began := time.Now()
	publisher.Close() // la escritura bloqueada se cancela
	if elapsed := time.Since(began); elapsed > 2*time.Second {
		t.Fatal(elapsed)
	}
}

func TestEightClientsAtMost(t *testing.T) {
	name := pipeName("eight")
	publisher := newPublisher(t, name, anyPeer)
	var clients []*pipe.Pipe
	for range maxClients {
		clients = append(clients, greet(t, name, nil))
	}
	ninth := rawClient(t, name)
	if _, err := ReadMessage(ninth); !errors.Is(err, io.EOF) && !errors.Is(err, windows.ERROR_NO_DATA) {
		t.Fatalf("el noveno debía cerrarse: %v", err)
	}
	s := photo(1, 1)
	publish(t, publisher, s)
	dto := SnapshotToDTO(s, All())
	for _, client := range clients {
		expectBody(t, client, sentMessage{Snapshot: &dto})
	}
	// Una plaza libre vuelve a admitir.
	clients[0].Close()
	publish(t, publisher, photo(1, 2))
	eventually(t, "la plaza no se liberó", func() bool {
		full := 0
		for i := range publisher.demands.masks {
			if publisher.demands.masks[i].Load() != 0 {
				full++
			}
		}
		return full < maxClients
	})
	greet(t, name, nil)
}

func TestPublisherRefusesRevisionsThatDoNotGrow(t *testing.T) {
	publisher := newPublisher(t, pipeName("revision"), anyPeer)
	publish(t, publisher, photo(2, 5))
	for _, old := range [][2]uint64{{2, 5}, {2, 4}, {1, 9}} {
		if err := publisher.Publish(photo(old[0], old[1])); !errors.Is(err, ErrNotNewer) {
			t.Fatal(old, err)
		}
	}
	publish(t, publisher, photo(2, 6))
	publish(t, publisher, photo(3, 1)) // época nueva: la secuencia reinicia
}

func TestATakenPipeNameIsRefused(t *testing.T) {
	name := pipeName("taken")
	newPublisher(t, name, anyPeer)
	if second, err := NewPublisher(name, anyPeer); err == nil {
		second.Close()
		t.Fatal("dos productores con el mismo nombre")
	}
}

func handleCount(t testing.TB) uint32 {
	t.Helper()
	var count uint32
	proc := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetProcessHandleCount")
	if ok, _, err := proc.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&count))); ok == 0 {
		t.Fatal(err)
	}
	return count
}

// TestNothingOutlivesClose abre y cierra cientos de veces, con y sin clientes en
// cada estado, y cuenta goroutines y handles.
func TestNothingOutlivesClose(t *testing.T) {
	cycle := func(i int) {
		name := pipeName("leak")
		publisher, err := NewPublisher(name, anyPeer)
		if err != nil {
			t.Fatal(err)
		}
		var subscribers []*Subscriber
		demand := demandOf(t, 0, TrackName)
		for _, connect := range []func() (*Subscriber, error){
			func() (*Subscriber, error) { return Connect(name, anyPeer) },
			func() (*Subscriber, error) { return ConnectRequested(name, demand, anyPeer) },
			func() (*Subscriber, error) { return Connect(name, func(*Peer) bool { return false }) },
			func() (*Subscriber, error) { return Connect(name+"-nadie", anyPeer) },
		} {
			s, err := connect()
			if err != nil {
				t.Fatal(err)
			}
			subscribers = append(subscribers, s)
		}
		publish(t, publisher, photo(1, 1))
		if i%4 == 0 {
			<-subscribers[0].Photos()
			if err := subscribers[1].SetDemand(demandOf(t, 0, SessionInfo)); err != nil {
				t.Fatal(err)
			}
		}
		// Unas veces cae antes el productor y otras los consumidores.
		if i%2 == 0 {
			if err := publisher.Close(); err != nil {
				t.Fatal(err)
			}
		}
		for _, s := range subscribers {
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
		}
		if err := publisher.Close(); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 20 {
		cycle(i)
	}
	runtime.GC()
	time.Sleep(200 * time.Millisecond)
	goroutines, handles := runtime.NumGoroutine(), handleCount(t)
	for i := range 300 {
		cycle(i)
	}
	runtime.GC()
	eventually(t, "quedan goroutines", func() bool { return runtime.NumGoroutine() <= goroutines })
	// El runtime puede crear algún hilo o evento propio; 300 ciclos con una sola
	// fuga por ciclo darían cientos.
	if after := handleCount(t); after > handles+40 {
		t.Fatalf("handles: %d → %d", handles, after)
	}
}

// BenchmarkPublish mide desde Publish hasta que todos los clientes han recibido
// la foto de 47 coches.
func BenchmarkPublish(b *testing.B) {
	base := goldenPhotos(b, "lmu47", 5000)[0]
	if len(base.State.Cars) != 47 {
		b.Fatalf("coches: %d", len(base.State.Cars))
	}
	for _, clients := range []int{1, 8} {
		b.Run(fmt.Sprintf("clientes=%d", clients), func(b *testing.B) {
			name := pipeName("bench")
			publisher := newPublisher(b, name, anyPeer)
			demand := All()
			received := make(chan int, clients)
			var readers sync.WaitGroup
			for range clients {
				client := greet(b, name, &demand)
				readers.Go(func() {
					scratch := make([]byte, 64<<10)
					var header [4]byte
					for {
						if _, err := io.ReadFull(client, header[:]); err != nil {
							return
						}
						size := int(binary.LittleEndian.Uint32(header[:]))
						if size > len(scratch) {
							scratch = make([]byte, size)
						}
						if _, err := io.ReadFull(client, scratch[:size]); err != nil {
							return
						}
						if size > 6 { // no es un latido
							received <- size
						}
					}
				})
			}
			snapshots := []domain.Snapshot{base, base}
			sequence := base.Sequence
			b.ReportAllocs()
			for i := 0; b.Loop(); i++ {
				sequence++
				s := &snapshots[i%2]
				s.Sequence = sequence
				publish(b, publisher, s)
				size := 0
				for range clients {
					size = <-received
				}
				b.SetBytes(int64(size * clients))
			}
			publisher.Close()
			readers.Wait()
		})
	}
}

// Un fallo al atender a un suscriptor, pánico incluido, no tumba el núcleo.
func TestAPanickingSubscriberOnlyLosesItself(t *testing.T) {
	name := pipeName("panic")
	var first atomic.Bool
	publisher := newPublisher(t, name, func(*Peer) bool {
		if first.CompareAndSwap(false, true) {
			panic("par de prueba")
		}
		return true
	})
	if _, err := ReadMessage(rawClient(t, name)); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	s := photo(1, 1)
	publish(t, publisher, s)
	dto := SnapshotToDTO(s, All())
	expectBody(t, greet(t, name, nil), sentMessage{Snapshot: &dto})
}

// Un pánico a mitad de codificar no deja el cerrojo de la foto tomado: cae ese
// suscriptor y el núcleo sigue publicando y cerrando.
func TestAPanicWhileEncodingReleasesThePhoto(t *testing.T) {
	name := pipeName("encode-panic")
	publisher := newPublisher(t, name, anyPeer)
	encode := publisher.full
	var broken atomic.Bool
	publisher.full = func(dst []byte, s *domain.Snapshot) []byte {
		if broken.CompareAndSwap(false, true) {
			panic("foto de prueba")
		}
		return encode(dst, s)
	}
	publish(t, publisher, photo(1, 1))
	if _, err := ReadMessage(greet(t, name, nil)); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	s := photo(1, 2)
	done := make(chan error, 1)
	go func() { done <- publisher.Publish(s) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Publish sigue bloqueado")
	}
	dto := SnapshotToDTO(s, All())
	expectBody(t, greet(t, name, nil), sentMessage{Snapshot: &dto})
}

// El que publica recupera la foto al volver Publish y la reutiliza: lo que
// llega es lo que había al publicar.
func TestPublishCopiesThePhoto(t *testing.T) {
	name := pipeName("copy")
	publisher := newPublisher(t, name, anyPeer)
	s := photo(1, 1)
	dto := SnapshotToDTO(s, All())
	want := sentMessage{Snapshot: &dto}
	body := wireBody(t, want)
	publish(t, publisher, s)
	s.Sequence, s.State.Session.ID, s.State.Session.TrackName.Value = 9, 9, "otra"
	for i := range s.State.Cars {
		s.State.Cars[i].ID += 100
	}
	if got := nextBody(t, greet(t, name, nil)); !bytes.Equal(got, body) {
		t.Fatalf("cambió con la foto del que publica: %.200s", got)
	}
}
