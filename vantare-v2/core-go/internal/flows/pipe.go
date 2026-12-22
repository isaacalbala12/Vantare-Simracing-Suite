// Protocolo con el proceso de storage: una orden JSON por línea y su respuesta.

package flows

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"sync/atomic"

	"vantare/core/internal/jsonx"
)

const maxResponseBytes = MaxChunkBytes*16 + 128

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
}

func (p *storagePipe) write(command []byte) error {
	if len(command) > MaxChunkBytes+127 {
		return invalidData("petición fuera de límites")
	}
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

func (p *storagePipe) response() (any, error) {
	var line []byte
	for {
		part, err := p.output.ReadSlice('\n')
		line = append(line, part...)
		if len(line) > maxResponseBytes {
			return nil, invalidData("respuesta truncada o fuera de límites")
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil && len(line) == 0 {
			return nil, broken("storage terminó sin respuesta", err)
		}
		if err != nil && err != io.EOF {
			return nil, broken("leer de storage: "+err.Error(), err)
		}
		break
	}
	if !bytes.HasSuffix(line, []byte("\n")) {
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
	v, err := p.response()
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
	body, err := chunk.Bytes()
	if err != nil {
		return 0, err
	}
	command := append(append(make([]byte, 0, len(body)+40), `["append",`...), body...)
	if cause != "" {
		command = append(append(append(command, `,"`...), cause...), '"')
	}
	if err := p.write(append(command, ']')); err != nil {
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
