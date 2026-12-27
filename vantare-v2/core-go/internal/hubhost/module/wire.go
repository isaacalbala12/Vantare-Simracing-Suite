package module

import (
	"bytes"
	"encoding/json"
	"errors"

	"vantare/core/internal/jsonx"
)

// Version del protocolo entre el Hub y su anfitrión.
const (
	Version          = 74
	RequestTimeoutMs = 45_000
	DemoNameLimit    = 128
)

// Error es un HostError: {"kind":…} más los campos de Data (un objeto o nil).
type Error struct {
	Kind string
	Data any
	// Section, si no va vacía, anota el fallo en Diagnóstico (lo que en Rust
	// pasa por respond/settings_response). No se envía.
	Section string
}

// In devuelve el mismo fallo, anotado en section.
func (e *Error) In(section string) *Error {
	out := *e
	out.Section = section
	return &out
}

func (e *Error) Error() string                { return "hub: " + e.Kind }
func (e *Error) MarshalJSON() ([]byte, error) { return Tagged("kind", e.Kind, e.Data) }

// Is compara por Kind, para errors.Is con los errores sin datos.
func (e *Error) Is(target error) bool {
	other, ok := target.(*Error)
	return ok && other.Kind == e.Kind
}

var (
	ErrRejected        = &Error{Kind: "rejected"}
	ErrBusy            = &Error{Kind: "busy"}
	ErrCoreUnavailable = &Error{Kind: "coreUnavailable"}
	ErrUnsupported     = &Error{Kind: "unsupported"}
	ErrDenied          = &Error{Kind: "denied"}
	ErrProtected       = &Error{Kind: "protected"}
	ErrIO              = &Error{Kind: "io"}
)

// ErrLater: la respuesta llegará con Host.Reply.
var ErrLater = errors.New("hub: reply later")

// Tagged escribe payload con la etiqueta por delante, como un enum de serde con
// etiqueta interna. payload nil o sin campos da {"tag":"name"}.
func Tagged(tag, name string, payload any) ([]byte, error) {
	body := []byte("{}")
	if payload != nil {
		var err error
		if body, err = jsonx.Marshal(payload); err != nil {
			return nil, err
		}
	}
	if len(body) < 2 || body[0] != '{' {
		return nil, errors.New("hub: payload is not an object")
	}
	value, err := jsonx.Marshal(name)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	out.Grow(len(body) + len(tag) + len(value) + 4)
	out.WriteString(`{"` + tag + `":`)
	out.Write(value)
	if len(body) > 2 {
		out.WriteByte(',')
	}
	out.Write(body[1:])
	return out.Bytes(), nil
}

// Los mensajes del anfitrión a la interfaz.

// Response es {"kind":"response",…}.
func Response(id uint32, method string, payload any) (json.RawMessage, error) {
	result, err := Tagged("method", method, payload)
	if err != nil {
		return nil, err
	}
	return Tagged("kind", "response", struct {
		ID     uint32          `json:"id"`
		Result json.RawMessage `json:"result"`
	}{id, result})
}

// Failure es {"kind":"failure",…}.
func Failure(id uint32, e *Error) (json.RawMessage, error) {
	return Tagged("kind", "failure", struct {
		ID    uint32 `json:"id"`
		Error *Error `json:"error"`
	}{id, e})
}

// Event es {"kind":"event",…}.
func Event(topic string, payload any) (json.RawMessage, error) {
	event, err := Tagged("topic", topic, payload)
	if err != nil {
		return nil, err
	}
	return Tagged("kind", "event", struct {
		Event json.RawMessage `json:"event"`
	}{event})
}
