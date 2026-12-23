// Hechos neutrales confirmados por el núcleo, no por diferencias en IPC. Un
// journal, un índice: v1 boxes y v3 hechos adicionales comparten cursor.

package flows

import (
	"math"

	"vantare/core/internal/domain"
)

// Cursor es el último evento reconocido. Index es del journal; no es la
// secuencia de foto.
type Cursor struct{ Epoch, Index uint64 }

// PitEvent es un cambio observado, nunca inferido a través de un dato ausente.
type PitEvent struct {
	Cursor    Cursor
	Sequence  uint64
	Session   domain.SessionID
	Car       domain.CarID
	WasInPits bool
	InPits    bool
}

// FlagSignal son las banderas conocidas. El texto de Other sigue íntegro en la
// foto; Engineer no lo interpreta.
type FlagSignal uint8

const (
	FlagSignalGreen FlagSignal = iota
	FlagSignalYellow
	FlagSignalBlue
	FlagSignalRed
	FlagSignalWhite
	FlagSignalBlack
	FlagSignalCheckered
)

// FlagSignalOf devuelve false para Other.
func FlagSignalOf(kind domain.FlagKind) (FlagSignal, bool) {
	if kind.Tag > domain.FlagKindCheckered {
		return 0, false
	}
	// Mismo orden que FlagKindTag.
	return FlagSignal(kind.Tag), true
}

// FactTag es la variante de FactKind; el valor es su código en disco y cable.
type FactTag uint8

const (
	FactLapCompleted FactTag = iota
	FactFlagChanged
	FactSessionChanged
	FactSessionStateChanged
	FactSourceChanged
)

// FactKind es un hecho; solo se usan los campos de su Tag.
type FactKind struct {
	Tag          FactTag
	Car          domain.CarID        // LapCompleted
	Completed    uint32              // LapCompleted
	Flag         FlagSignal          // FlagChanged
	Scope        domain.FlagScope    // FlagChanged
	Active       bool                // FlagChanged
	Previous     domain.SessionID    // SessionChanged
	StateBefore  domain.SessionState // SessionStateChanged
	StateAfter   domain.SessionState
	SourceBefore domain.SourceState // SourceChanged
	SourceAfter  domain.SourceState
}

// Fact es un hecho del journal que no es de boxes.
type Fact struct {
	Cursor   Cursor
	Sequence uint64
	Session  domain.SessionID
	Kind     FactKind
}

// Event es PitEvent o Fact según IsFact.
type Event struct {
	IsFact bool
	Pit    PitEvent
	Fact   Fact
}

// PitOf y FactOf envuelven cada variante.
func PitOf(e PitEvent) Event { return Event{Pit: e} }
func FactOf(f Fact) Event    { return Event{IsFact: true, Fact: f} }

func (e Event) Cursor() Cursor {
	if e.IsFact {
		return e.Fact.Cursor
	}
	return e.Pit.Cursor
}

func (e Event) Sequence() uint64 {
	if e.IsFact {
		return e.Fact.Sequence
	}
	return e.Pit.Sequence
}

func (e *Event) setCursor(c Cursor) {
	if e.IsFact {
		e.Fact.Cursor = c
	} else {
		e.Pit.Cursor = c
	}
}

var errFact = invalidData("hecho de journal inválido")

func (e Event) validate() error {
	c := e.Cursor()
	ok := c.Index != 0 && c.Index != math.MaxUint64 && e.Sequence() != 0
	if !e.IsFact {
		ok = ok && e.Pit.WasInPits != e.Pit.InPits
	} else {
		switch k := e.Fact.Kind; k.Tag {
		case FactLapCompleted:
			ok = ok && k.Completed > 0
		case FactSessionChanged:
			ok = ok && k.Previous != e.Fact.Session
		case FactSessionStateChanged:
			ok = ok && k.StateBefore != k.StateAfter
		case FactSourceChanged:
			ok = ok && k.SourceBefore != k.SourceAfter
		}
	}
	if !ok {
		return errFact
	}
	return nil
}

// Códigos en disco y cable de SourceState, fijados por el contrato v3 y
// distintos del orden del modelo.
var sourceCodes = [...]domain.SourceState{
	domain.SourceStateWaiting, domain.SourceStateLive, domain.SourceStateStale,
	domain.SourceStateLost, domain.SourceStatePaused,
}

func sourceCode(s domain.SourceState) int {
	for code, state := range sourceCodes {
		if state == s {
			return code
		}
	}
	return 0
}

// record es el registro en disco y, para los hechos, el del cable.
func (e Event) record() []any {
	if !e.IsFact {
		p := e.Pit
		return []any{1, p.Cursor.Index, p.Cursor.Epoch, p.Sequence, p.Session, p.Car, p.WasInPits, p.InPits}
	}
	f := e.Fact
	k := f.Kind
	var kind []any
	switch k.Tag {
	case FactLapCompleted:
		kind = []any{0, k.Car, k.Completed}
	case FactFlagChanged:
		var scope []any
		switch k.Scope.Tag {
		case domain.FlagScopeSector:
			scope = []any{1, k.Scope.Sector}
		case domain.FlagScopeCar:
			scope = []any{2, k.Scope.Car}
		default:
			scope = []any{0}
		}
		kind = []any{1, k.Flag, scope, k.Active}
	case FactSessionChanged:
		kind = []any{2, k.Previous}
	case FactSessionStateChanged:
		kind = []any{3, k.StateBefore, k.StateAfter}
	case FactSourceChanged:
		kind = []any{4, sourceCode(k.SourceBefore), sourceCode(k.SourceAfter)}
	}
	return []any{3, f.Cursor.Index, f.Cursor.Epoch, f.Sequence, f.Session, kind}
}

func decodeEvent(v any) (Event, error) {
	a, _ := v.([]any)
	var r reader
	var e Event
	var version uint64
	if len(a) > 0 {
		version, _ = u64(a[0])
	}
	switch {
	case len(a) == 8 && version == 1:
		e = r.pit(Cursor{Index: r.u64(a[1]), Epoch: r.u64(a[2])}, a[3:])
	case len(a) == 6 && version == 3:
		e = FactOf(Fact{
			Cursor:   Cursor{Index: r.u64(a[1]), Epoch: r.u64(a[2])},
			Sequence: r.u64(a[3]),
			Session:  domain.SessionID(r.u64(a[4])),
			Kind:     decodeFactKind(&r, a[5]),
		})
	default:
		return Event{}, errFact
	}
	if r.bad {
		return Event{}, errFact
	}
	return e, e.validate()
}

func (r *reader) pit(cursor Cursor, fields []any) Event {
	return PitOf(PitEvent{
		Cursor: cursor, Sequence: r.u64(fields[0]), Session: domain.SessionID(r.u64(fields[1])),
		Car: domain.CarID(r.upTo(fields[2], math.MaxUint32)), WasInPits: r.bool(fields[3]), InPits: r.bool(fields[4]),
	})
}

func decodeFactKind(r *reader, v any) (k FactKind) {
	a, _ := v.([]any)
	code := uint64(math.MaxUint64)
	if len(a) > 0 {
		if n, ok := u64(a[0]); ok {
			code = n
		}
	}
	switch {
	case len(a) == 3 && code == 0:
		k = FactKind{Tag: FactLapCompleted, Car: domain.CarID(r.upTo(a[1], math.MaxUint32)), Completed: uint32(r.upTo(a[2], math.MaxUint32))}
	case len(a) == 4 && code == 1:
		k = FactKind{Tag: FactFlagChanged, Flag: FlagSignal(r.upTo(a[1], 6)), Scope: decodeScope(r, a[2]), Active: r.bool(a[3])}
	case len(a) == 2 && code == 2:
		k = FactKind{Tag: FactSessionChanged, Previous: domain.SessionID(r.u64(a[1]))}
	case len(a) == 3 && code == 3:
		k = FactKind{Tag: FactSessionStateChanged, StateBefore: domain.SessionState(r.upTo(a[1], 3)), StateAfter: domain.SessionState(r.upTo(a[2], 3))}
	case len(a) == 3 && code == 4:
		k = FactKind{Tag: FactSourceChanged, SourceBefore: sourceCodes[min(r.upTo(a[1], 4), 4)], SourceAfter: sourceCodes[min(r.upTo(a[2], 4), 4)]}
	default:
		r.bad = true
	}
	return k
}

func decodeScope(r *reader, v any) (s domain.FlagScope) {
	a, _ := v.([]any)
	code, ok := uint64(0), false
	if len(a) > 0 {
		code, ok = u64(a[0])
	}
	switch {
	case ok && len(a) == 1 && code == 0:
		s = domain.FlagScope{Tag: domain.FlagScopeSession}
	case ok && len(a) == 2 && code == 1:
		s = domain.FlagScope{Tag: domain.FlagScopeSector, Sector: uint8(r.upTo(a[1], math.MaxUint8))}
	case ok && len(a) == 2 && code == 2:
		s = domain.FlagScope{Tag: domain.FlagScopeCar, Car: domain.CarID(r.upTo(a[1], math.MaxUint32))}
	default:
		r.bad = true
	}
	return s
}
