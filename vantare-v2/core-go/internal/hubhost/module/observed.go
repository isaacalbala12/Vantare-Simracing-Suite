package module

import "math"

// EventLimit es el tope del registro de Diagnóstico.
const EventLimit = 64

// DiagnosticEntry: solo estados permitidos, nunca rutas ni textos del servicio.
type DiagnosticEntry struct {
	Section  string `json:"section"` // settings, privacy, services, updates
	Code     string `json:"code"`    // conflict, protected, busy, io, unavailable
	Sequence uint32 `json:"sequence"`
}

// Observed guarda los últimos fallos y el informe preparado.
type Observed struct {
	Events   []DiagnosticEntry
	Report   *string
	sequence uint32
}

// Note anota un fallo.
func (o *Observed) Note(section string, e *Error) {
	code := "unavailable"
	switch e.Kind {
	case "conflict", "privacyConflict":
		code = "conflict"
	case "protected", "busy", "io":
		code = e.Kind
	}
	if o.sequence < math.MaxUint32 {
		o.sequence++
	}
	o.Events = append(o.Events, DiagnosticEntry{section, code, o.sequence})
	if len(o.Events) > EventLimit {
		o.Events = append(o.Events[:0], o.Events[len(o.Events)-EventLimit:]...)
	}
}
