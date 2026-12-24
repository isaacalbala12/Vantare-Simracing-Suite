package domain

import "time"

const (
	StallLimit       = 500 * time.Millisecond
	SituationConfirm = 250 * time.Millisecond
)

// Reason es el motivo neutral de una transición de frescura.
type Reason uint8

const (
	ReasonWaiting Reason = iota
	ReasonAdvancing
	ReasonPaused
	ReasonAdapterStale
	ReasonAdapterStaleWithAdvance
	ReasonLost
	ReasonSilence
	ReasonPauseSilence
	ReasonDisconnected
	ReasonPlayerClockFrozen
)

func ReasonOfSource(state SourceState) Reason {
	switch state {
	case SourceStateLive:
		return ReasonAdvancing
	case SourceStatePaused:
		return ReasonPaused
	case SourceStateStale:
		return ReasonAdapterStale
	case SourceStateLost:
		return ReasonLost
	}
	return ReasonWaiting
}

var reasonTexts = [...]string{
	"sin sesión admitida",
	"reloj de fuente avanzando",
	"adaptador: pausa confirmada",
	"adaptador: fuente caducada",
	"adaptador: fuente caducada pese a un nuevo reloj de origen",
	"pipe sin actividad >=5000ms",
	"núcleo: origin.source_time sin avance >=500ms",
	"núcleo: confirmación de pausa ausente >=500ms",
	"adaptador desconectado; degradación inmediata",
	"adaptador: reloj del jugador sin avance >=500ms",
}

func (r Reason) Text() string { return reasonTexts[r] }

// PlayerClockFrozen: convención del adaptador, conserva datos del jugador ya
// caducados.
func PlayerClockFrozen(s *Snapshot) bool {
	return s.State.Capabilities.DriverInputs == CapabilityWithData
}
