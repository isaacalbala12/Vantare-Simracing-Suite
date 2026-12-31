// Package engineer es el consumidor de fotos y hechos del núcleo: avisos,
// spotter, radio y voz local. No lee simuladores ni sintetiza voz.
package engineer

import (
	"errors"
	"time"

	"vantare/core/internal/flows"
)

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
	// seen es la cola al arrancar: lo que ya estaba en ella se da por visto sin
	// decirlo. Tras una reconexión manda la antigüedad, que mide la radio.
	seen flows.Cursor

	// Unsaved, si está, hace que un punto de control que no se puede guardar no
	// detenga el consumo: se avanza en memoria y se reintenta. Recibe el primer
	// fallo y, al recuperarse, nil.
	Unsaved func(error)
	pending bool // el disco va por detrás de la memoria
	retryAt time.Time
}

// Resume parte del punto de control guardado. Uno dañado cuenta como ninguno: se
// toma base nueva, sin repetir avisos, en vez de no volver a arrancar nunca.
func Resume(checkpoint string) (*Engineer, error) {
	cursor, err := LoadCursor(checkpoint)
	if err != nil && !errors.Is(err, errDamagedCheckpoint) {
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

// Apply recibe un frame ya validado por el códec de flows. Guarda el punto de
// control antes de confirmar: sin Unsaved, un fallo no adelanta ni la memoria
// ni el cursor. El cursor garantiza no repetir el hecho, no que el
// audio suene exactamente una vez si el proceso muere entre guardar y sonar.
func (e *Engineer) Apply(frame *flows.Frame, checkpoint string) (Applied, error) {
	var result Applied
	revision := [2]uint64{frame.Snapshot.Epoch, frame.Snapshot.Sequence}
	if p := e.revision; p != nil && (p[0] > revision[0] || p[0] == revision[0] && p[1] > revision[1]) {
		return result, errors.New("foto retrocede")
	}
	seen := e.seen
	if e.revision == nil {
		seen = frame.Tail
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
		switch {
		case incoming.Epoch == seen.Epoch && incoming.Index <= seen.Index:
		case event.IsFact:
			result.Fact = &event.Fact
		default:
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
	if e.cursor == nil || *e.cursor != next || e.pending && !time.Now().Before(e.retryAt) {
		if err := e.save(checkpoint, next); err != nil {
			return Applied{}, err
		}
	}
	e.cursor, e.revision, e.seen = &next, &revision, seen
	return result, nil
}

func (e *Engineer) save(checkpoint string, cursor flows.Cursor) error {
	err := saveCursor(checkpoint, cursor)
	if e.Unsaved == nil {
		return err
	}
	if (err != nil) != e.pending {
		e.Unsaved(err)
	}
	e.pending, e.retryAt = err != nil, time.Now().Add(time.Second)
	return nil
}
