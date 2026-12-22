// Contrato del canal de eventos: longitud u32 LE y JSON. El transporte aporta
// ACL, identidad y plazos. Nunca usar en el hilo de adquisición.

package flows

import (
	"encoding/binary"
	"io"
	"math"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
)

const (
	MaxFrameBytes = 1024 * 1024
	frameTag      = "vantare.events.v1"
	helloTag      = "vantare.events.hello.v1"
	ackTag        = "vantare.events.ack.v1"
)

// Frame es un corte coherente: foto, cola del journal y la entrega pendiente.
// La foto no se modifica.
type Frame struct {
	Snapshot   *domain.Snapshot
	Tail       Cursor
	Durable    Cursor // solo con HasDurable
	HasDurable bool
	Recording  RecordingStatus
	Delivery   Delivery
}

// Cursor que hay que reconocer tras este frame.
func (f *Frame) Cursor() Cursor {
	if f.Delivery.Tag == DeliveryNone {
		return f.Tail
	}
	return f.Delivery.Cursor()
}

// captureFrame toma foto y cola en el mismo turno del dueño del journal.
func captureFrame(snapshot *domain.Snapshot, j *Journal, consumer *Consumer) (Frame, error) {
	f := Frame{Snapshot: snapshot, Tail: j.Tail(), Recording: j.RecordingStatus()}
	f.Durable, f.HasDurable = j.DurableCursor()
	if consumer != nil {
		var err error
		if f.Delivery, err = consumer.Poll(j); err != nil {
			return Frame{}, err
		}
	}
	return f, f.validate()
}

func (f *Frame) validate() error {
	if f.Tail.Epoch != f.Snapshot.Epoch || f.Tail.Index == math.MaxUint64 {
		return invalidData("foto y cola no comparten época")
	}
	within := func(c Cursor) bool { return c.Epoch <= f.Tail.Epoch && c.Index <= f.Tail.Index }
	if f.HasDurable && !within(f.Durable) {
		return invalidData("durabilidad supera la cola")
	}
	switch d := &f.Delivery; d.Tag {
	case DeliveryGap:
		if !within(d.ResumeAt) {
			return invalidData("base supera la cola")
		}
	case DeliveryEvent:
		c := d.Event.Cursor()
		if d.Event.IsFact {
			if err := d.Event.validate(); err != nil {
				return err
			}
		} else if c.Index == 0 || d.Event.Sequence() == 0 || d.Event.Pit.WasInPits == d.Event.Pit.InPits {
			return invalidData("evento fuera del corte")
		}
		if !within(c) || (c.Epoch == f.Snapshot.Epoch && d.Event.Sequence() > f.Snapshot.Sequence) {
			return invalidData("evento fuera del corte")
		}
	}
	return nil
}

func wireCursor(c Cursor) []any { return []any{c.Epoch, c.Index} }

var recordingCauses = map[RecordingCause]bool{
	CauseStorageFull: true, CausePermissionDenied: true, CauseNotFound: true, CauseInvalidData: true, CauseOther: true,
}

// WriteFrame valida y escribe un frame.
func WriteFrame(w io.Writer, f *Frame) error {
	if err := f.validate(); err != nil {
		return err
	}
	snapshot, err := ipc.SnapshotToJSON(f.Snapshot)
	if err != nil {
		return invalidData(err.Error())
	}
	var delivery []any
	switch d := &f.Delivery; {
	case d.Tag == DeliveryGap:
		delivery = []any{1, d.Reason, wireCursor(d.ResumeAt)}
	case d.Tag == DeliveryEvent && d.Event.IsFact:
		delivery = []any{2, d.Event.record()}
	case d.Tag == DeliveryEvent:
		p := d.Event.Pit
		delivery = []any{0, wireCursor(p.Cursor), p.Sequence, p.Session, p.Car, p.WasInPits, p.InPits}
	}
	var durable []any
	if f.HasDurable {
		durable = wireCursor(f.Durable)
	}
	recording := []any{f.Recording.State}
	if f.Recording.State == RecordingDegraded {
		recording = append(recording, f.Recording.Cause)
	}
	return writeValue(w, []any{frameTag, string(snapshot), wireCursor(f.Tail), durable, recording, delivery})
}

// ReadFrame devuelve io.EOF si la otra parte cerró entre mensajes.
func ReadFrame(r io.Reader) (Frame, error) {
	var none Frame
	v, err := readValue(r)
	if err != nil {
		return none, err
	}
	a, err := message(v, frameTag, 6)
	if err != nil {
		return none, err
	}
	text, ok := a[1].(string)
	if !ok {
		return none, invalidData("falta foto DTO")
	}
	snapshot, err := ipc.SnapshotFromJSON([]byte(text))
	if err != nil {
		return none, invalidData(err.Error())
	}
	f := Frame{Snapshot: &snapshot}
	var in reader
	cursor := func(v any) Cursor {
		pair := arr(v, 2)
		if pair == nil {
			in.bad = true
			return Cursor{}
		}
		return Cursor{Epoch: in.u64(pair[0]), Index: in.upTo(pair[1], math.MaxUint64-1)}
	}
	f.Tail = cursor(a[2])
	if a[3] != nil {
		f.Durable, f.HasDurable = cursor(a[3]), true
	}
	switch status, _ := a[4].([]any); {
	case len(status) == 1:
		f.Recording.State = RecordingState(in.upTo(status[0], uint64(RecordingActive)))
	case len(status) == 2 && in.u64(status[0]) == uint64(RecordingDegraded):
		f.Recording = RecordingStatus{RecordingDegraded, RecordingCause(in.str(status[1]))}
		in.bad = in.bad || !recordingCauses[f.Recording.Cause]
	default:
		in.bad = true
	}
	if a[5] != nil {
		d, _ := a[5].([]any)
		code := uint64(math.MaxUint64)
		if len(d) > 0 {
			if n, ok := u64(d[0]); ok {
				code = n
			}
		}
		switch {
		case len(d) == 7 && code == 0:
			f.Delivery = eventDelivery(PitOf(PitEvent{
				Cursor: cursor(d[1]), Sequence: in.u64(d[2]),
				Session: domain.SessionID(in.u64(d[3])), Car: domain.CarID(in.upTo(d[4], math.MaxUint32)),
				WasInPits: in.bool(d[5]), InPits: in.bool(d[6]),
			}))
		case len(d) == 3 && code == 1:
			f.Delivery = gapDelivery(GapReason(in.upTo(d[1], uint64(GapRecordingDisabled))), cursor(d[2]))
		case len(d) == 2 && code == 2:
			e, err := decodeEvent(d[1])
			if err != nil || !e.IsFact {
				return none, invalidData("se esperaba hecho v3")
			}
			f.Delivery = eventDelivery(e)
		default:
			return none, invalidData("entrega desconocida")
		}
	}
	if in.bad {
		return none, invalidData("frame de eventos inválido")
	}
	return f, f.validate()
}

// WriteHello y WriteAck: cursor nil significa «sin cursor guardado».
func WriteHello(w io.Writer, cursor *Cursor) error {
	var v []any
	if cursor != nil {
		v = wireCursor(*cursor)
	}
	return writeValue(w, []any{helloTag, v})
}

func ReadHello(r io.Reader) (*Cursor, error) {
	v, err := requiredCursor(r, helloTag)
	if err != nil || v == nil {
		return nil, err
	}
	return decodeCursor(v)
}

func WriteAck(w io.Writer, cursor Cursor) error {
	return writeValue(w, []any{ackTag, wireCursor(cursor)})
}

func ReadAck(r io.Reader) (Cursor, error) {
	v, err := requiredCursor(r, ackTag)
	if err != nil {
		return Cursor{}, err
	}
	c, err := decodeCursor(v)
	if err != nil {
		return Cursor{}, err
	}
	return *c, nil
}

func requiredCursor(r io.Reader, tag string) (any, error) {
	v, err := readValue(r)
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	if err != nil {
		return nil, err
	}
	a, err := message(v, tag, 2)
	if err != nil {
		return nil, err
	}
	return a[1], nil
}

func decodeCursor(v any) (*Cursor, error) {
	var in reader
	a := arr(v, 2)
	if a == nil {
		return nil, invalidData("forma inválida")
	}
	c := &Cursor{Epoch: in.u64(a[0]), Index: in.upTo(a[1], math.MaxUint64-1)}
	if in.bad {
		return nil, invalidData("cursor inválido")
	}
	return c, nil
}

func message(v any, tag string, length int) ([]any, error) {
	a := arr(v, length)
	if a == nil || a[0] != tag {
		return nil, invalidData("versión o mensaje incompatible")
	}
	return a, nil
}

func writeValue(w io.Writer, v any) error {
	b, err := jsonx.Marshal(v)
	if err != nil {
		return invalidData(err.Error())
	}
	if len(b) > MaxFrameBytes {
		return invalidData("mensaje supera 1 MiB")
	}
	if _, err := writeAll(w, binary.LittleEndian.AppendUint32(nil, uint32(len(b)))); err != nil {
		return err
	}
	_, err = writeAll(w, b)
	return err
}

// writeAll repite las escrituras parciales, que la tubería permite.
func writeAll(w io.Writer, b []byte) (total int, err error) {
	for total < len(b) && err == nil {
		var n int
		n, err = w.Write(b[total:])
		total += n
		if n == 0 && err == nil {
			err = io.ErrShortWrite
		}
	}
	return total, err
}

func readValue(r io.Reader) (any, error) {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, err // io.EOF solo si no llegó nada
	}
	length := binary.LittleEndian.Uint32(header[:])
	if length > MaxFrameBytes {
		return nil, invalidData("mensaje supera 1 MiB")
	}
	b := make([]byte, length)
	if _, err := io.ReadFull(r, b); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	v, ok := parseJSON(b)
	if !ok {
		return nil, invalidData("JSON inválido")
	}
	return v, nil
}
