package launcher

import (
	"time"

	"vantare/core/internal/guard"
)

// WriterClose es lo que espera un cierre que no conoce su plazo total.
const WriterClose = 500 * time.Millisecond

// Writer escribe en su propia goroutine solo lo último pedido: un disco lento no
// frena a quien publica ni consume su plazo de cierre. Un solo productor.
type Writer struct {
	pending chan []byte
	done    chan struct{}
}

func NewWriter(write func([]byte)) *Writer {
	w := &Writer{make(chan []byte, 1), make(chan struct{})}
	guard.Go("escritor de estado", func() {
		for data := range w.pending {
			write(data)
		}
		close(w.done) // tras un pánico no se cierra: Close dirá que no salió
	})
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

// Close espera hasta deadline a que salga lo último, que va justo detrás de lo
// que ya se esté escribiendo; false si no salió a tiempo.
func (w *Writer) Close(deadline time.Time) bool {
	close(w.pending)
	select {
	case <-w.done:
		return true
	case <-time.After(time.Until(deadline)):
		return false
	}
}
