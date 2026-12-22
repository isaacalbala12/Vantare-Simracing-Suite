package ipc

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"unicode/utf8"

	"vantare/core/internal/domain"
	"vantare/core/internal/jsonx"
)

const MaxMessage = 1 << 20
const controlLimit = 64 << 10

type TooLargeError struct{ Len int }

func (e TooLargeError) Error() string {
	return fmt.Sprintf("mensaje de %d bytes supera el límite", e.Len)
}

var (
	ErrPeer        = errors.New("par no admitido")
	ErrNotNewer    = errors.New("la revisión no supera la anterior")
	ErrInvalidData = errors.New("datos IPC no válidos")
)

type Revision struct {
	Epoch    uint64 `json:"epoch" required:"true"`
	Sequence uint64 `json:"sequence" required:"true"`
}

func RevisionOf(s *domain.Snapshot) Revision { return Revision{s.Epoch, s.Sequence} }
func (r Revision) Follows(last Revision) bool {
	return r.Epoch > last.Epoch || r.Epoch == last.Epoch && r.Sequence > last.Sequence
}
func (r Revision) IsNewer(cursor *Revision) bool {
	return cursor == nil || r.Epoch != cursor.Epoch || r.Sequence > cursor.Sequence
}
func (r *Revision) UnmarshalJSON(data []byte) error {
	type plain Revision
	return decodeObject(data, (*plain)(r), false)
}

type HelloMessage struct {
	MinVersion uint32    `json:"min_version" required:"true"`
	MaxVersion uint32    `json:"max_version" required:"true"`
	Cursor     *Revision `json:"cursor"`
	Demand     *Demand   `json:"demand,omitempty"`
}

func (h *HelloMessage) UnmarshalJSON(data []byte) error {
	type plain HelloMessage
	return decodeObject(data, (*plain)(h), false)
}

type WelcomeMessage struct {
	Version uint32 `json:"version" required:"true"`
}
type RejectMessage struct {
	Reason string `json:"reason" required:"true"`
}

type DemandSnapshotMessage struct {
	Snapshot       SnapshotDTO     `json:"snapshot" required:"true"`
	Requested      Demand          `json:"requested" required:"true"`
	Delivered      Demand          `json:"delivered" required:"true"`
	RecordingEvent *RecordingEvent `json:"recordingEvent,omitempty"`
}

func (m *DemandSnapshotMessage) UnmarshalJSON(data []byte) error {
	type wire struct {
		Snapshot       SnapshotDTO     `json:"snapshot" required:"true"`
		Requested      Demand          `json:"requested" required:"true"`
		Delivered      Demand          `json:"delivered" required:"true"`
		RecordingEvent json.RawMessage `json:"recordingEvent"`
	}
	var decoded wire
	if err := decodeObject(data, &decoded, false); err != nil {
		return err
	}
	var event RecordingEvent
	if len(decoded.RecordingEvent) > 0 {
		if err := validateEventJSON(decoded.RecordingEvent); err != nil {
			return err
		}
	}
	*m = DemandSnapshotMessage{Snapshot: decoded.Snapshot, Requested: decoded.Requested, Delivered: decoded.Delivered}
	if decodeObject(decoded.RecordingEvent, &event, false) == nil {
		m.RecordingEvent = &event
	}
	return nil
}

// Serde's Value reader rejects numbers outside f64 and excess nesting, even
// in a recording event whose schema the receiver does not understand.
func validateEventJSON(data []byte) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	depth := 0
	for {
		token, err := d.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch v := token.(type) {
		case json.Delim:
			switch v {
			case '[', '{':
				depth++
				if depth >= 128 {
					return protocol("JSON anidado")
				}
			case ']', '}':
				depth--
			}
		case json.Number:
			if _, err := strconv.ParseFloat(string(v), 64); err != nil {
				return err
			}
		}
	}
}

type Message struct {
	Hello          *HelloMessage          `wire:"hello"`
	Welcome        *WelcomeMessage        `wire:"welcome"`
	Reject         *RejectMessage         `wire:"reject"`
	Ping           *struct{}              `wire:"ping"`
	Snapshot       *SnapshotDTO           `wire:"snapshot"`
	DemandSnapshot *DemandSnapshotMessage `wire:"demand_snapshot"`
}

func (m Message) MarshalJSON() ([]byte, error)     { return marshalExternal(m) }
func (m *Message) UnmarshalJSON(data []byte) error { return unmarshalExternal(data, m) }
func Negotiate(minimum, maximum uint32) (uint32, bool) {
	return DTOVersion, minimum <= DTOVersion && maximum >= DTOVersion
}
func Supports(version uint32) bool { return version == DTOVersion }

func ReadMessage(r io.Reader) (Message, error) {
	var scratch []byte
	return ReadBuffered(r, &scratch)
}
func ReadBuffered(r io.Reader, scratch *[]byte) (Message, error) {
	var message Message
	if err := readFrame(r, scratch, MaxMessage, true); err != nil {
		return message, err
	}
	if err := unmarshalWire(*scratch, &message); err != nil {
		return Message{}, fmt.Errorf("JSON: %w", err)
	}
	return message, nil
}
func WriteMessage(w io.Writer, message Message) error {
	var scratch []byte
	return WriteBuffered(w, message, &scratch)
}
func WriteBuffered(w io.Writer, message Message, scratch *[]byte) error {
	var err error
	frame := append((*scratch)[:0], 0, 0, 0, 0)
	switch {
	case message.Snapshot != nil:
		frame = append(frame, "{\"snapshot\":"...)
		frame = appendSnapshot(frame, message.Snapshot)
		frame = append(frame, '}')
	case message.DemandSnapshot != nil:
		m := message.DemandSnapshot
		frame = append(frame, "{\"demand_snapshot\":{\"snapshot\":"...)
		frame = appendSnapshot(frame, &m.Snapshot)
		frame = append(frame, ",\"requested\":"...)
		frame = m.Requested.appendJSON(frame)
		frame = append(frame, ",\"delivered\":"...)
		frame = m.Delivered.appendJSON(frame)
		if e := m.RecordingEvent; e != nil {
			frame = append(frame, ",\"recordingEvent\":{\"startedAtMs\":"...)
			frame = strconv.AppendUint(frame, e.StartedAtMs, 10)
			frame = append(frame, ",\"state\":"...)
			frame = appendJSONString(frame, string(e.State))
			frame = append(frame, '}')
		}
		frame = append(frame, '}', '}')
	default:
		body, marshalErr := jsonx.Marshal(message)
		err = marshalErr
		frame = append(frame, body...)
	}
	*scratch = frame
	if err != nil {
		return err
	}
	length := len(frame) - 4
	if length > MaxMessage {
		return TooLargeError{length}
	}
	binary.LittleEndian.PutUint32(frame, uint32(length))
	return writeAll(w, frame)
}
func readFrame(r io.Reader, scratch *[]byte, limit int, allowEmpty bool) error {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return err
	}
	size := int(binary.LittleEndian.Uint32(header[:]))
	if size > limit {
		return TooLargeError{size}
	}
	if size == 0 && !allowEmpty {
		return ErrInvalidData
	}
	if size > cap(*scratch) {
		*scratch = make([]byte, size)
	} else {
		*scratch = (*scratch)[:size]
	}
	_, err := io.ReadFull(r, *scratch)
	return err
}
func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n <= 0 || n > len(data) {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}
func unmarshalWire(data []byte, dst any) error {
	if !utf8.Valid(data) || loneSurrogate(data) {
		return ErrInvalidData
	}
	return json.Unmarshal(data, dst)
}

// loneSurrogate: serde rechaza un \uD800 sin pareja; encoding/json lo cambia
// por U+FFFD y aceptaría otro texto.
func loneSurrogate(data []byte) bool {
	unit := func(i int) int64 {
		if i+6 > len(data) || data[i] != '\\' || data[i+1] != 'u' {
			return -1
		}
		v, err := strconv.ParseInt(string(data[i+2:i+6]), 16, 32)
		if err != nil {
			return -1
		}
		return v
	}
	for i := 0; i < len(data); i++ {
		if data[i] != '\\' {
			continue
		}
		switch u := unit(i); {
		case u >= 0xD800 && u < 0xDC00:
			if low := unit(i + 6); low < 0xDC00 || low > 0xDFFF {
				return true
			}
			i += 11
		case u >= 0xDC00 && u <= 0xDFFF:
			return true
		default:
			i++
		}
	}
	return false
}
func readControlFrame(r io.Reader) ([]byte, error) {
	var body []byte
	if err := readFrame(r, &body, controlLimit, false); err != nil {
		var tooLarge TooLargeError
		if errors.As(err, &tooLarge) {
			return nil, ErrInvalidData
		}
		return nil, err
	}
	return body, nil
}
func ControlRead[T any](r io.Reader) (T, error) {
	var value T
	data, err := readControlFrame(r)
	if err != nil {
		return value, err
	}
	if err = unmarshalWire(data, &value); err != nil {
		return value, ErrInvalidData
	}
	return value, nil
}
func ReadRequest(r io.Reader) (ControlRequest, error) {
	var out ControlRequest
	data, err := readControlFrame(r)
	if err != nil {
		return out, err
	}
	if err = checkVersion(data, ControlVersion); err != nil {
		return out, err
	}
	if err = unmarshalWire(data, &out); err != nil {
		return out, ErrInvalidData
	}
	return out, nil
}
func checkVersion(data []byte, want uint32) error {
	var header struct {
		Version uint32 `json:"version" required:"true"`
	}
	if decodeObject(data, &header, false) != nil {
		return ErrInvalidData
	}
	if header.Version != want {
		return VersionMismatch{}
	}
	return nil
}
func ControlWrite(w io.Writer, value any) error {
	data, err := jsonx.Marshal(value)
	if err != nil || len(data) > controlLimit {
		return ErrInvalidData
	}
	return writeFramed(w, data)
}
func writeFramed(w io.Writer, data []byte) error {
	var header [4]byte
	binary.LittleEndian.PutUint32(header[:], uint32(len(data)))
	if err := writeAll(w, header[:]); err != nil {
		return err
	}
	if err := writeAll(w, data); err != nil {
		return err
	}
	if f, ok := w.(interface{ Flush() error }); ok {
		return f.Flush()
	}
	return nil
}
func ServicesRead[T any](r io.Reader) (T, error) {
	var out T
	var data []byte
	if err := readFrame(r, &data, MaxTriageFrame, false); err != nil {
		var tooLarge TooLargeError
		if errors.As(err, &tooLarge) {
			return out, ErrInvalidData
		}
		return out, err
	}
	if len(data) > servicesLimit(data) {
		return out, ErrInvalidData
	}
	if unmarshalWire(data, &out) != nil {
		return out, ErrInvalidData
	}
	return out, nil
}
func ServicesWrite(w io.Writer, value any) error {
	data, err := jsonx.Marshal(value)
	if err != nil {
		return ErrInvalidData
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var tree any
	if d.Decode(&tree) != nil {
		return ErrInvalidData
	}
	data, err = jsonx.Marshal(tree)
	if err != nil || len(data) > servicesLimit(data) {
		return ErrInvalidData
	}
	return writeFramed(w, data)
}
func servicesLimit(data []byte) int {
	var header struct {
		Result *string `json:"result"`
		Reply  *struct {
			Result *string `json:"result"`
		} `json:"reply"`
	}
	if json.Unmarshal(data, &header) == nil {
		result := header.Result
		if result == nil && header.Reply != nil {
			result = header.Reply.Result
		}
		if result != nil && *result == ServicesReplyTriagePreview {
			return MaxTriageFrame
		}
	}
	return MaxFrame
}
func ResponseVersionMismatch(data []byte) bool {
	var envelope struct {
		Version *uint64 `json:"version"`
		Reply   *struct {
			Policy *struct {
				Version *uint64 `json:"version"`
			} `json:"policy"`
		} `json:"reply"`
	}
	_ = json.Unmarshal(data, &envelope)
	return envelope.Version != nil && *envelope.Version != ServicesVersion ||
		envelope.Reply != nil && envelope.Reply.Policy != nil && envelope.Reply.Policy.Version != nil && *envelope.Reply.Policy.Version != ControlVersion
}
