package domain

import (
	"errors"
	"time"
)

// ErrDisconnected: la fuente no está disponible. Recuperable.
var ErrDisconnected = errors.New("fuente desconectada")

// RejectedError: la fuente entregó datos que el adaptador no admite
// (AdapterError::Rejected).
type RejectedError string

func (e RejectedError) Error() string { return "dato rechazado: " + string(e) }

// Adapter es el contrato entre un simulador y el núcleo (ADR 0099 §1).
type Adapter interface {
	// Poll lee sin bloquear; false = nada nuevo. now es el reloj monotónico del
	// núcleo y se copia en Origin.ReceivedAt. Los errores son ErrDisconnected o
	// RejectedError.
	Poll(now time.Duration) (Observation, bool, error)
	// FreshnessDetail es un diagnóstico local opcional; "" = ninguno.
	FreshnessDetail(s *Snapshot) string
	// NextPoll es el próximo instante útil en el reloj de Poll; false = sondear.
	NextPoll() (time.Duration, bool)
}
