// Protocolo con el proceso de storage: una orden JSON por línea y su respuesta.

package flows

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"vantare/core/internal/jsonx"
)

const maxResponseBytes = MaxChunkBytes*16 + 128

// Lo que storage puede callar antes de darlo por colgado y relevarlo. Cubre de
// sobra un COMMIT en disco ocupado y cabe en lo que aguanta la cola de bloques,
// así que un cuelgue suelto no pierde nada. Un reemplazo tiene más al arrancar:
// antes de «ready» reabre la base que dejó el anterior.
var (
	storageSilence = 15 * time.Second
	resumeSilence  = 30 * time.Second
)

var (
	// ErrBrokenPipe: la tubería con storage se rompió o se cerró. Solo esto
	// permite relanzarlo; ErrInvalidData es lo que detecta el Core.
	ErrBrokenPipe = errors.New("tubería de storage rota")
	// ErrInterrupted: grabación cancelada.
	ErrInterrupted = errors.New("grabación cancelada")
)

type pipeError struct {
	text string
	err  error
}

func (e pipeError) Error() string        { return e.text }
func (e pipeError) Unwrap() error        { return e.err }
func (e pipeError) Is(target error) bool { return target == ErrBrokenPipe }

func broken(text string, err error) error { return pipeError{text, err} }

// storagePipe: progress cuenta las respuestas completas, el avance que mira el
// cierre (#2871); se conserva al cambiar de proceso.
type storagePipe struct {
	input    io.Writer
	output   *bufio.Reader
	progress *atomic.Uint64
	command  []byte
	// kill mata a storage: es lo único que suelta una lectura o escritura
	// colgada en una tubería anónima. Nil: sin plazo.
	kill       func()
	readyLimit time.Duration
}

// silenceSlice es el tramo con el que se cuenta el silencio.
const silenceSlice = time.Second

// silence cuenta el silencio de storage a tramos: un salto del reloj (PC
// suspendido o parado) vale por un solo tramo y no vence el plazo de golpe.
type silence struct {
	limit, waited time.Duration
	last          time.Time
}

// advance devuelve lo que falta hasta el siguiente vistazo; cero si venció.
func (s *silence) advance(now time.Time) time.Duration {
	s.waited += min(now.Sub(s.last), silenceSlice)
	s.last = now
	return max(0, min(silenceSlice, s.limit-s.waited))
}

// await pone plazo a una operación; se llama a lo devuelto al terminarla.
func (p *storagePipe) await(limit time.Duration) (done func()) {
	if p.kill == nil {
		return func() {}
	}
	var mu sync.Mutex
	var timer *time.Timer
	quiet, kill, over := silence{limit: limit, last: time.Now()}, p.kill, false
	mu.Lock()
	defer mu.Unlock()
	timer = time.AfterFunc(min(silenceSlice, limit), func() {
		mu.Lock()
		defer mu.Unlock()
		if over {
			return
		}
		if next := quiet.advance(time.Now()); next > 0 {
			timer.Reset(next)
		} else {
			kill()
		}
	})
	return func() {
		mu.Lock()
		defer mu.Unlock()
		over = true
		timer.Stop()
	}
}

func (p *storagePipe) write(command []byte) error {
	if len(command) > MaxChunkBytes+127 {
		return invalidData("petición fuera de límites")
	}
	defer p.await(storageSilence)()
	if _, err := p.input.Write(append(command, '\n')); err != nil {
		return broken("storage no admite órdenes: "+err.Error(), err)
	}
	return nil
}

func (p *storagePipe) send(command []any) error {
	b, err := jsonx.Marshal(command)
	if err != nil {
		return err
	}
	return p.write(b)
}

func (p *storagePipe) exchange(command []any) (any, error) {
	if err := p.send(command); err != nil {
		return nil, err
	}
	return p.response()
}

func (p *storagePipe) response() (any, error) { return p.read(storageSilence) }

func (p *storagePipe) read(limit time.Duration) (any, error) {
	defer p.await(limit)()
	line, err := p.output.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		line = bytes.Clone(line)
	}
	for errors.Is(err, bufio.ErrBufferFull) && len(line) <= maxResponseBytes {
		var part []byte
		part, err = p.output.ReadSlice('\n')
		line = append(line, part...)
	}
	if len(line) > maxResponseBytes {
		return nil, invalidData("respuesta truncada o fuera de límites")
	}
	if err != nil && len(line) == 0 {
		return nil, broken("storage terminó sin respuesta", err)
	}
	if err != nil && err != io.EOF {
		return nil, broken("leer de storage: "+err.Error(), err)
	}
	if len(line) == 0 || line[len(line)-1] != '\n' {
		return nil, invalidData("respuesta truncada o fuera de límites")
	}
	p.progress.Add(1)
	v, ok := parseJSON(line)
	if !ok {
		return nil, invalidData("respuesta de storage ilegible")
	}
	return v, nil
}

// state lee ["<kind>",watermark,finished,attempted].
func (p *storagePipe) state(kind string) (SeriesStorageState, error) {
	limit := storageSilence
	if kind == "ready" && p.readyLimit != 0 {
		limit = p.readyLimit
	}
	v, err := p.read(limit)
	if err != nil {
		return SeriesStorageState{}, err
	}
	a := arr(v, 4)
	if a == nil || a[0] != kind {
		return SeriesStorageState{}, invalidData("protocolo de estado desconocido")
	}
	var r reader
	s := SeriesStorageState{Watermark: r.u64(a[1]), Finished: r.bool(a[2]), Attempted: r.u64(a[3])}
	if r.bad || (s.Finished && s.Attempted < s.Watermark) {
		return SeriesStorageState{}, invalidData("estado inconsistente")
	}
	return s, nil
}

// append manda un bloque; el motivo de las pérdidas, si las hay, viaja en la
// misma orden para que storage lo guarde en la misma transacción (#2916).
func (p *storagePipe) append(chunk *SeriesChunk, cause LossCause) (uint64, error) {
	command, err := chunk.appendBytes(append(p.command[:0], `["append",`...))
	if err != nil {
		return 0, err
	}
	if cause != "" {
		command = append(append(append(command, `,"`...), cause...), '"')
	}
	p.command = append(command, ']')
	if err := p.write(p.command); err != nil {
		return 0, err
	}
	v, err := p.response()
	if err != nil {
		return 0, err
	}
	a := arr(v, 2)
	if a == nil || a[0] != "ack" {
		return 0, invalidData("ACK desconocido")
	}
	watermark, ok := u64(a[1])
	if !ok || watermark < chunk.Index {
		return 0, invalidData("ACK anterior al chunk")
	}
	return watermark, nil
}
