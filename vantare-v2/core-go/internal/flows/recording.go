// JSONL: eventos v1/v3 y bases v2. Un solo propietario del fichero.

package flows

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"math"
	"os"

	"vantare/core/internal/ipc/files"
	"vantare/core/internal/jsonx"
)

const maxRecordBytes = 256

var aborted = []byte("\tABORTED\n")

type appendFile interface {
	io.Writer
	Sync() error
	Close() error
}

type recording struct {
	path       string
	file       appendFile
	last       Cursor
	durable    Cursor
	hasLast    bool
	hasDurable bool
	failed     bool
}

type lineKind uint8

const (
	lineEnd lineKind = iota
	lineEvent
	lineBase
	lineAborted
	lineTorn
)

type line struct {
	kind  lineKind
	event Event
	base  Cursor
}

var errRecord = invalidData("registro de eventos inválido")

func nextLine(r *bufio.Reader) (line, error) {
	b, err := r.ReadSlice('\n')
	switch {
	case errors.Is(err, bufio.ErrBufferFull):
		return line{}, invalidData("registro demasiado grande")
	case err != nil && err != io.EOF:
		return line{}, err
	case len(b) == 0:
		return line{kind: lineEnd}, nil
	}
	torn := b[len(b)-1] != '\n'
	if len(b) > maxRecordBytes || (torn && len(b)+len(aborted) > maxRecordBytes) {
		return line{}, invalidData("registro demasiado grande")
	}
	if torn {
		return line{kind: lineTorn}, nil
	}
	if bytes.HasSuffix(b, aborted) {
		return line{kind: lineAborted}, nil
	}
	v, ok := parseJSON(b)
	if !ok {
		return line{}, errRecord
	}
	if a := arr(v, 3); a != nil {
		if version, _ := u64(a[0]); version == 2 {
			var f reader
			base := Cursor{Index: f.u64(a[1]), Epoch: f.u64(a[2])}
			if f.bad {
				return line{}, errRecord
			}
			return line{kind: lineBase, base: base}, nil
		}
	}
	e, err := decodeEvent(v)
	return line{kind: lineEvent, event: e}, err
}

func openRecording(path string) (_ *recording, err error) {
	file, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND|os.O_CREATE, 0o666)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			file.Close()
		}
	}()
	source, err := files.OpenShared(path)
	if err != nil {
		return nil, err
	}
	defer source.Close()
	rec := &recording{path: path, file: file}
	lines := bufio.NewReader(source)
	for done := false; !done; {
		l, err := nextLine(lines)
		if err != nil {
			return nil, err
		}
		switch l.kind {
		case lineEvent:
			if err := rec.checkOrder(l.event); err != nil {
				return nil, err
			}
			rec.confirm(l.event.Cursor())
		case lineBase:
			if err := rec.checkBase(l.base); err != nil {
				return nil, err
			}
			rec.last, rec.hasLast = l.base, true
		case lineEnd:
			done = true
		case lineTorn:
			// No truncar el prefijo: cerrar solo la cola sin salto de línea,
			// que nunca pudo confirmarse como durable.
			if _, err := file.Write(aborted); err != nil {
				return nil, err
			}
			done = true
		}
	}
	// Un registro completo puede venir de un append cuya confirmación se
	// perdió: sincronizar el prefijo antes de exponerlo durable.
	if err := file.Sync(); err != nil {
		return nil, err
	}
	return rec, nil
}

func (r *recording) close() { r.file.Close() }

func (r *recording) confirm(c Cursor) {
	r.last, r.durable, r.hasLast, r.hasDurable = c, c, true, true
}

func (r *recording) checkOrder(e Event) error {
	if err := e.validate(); err != nil {
		return err
	}
	c := e.Cursor()
	if c.Index != r.last.Index+1 || (r.hasLast && c.Epoch < r.last.Epoch) || c.Index == math.MaxUint64 {
		return invalidData("journal discontinuo")
	}
	return nil
}

func (r *recording) checkBase(base Cursor) error {
	if base.Index == math.MaxUint64 || (r.hasLast && (r.last.Epoch > base.Epoch || r.last.Index > base.Index)) {
		return invalidData("base de recording inválida")
	}
	return nil
}

func (r *recording) begin(c Cursor) error {
	if err := r.checkBase(c); err != nil {
		return err
	}
	if err := r.append([]any{2, c.Index, c.Epoch}); err != nil {
		return err
	}
	r.last, r.hasLast = c, true
	return nil
}

func (r *recording) append(record []any) error {
	b, err := jsonx.Marshal(record)
	if err == nil {
		_, err = r.file.Write(append(b, '\n'))
	}
	if err == nil {
		err = r.file.Sync()
	}
	r.failed = r.failed || err != nil
	return err
}

func (r *recording) persist(events []Event) error {
	if r.failed {
		return errors.New("recording falló; reabrir antes de escribir")
	}
	confirmed := r.last.Index
	for _, e := range events {
		if e.Cursor().Index <= confirmed {
			continue
		}
		if err := r.checkOrder(e); err != nil {
			return err
		}
		if err := r.append(e.record()); err != nil {
			return err
		}
		// Cada evento se confirma solo tras su propia sincronización.
		r.confirm(e.Cursor())
	}
	return nil
}

// read busca lo que sigue a cursor. Delivery vacía: no hay más; valid dice si el
// cursor pertenece a esta historia.
func (r *recording) read(cursor, start Cursor) (Delivery, bool, error) {
	source, err := files.OpenShared(r.path)
	if err != nil {
		return Delivery{}, false, err
	}
	defer source.Close()
	lines := bufio.NewReader(source)
	valid := cursor == start
	var previous Cursor
	hasPrevious := false
	// Búsqueda lineal en disco: memoria constante; indexar solo si se mide.
	for {
		l, err := nextLine(lines)
		if err != nil {
			return Delivery{}, false, err
		}
		switch {
		case l.kind == lineBase && r.hasLast && l.base.Epoch <= r.last.Epoch && l.base.Index <= r.last.Index:
			base := l.base
			if cursor.Epoch < base.Epoch || (cursor.Epoch == base.Epoch && cursor.Index < base.Index) {
				return gapDelivery(GapRecordingDisabled, base), valid, nil
			}
			valid = valid || cursor == base
			previous, hasPrevious = base, true
		case l.kind == lineEvent && l.event.Cursor().Index <= r.last.Index:
			c := l.event.Cursor()
			// La cola volátil pudo avanzar más allá del prefijo durable. Una
			// época nueva se recupera desde su comienzo, aunque reutilice índices.
			if c.Epoch > cursor.Epoch {
				return gapDelivery(GapCoreRestart, Cursor{Epoch: c.Epoch, Index: c.Index - 1}), valid, nil
			}
			if c == cursor {
				valid = true
			} else if c.Epoch == cursor.Epoch && c.Index > cursor.Index {
				// Base virtual al empezar una época: justo antes de su primer evento.
				valid = valid || (c.Index == cursor.Index+1 &&
					(!hasPrevious || (previous.Index == cursor.Index && previous.Epoch < cursor.Epoch)))
				if !valid {
					return Delivery{}, false, nil
				}
				return eventDelivery(l.event), true, nil
			}
			previous, hasPrevious = c, true
		case l.kind == lineAborted:
		default:
			return Delivery{}, valid, nil
		}
	}
}
