package launcher

import (
	"time"

	"vantare/core/internal/services/diagnostics"
)

// WriterClose es lo más que un cierre espera al último archivo de estado.
const WriterClose = 500 * time.Millisecond

// Writer escribe en su propia goroutine solo lo último pedido: un disco lento no
// frena a quien publica ni consume su plazo de cierre. Un solo productor.
type Writer struct {
	pending chan []byte
	done    chan struct{}
}

func NewWriter(write func([]byte)) *Writer {
	w := &Writer{make(chan []byte, 1), make(chan struct{})}
	go func() {
		defer close(w.done)
		defer diagnostics.CapturePanic()
		for data := range w.pending {
			write(data)
		}
	}()
	return w
}

// Put sustituye lo que aún no se ha empezado a escribir.
func (w *Writer) Put(data []byte) {
	select {
	case <-w.pending:
	default:
	}
	w.pending <- data
}

// Close espera como mucho WriterClose a que salga lo último.
func (w *Writer) Close() {
	close(w.pending)
	select {
	case <-w.done:
	case <-time.After(WriterClose):
	}
}
