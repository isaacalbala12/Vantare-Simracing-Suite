// Package engineer es el consumidor de fotos y hechos del núcleo: avisos,
// spotter, radio y voz local. No lee simuladores ni sintetiza voz.
package engineer

import (
	"errors"

	"vantare/core/internal/domain"
	"vantare/core/internal/flows"
)

// Frame es un corte del núcleo: foto, cola del journal y, si la hay, una entrega.
type Frame struct {
	Snapshot domain.Snapshot
	Tail     flows.Cursor
	Delivery flows.Delivery // Tag DeliveryNone: sin entrega
}

func (f *Frame) validate() error {
	if f.Tail.Epoch != f.Snapshot.Epoch || f.Tail.Index == ^uint64(0) {
		return errors.New("foto y cola no comparten época")
	}
	if f.Delivery.Tag == flows.DeliveryNone {
		return nil
	}
	cursor := f.Delivery.Cursor()
	if cursor.Epoch > f.Tail.Epoch || cursor.Index > f.Tail.Index {
		return errors.New("entrega supera la cola")
	}
	if f.Delivery.Tag == flows.DeliveryEvent {
		event := f.Delivery.Event
		if cursor.Index == 0 || event.Sequence() == 0 || !event.IsFact && event.Pit.WasInPits == event.Pit.InPits ||
			cursor.Epoch == f.Snapshot.Epoch && event.Sequence() > f.Snapshot.Sequence {
			return errors.New("evento fuera del corte")
		}
	}
	return nil
}

// Applied es lo nuevo de un Frame.
type Applied struct {
	Event    *flows.PitEvent
	Fact     *flows.Fact
	Gap      *flows.GapReason
	Baseline bool
}

// Engineer guarda el cursor confirmado y la última foto.
type Engineer struct {
	cursor   *flows.Cursor
	revision *[2]uint64 // época y secuencia de la última foto
}

// Resume parte del punto de control guardado.
func Resume(checkpoint string) (*Engineer, error) {
	cursor, err := LoadCursor(checkpoint)
	if err != nil {
		return nil, err
	}
	return &Engineer{cursor: cursor}, nil
}

// Cursor es el reconocido; nil si aún no hay base.
func (e *Engineer) Cursor() *flows.Cursor {
	if e.cursor == nil {
		return nil
	}
	c := *e.cursor
	return &c
}

// Apply guarda el punto de control antes de confirmar: un fallo no adelanta ni
// la memoria ni el cursor. El cursor garantiza no repetir el hecho, no que el
// audio suene exactamente una vez si el proceso muere entre guardar y sonar.
func (e *Engineer) Apply(frame *Frame, checkpoint string) (Applied, error) {
	var result Applied
	if err := frame.validate(); err != nil {
		return result, err
	}
	revision := [2]uint64{frame.Snapshot.Epoch, frame.Snapshot.Sequence}
	if p := e.revision; p != nil && (p[0] > revision[0] || p[0] == revision[0] && p[1] > revision[1]) {
		return result, errors.New("foto retrocede")
	}
	var next flows.Cursor
	switch frame.Delivery.Tag {
	case flows.DeliveryEvent:
		event := frame.Delivery.Event
		incoming := event.Cursor()
		if e.cursor == nil {
			return result, errors.New("falta base inicial")
		}
		cursor := *e.cursor
		if cursor.Epoch == incoming.Epoch && incoming.Index <= cursor.Index {
			next = cursor // Reentrega atrasada: se confirma el actual, sin retroceder.
			break
		}
		if cursor.Epoch != incoming.Epoch || cursor.Index+1 != incoming.Index || cursor.Index == ^uint64(0) {
			return result, errors.New("evento sin continuidad")
		}
		if event.IsFact {
			result.Fact = &event.Fact
		} else {
			result.Event = &event.Pit
		}
		next = incoming
	case flows.DeliveryGap:
		reason := frame.Delivery.Reason
		result.Gap, result.Baseline, next = &reason, true, frame.Delivery.ResumeAt
	default:
		if e.cursor != nil && *e.cursor != frame.Tail {
			return result, errors.New("faltan eventos o hueco")
		}
		result.Baseline, next = e.revision == nil, frame.Tail
	}
	if e.cursor == nil || *e.cursor != next {
		if err := saveCursor(checkpoint, next); err != nil {
			return Applied{}, err
		}
	}
	e.cursor, e.revision = &next, &revision
	return result, nil
}
