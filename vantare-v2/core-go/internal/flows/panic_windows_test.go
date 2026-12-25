package flows

import (
	"bufio"
	"fmt"
	"os"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/guard"
	"vantare/core/internal/ipc/pipe"
)

type panicReader struct{}

func (panicReader) Read([]byte) (int, error) { panic("storage") }

func finished(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("no terminó")
	}
}

// La entrega de la grabación cae sola: queda como fallida y la cola cerrada.
func TestAPanicInTheSeriesWorkerDegradesOnlyTheRecording(t *testing.T) {
	queue := &ChunkQueue{C: make(chan *SeriesChunk)}
	w := &SeriesWorker{
		finish: make(chan uint64, 1), cancel: make(chan struct{}), done: make(chan struct{}),
		sessions: make(chan SessionEvent, 1),
	}
	guard.Go("grabación", func() {
		w.deliver(storagePipe{output: bufio.NewReader(panicReader{}), progress: &w.progress}, queue, nil)
	})
	finished(t, w.done)
	if !w.Failed() {
		t.Error("la entrega caída tiene que verse como fallida")
	}
}

// deepStack deja la pila de esta goroutine crecida. En los procesadores con AMX,
// Windows anota un puntero nulo en más pila de la que Go le reserva y pisa memoria
// ajena (golang/go#81238). Con sitio de sobra la prueba no corrompe el proceso.
//
//go:noinline
func deepStack() byte {
	var room [64 << 10]byte
	return room[len(os.Args)]
}

// Un pánico del dueño de eventos no deja tomado el cerrojo que Publish espera.
func TestAPanicInTheEventOwnerNeverBlocksPublish(t *testing.T) {
	h := &EventHost{requests: make(chan ownerRequest, 1), wake: make(chan struct{}, 1), stopped: make(chan struct{})}
	h.cut.photo.Snapshot = domain.DefaultSnapshot()
	h.workers.Add(1)
	owner := &eventOwner{host: h} // sin journal: absorb entra en pánico
	h.wake <- struct{}{}
	guard.Go("dueño de eventos", func() {
		deepStack()
		h.own(owner)
	})
	done := make(chan struct{})
	go func() { h.workers.Wait(); close(done) }()
	finished(t, done)
	if !h.cut.mu.TryLock() {
		t.Fatal("el cerrojo del corte quedó tomado")
	}
}

// Un pánico atendiendo conexiones no tira el proceso y el cierre termina.
func TestAPanicInTheEventPipeDoesNotTakeTheProcessDown(t *testing.T) {
	name := fmt.Sprintf("vantare-events-panic-%d", os.Getpid())
	asked := make(chan struct{})
	host, err := StartEventHost(name, 1, "", func(pipe.Peer) bool { close(asked); panic("aceptar") })
	if err != nil {
		t.Fatal(err)
	}
	stop, err := pipe.NewEvent()
	if err != nil {
		t.Fatal(err)
	}
	defer stop.Close()
	conn, err := pipe.Connect(name, stop, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	finished(t, asked)
	snapshot := domain.DefaultSnapshot()
	host.Publish(&snapshot, NewJournal(host.Base()))
	host.Close()
	// La tubería no queda abierta: el nombre vuelve a estar libre.
	again, err := StartEventHost(name, 1, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	again.Close()
}
