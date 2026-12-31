// Contrato del canal de eventos: longitud u32 LE y JSON. El transporte aporta
// ACL, identidad y plazos. Nunca usar en el hilo de adquisición.

package flows

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"slices"
	"unicode/utf8"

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
	Snapshot *domain.Snapshot
	// Resumed marca el primer frame de cada conexión. No viaja: lo pone quien
	// lee, para distinguir lo atrasado de lo que pasa ahora.
	Resumed    bool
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

// frameBuffer es la memoria que un extremo reutiliza de un frame a otro: van
// veinte por segundo y cada uno pasa de 60 KB.
type frameBuffer struct{ photo, wire []byte }

// photoHead es como empieza todo frame: la foto viaja como cadena, escapada.
const photoHead = `["` + frameTag + `","`

// WriteFrame valida y escribe un frame.
func WriteFrame(w io.Writer, f *Frame) error { return new(frameBuffer).write(w, f) }

func (b *frameBuffer) write(w io.Writer, f *Frame) error {
	if err := f.validate(); err != nil {
		return err
	}
	b.photo = ipc.AppendSnapshot(b.photo[:0], f.Snapshot, ipc.All())
	b.wire = append(append(b.wire[:0], 0, 0, 0, 0), photoHead...)
	for _, c := range b.photo { // es JSON: solo tiene que escapar comillas y barras
		if c == '"' || c == '\\' {
			b.wire = append(b.wire, '\\')
		}
		b.wire = append(b.wire, c)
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
	rest, err := jsonx.Marshal([]any{wireCursor(f.Tail), durable, recording, delivery})
	if err != nil {
		return invalidData(err.Error())
	}
	b.wire = append(append(b.wire, '"', ','), rest[1:]...) // el resto de la lista, con su cierre
	return send(w, b.wire)
}

// ReadFrame devuelve io.EOF si la otra parte cerró entre mensajes.
func ReadFrame(r io.Reader) (Frame, error) { return new(frameBuffer).read(r) }

func (b *frameBuffer) read(r io.Reader) (Frame, error) {
	var none Frame
	var err error
	if b.wire, err = readBody(r, b.wire); err != nil {
		return none, err
	}
	// La foto se separa antes de interpretar el resto: leerla como una cadena más
	// la recorría entera cuatro veces.
	photo, body := b.cutPhoto()
	v, ok := parseJSON(body)
	if !ok {
		return none, invalidData("JSON inválido")
	}
	a, err := message(v, frameTag, 6)
	if err != nil {
		return none, err
	}
	text, ok := a[1].(string)
	if !ok {
		return none, invalidData("falta foto DTO")
	}
	if photo == nil {
		photo = []byte(text)
	}
	snapshot, err := ipc.SnapshotFromJSON(photo)
	if err != nil {
		return none, invalidData(err.Error())
	}
	f := Frame{Snapshot: &snapshot}
	var in reader
	cursor := in.cursor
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
		d, code := tagged(a[5])
		switch {
		case len(d) == 7 && code == 0:
			f.Delivery = eventDelivery(in.pit(cursor(d[1]), d[2:]))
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

// cutPhoto separa la foto ya sin escapes y el mensaje con su sitio vacío. Con
// cualquier cosa que no escriba este mismo núcleo, foto nil y el mensaje entero.
func (b *frameBuffer) cutPhoto() (photo, body []byte) {
	if !bytes.HasPrefix(b.wire, []byte(photoHead)) {
		return nil, b.wire
	}
	b.photo = b.photo[:0]
	for i := len(photoHead); i < len(b.wire); i++ {
		c := b.wire[i]
		switch {
		case c == '"' && i > len(photoHead):
			if !utf8.Valid(b.photo) {
				return nil, b.wire
			}
			return b.photo, append([]byte(photoHead), b.wire[i:]...)
		case c == '\\' && i+1 < len(b.wire) && (b.wire[i+1] == '"' || b.wire[i+1] == '\\'):
			i++
			c = b.wire[i]
		case c == '\\', c == '"', c < ' ':
			return nil, b.wire
		}
		b.photo = append(b.photo, c)
	}
	return nil, b.wire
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
	if arr(v, 2) == nil {
		return nil, invalidData("forma inválida")
	}
	c := in.cursor(v)
	if in.bad {
		return nil, invalidData("cursor inválido")
	}
	return &c, nil
}

func (r *reader) cursor(v any) Cursor {
	pair := arr(v, 2)
	if pair == nil {
		r.bad = true
		return Cursor{}
	}
	return Cursor{Epoch: r.u64(pair[0]), Index: r.upTo(pair[1], math.MaxUint64-1)}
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
	return send(w, append(make([]byte, 4, 4+len(b)), b...))
}

// send pone la longitud en los cuatro primeros bytes y lo escribe de una vez.
func send(w io.Writer, message []byte) error {
	length := len(message) - 4
	if length > MaxFrameBytes {
		return invalidData("mensaje supera 1 MiB")
	}
	binary.LittleEndian.PutUint32(message, uint32(length))
	_, err := writeAll(w, message)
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
	b, err := readBody(r, nil)
	if err != nil {
		return nil, err
	}
	v, ok := parseJSON(b)
	if !ok {
		return nil, invalidData("JSON inválido")
	}
	return v, nil
}

// readBody lee un mensaje, reutilizando scratch si cabe.
func readBody(r io.Reader, scratch []byte) ([]byte, error) {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, err // io.EOF solo si no llegó nada
	}
	length := binary.LittleEndian.Uint32(header[:])
	if length > MaxFrameBytes {
		return nil, invalidData("mensaje supera 1 MiB")
	}
	b := slices.Grow(scratch[:0], int(length))[:length]
	if _, err := io.ReadFull(r, b); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return b, nil
}
