package flows

import (
	"errors"
	"io/fs"
	"math"
	"slices"
	"syscall"

	"vantare/core/internal/domain"
)

const journalRetention = 256

type GapReason uint8

// Los valores son el código del cable.
const (
	GapCoreRestart GapReason = iota
	GapRetention
	GapInvalidCursor
	GapRecordingDisabled
)

// RecordingState y RecordingStatus: degradar la grabación no detiene fotos ni
// el journal volátil.
type RecordingState uint8

const (
	RecordingDisabled RecordingState = iota
	RecordingActive
	RecordingDegraded
)

// RecordingCause es el nombre en el cable de la causa de Degraded.
type RecordingCause string

const (
	CauseStorageFull      RecordingCause = "storage_full"
	CausePermissionDenied RecordingCause = "permission_denied"
	CauseNotFound         RecordingCause = "not_found"
	CauseInvalidData      RecordingCause = "invalid_data"
	CauseOther            RecordingCause = "other"
)

type RecordingStatus struct {
	State RecordingState
	Cause RecordingCause // solo con RecordingDegraded
}

func degraded(err error) RecordingStatus {
	cause := CauseOther
	var errno syscall.Errno
	switch {
	case errors.As(err, &errno) && (errno == 112 || errno == 39): // disco lleno
		cause = CauseStorageFull
	case errors.Is(err, fs.ErrPermission):
		cause = CausePermissionDenied
	case errors.Is(err, fs.ErrNotExist):
		cause = CauseNotFound
	case errors.Is(err, ErrInvalidData):
		cause = CauseInvalidData
	}
	return RecordingStatus{RecordingDegraded, cause}
}

// DeliveryTag es la variante de Delivery.
type DeliveryTag uint8

const (
	DeliveryNone DeliveryTag = iota
	DeliveryEvent
	// Frontera declarada: no deducir hechos a través de ella. En modo volátil
	// reconstruir desde la foto actual antes de reconocer la base.
	DeliveryGap
)

type Delivery struct {
	Tag      DeliveryTag
	Event    Event     // DeliveryEvent
	Reason   GapReason // DeliveryGap
	ResumeAt Cursor    // DeliveryGap
}

// Cursor es el que reconoce esta entrega.
func (d Delivery) Cursor() Cursor {
	if d.Tag == DeliveryGap {
		return d.ResumeAt
	}
	return d.Event.Cursor()
}

func eventDelivery(e Event) Delivery { return Delivery{Tag: DeliveryEvent, Event: e} }
func gapDelivery(reason GapReason, at Cursor) Delivery {
	return Delivery{Tag: DeliveryGap, Reason: reason, ResumeAt: at}
}

// Consumer es el estado del consumidor, fuera del núcleo. Sin Ack, Poll repite
// la entrega.
type Consumer struct {
	cursor  Cursor
	pending Delivery
}

func NewConsumer(cursor Cursor) *Consumer { return &Consumer{cursor: cursor} }

func (c *Consumer) Cursor() Cursor { return c.cursor }

// Poll puede leer disco con la grabación activa; ejecutar fuera de adquisición.
func (c *Consumer) Poll(j *Journal) (Delivery, error) {
	if c.pending.Tag == DeliveryNone {
		d, err := j.read(c.cursor)
		if err != nil {
			return Delivery{}, err
		}
		c.pending = d
	}
	return c.pending, nil
}

// Ack reconoce solo la entrega pendiente; sin entrega no avanza.
func (c *Consumer) Ack() {
	if c.pending.Tag != DeliveryNone {
		c.cursor, c.pending = c.pending.Cursor(), Delivery{}
	}
}

// Journal: un escritor y memoria acotada. Observe solo encola; Persist se llama
// fuera de adquisición. No es seguro entre goroutines.
type Journal struct {
	tail Cursor
	// start es el punto de arranque de esta época, tras el prefijo recuperado.
	start      Cursor
	retention  int
	events     []Event
	recording  *recording
	status     RecordingStatus
	lostBefore uint64
}

// NewJournal es el journal volátil del núcleo; start continúa el prefijo que
// confirmó quien graba.
func NewJournal(start Cursor) *Journal {
	return &Journal{tail: start, start: start, retention: journalRetention}
}

// OpenJournal abre o recupera la grabación de eventos; con path "" no abre ni
// crea ficheros. La base que devuelve Tail se entrega al núcleo.
func OpenJournal(epoch uint64, retention int, path string) (*Journal, error) {
	if retention <= 0 {
		return nil, errors.New("retención cero")
	}
	j := NewJournal(Cursor{Epoch: epoch})
	j.retention = retention
	if path == "" {
		return j, nil
	}
	rec, err := openRecording(path)
	if err != nil {
		return nil, err
	}
	if rec.hasLast && rec.last.Epoch >= epoch {
		rec.close()
		return nil, errors.New("época no creciente")
	}
	j.tail.Index, j.start.Index = rec.last.Index, rec.last.Index
	j.recording, j.status.State = rec, RecordingActive
	return j, nil
}

// Close suelta el fichero de grabación.
func (j *Journal) Close() {
	if j.recording != nil {
		j.recording.close()
	}
}

// Tail es la base coherente para un consumidor que reconstruye desde la foto.
func (j *Journal) Tail() Cursor { return j.tail }

// DurableCursor solo se confirma con sync, nunca por observar.
func (j *Journal) DurableCursor() (Cursor, bool) {
	if j.recording == nil {
		return Cursor{}, false
	}
	return j.recording.durable, j.recording.hasDurable
}

func (j *Journal) RecordingStatus() RecordingStatus { return j.status }

// SetRecording activa o desactiva (path "") fuera de adquisición. Activar tarde
// no persiste el tramo volátil anterior. Un solo fichero por journal.
func (j *Journal) SetRecording(path string) error {
	if path == "" {
		j.status = RecordingStatus{}
		return nil
	}
	if j.recording != nil {
		if j.recording.path != path {
			return errors.New("un solo fichero de recording por journal")
		}
		if j.status.State == RecordingActive {
			return nil
		}
	}
	rec, err := openRecording(path)
	if err == nil {
		if err = rec.begin(j.tail); err != nil {
			rec.close()
		}
	}
	if err != nil {
		j.status = degraded(err)
		return err
	}
	j.Close()
	j.recording, j.status = rec, RecordingStatus{State: RecordingActive}
	return nil
}

// Persist escribe la cola y confirma durabilidad. Sin grabación no hace nada.
// Un error de disco deja la grabación degradada; el núcleo sigue.
func (j *Journal) Persist() error {
	switch j.status.State {
	case RecordingDisabled:
		return nil
	case RecordingDegraded:
		return errors.New("recording degradado; reactivar explícitamente")
	}
	if j.recording == nil {
		return nil
	}
	if err := j.recording.persist(j.events); err != nil {
		j.status = degraded(err)
		return err
	}
	return nil
}

// Observe encola los hechos entre dos fotos consecutivas. En el camino de cada
// foto: no reserva memoria.
func (j *Journal) Observe(previous, next *domain.Snapshot) {
	if previous.Sequence == 0 || previous.Epoch != next.Epoch {
		return
	}
	a, b := &previous.State, &next.State
	if a.SourceState != b.SourceState {
		j.fact(next, FactKind{Tag: FactSourceChanged, SourceBefore: a.SourceState, SourceAfter: b.SourceState})
	}
	if a.Session.ID != b.Session.ID {
		j.fact(next, FactKind{Tag: FactSessionChanged, Previous: a.Session.ID})
		return
	}
	if a.Session.State.Level == domain.QualityReliable && b.Session.State.Level == domain.QualityReliable &&
		a.Session.State.Value != b.Session.State.Value {
		j.fact(next, FactKind{Tag: FactSessionStateChanged, StateBefore: a.Session.State.Value, StateAfter: b.Session.State.Value})
	}
	if a.SourceState != domain.SourceStateLive || b.SourceState != domain.SourceStateLive {
		return
	}
	if a.Flags.Level == domain.QualityReliable && b.Flags.Level == domain.QualityReliable {
		j.flags(next, a.Flags.Value, b.Flags.Value, false)
		j.flags(next, b.Flags.Value, a.Flags.Value, true)
	}
	before, after := a.PlayerCar(), b.PlayerCar()
	if before == nil || after == nil || before.ID != after.ID {
		return
	}
	if x, y := before.Laps, after.Laps; x.Level == domain.QualityReliable && y.Level == domain.QualityReliable &&
		x.Value != math.MaxUint32 && x.Value+1 == y.Value {
		j.fact(next, FactKind{Tag: FactLapCompleted, Car: after.ID, Completed: y.Value})
	}
	if x, y := before.InPits, after.InPits; x.Level == domain.QualityReliable && y.Level == domain.QualityReliable &&
		x.Value != y.Value {
		j.push(PitOf(PitEvent{
			Sequence: next.Sequence, Session: next.State.Session.ID, Car: after.ID,
			WasInPits: x.Value, InPits: y.Value,
		}))
	}
}

// flags anota las banderas de from que no están en other.
func (j *Journal) flags(next *domain.Snapshot, from, other []domain.Flag, active bool) {
	for _, flag := range from {
		if slices.Contains(other, flag) {
			continue
		}
		if signal, ok := FlagSignalOf(flag.Kind); ok {
			j.fact(next, FactKind{Tag: FactFlagChanged, Flag: signal, Scope: flag.Scope, Active: active})
		}
	}
}

func (j *Journal) fact(next *domain.Snapshot, kind FactKind) {
	j.push(FactOf(Fact{Sequence: next.Sequence, Session: next.State.Session.ID, Kind: kind}))
}

func (j *Journal) push(e Event) {
	if j.tail.Index >= math.MaxUint64-1 {
		j.status = RecordingStatus{RecordingDegraded, CauseInvalidData}
		return
	}
	j.tail.Index++
	e.setCursor(j.tail)
	if len(j.events) == j.retention {
		j.events = j.events[:copy(j.events, j.events[1:])]
	}
	j.events = append(j.events, e)
}

// Retained es una copia acotada para el corte del dueño de E/S; pedirla solo si
// cambia Tail.
func (j *Journal) Retained() []Event { return slices.Clone(j.events) }

var errCut = invalidData("corte de eventos discontinuo")

// replicate copia las identidades ya asignadas por Core. No genera hechos.
func (j *Journal) replicate(tail Cursor, ring []Event) error {
	if tail.Epoch != j.tail.Epoch || tail.Index < j.tail.Index || tail.Index == math.MaxUint64 {
		return errCut
	}
	if tail == j.tail {
		return nil
	}
	if len(ring) == 0 || ring[len(ring)-1].Cursor() != tail {
		return errCut
	}
	for i, e := range ring {
		if err := e.validate(); err != nil {
			return err
		}
		if e.Cursor().Epoch != tail.Epoch || (i > 0 && ring[i-1].Cursor().Index+1 != e.Cursor().Index) {
			return errCut
		}
	}
	pending := ring
	for len(pending) > 0 && pending[0].Cursor().Index <= j.tail.Index {
		pending = pending[1:]
	}
	if len(pending) > 0 && j.tail.Index+1 != pending[0].Cursor().Index {
		j.events = j.events[:0]
		j.tail.Index = pending[0].Cursor().Index - 1
		j.lostBefore = j.tail.Index
		if j.status.State == RecordingActive {
			j.status = RecordingStatus{RecordingDegraded, CauseInvalidData}
		}
	}
	for _, e := range pending {
		j.push(e)
	}
	if j.tail != tail {
		return errCut
	}
	return nil
}

func (j *Journal) retainedNext(index uint64) (Event, bool) {
	for _, e := range j.events {
		if e.Cursor().Index == index+1 {
			return e, true
		}
	}
	return Event{}, false
}

func (j *Journal) read(cursor Cursor) (Delivery, error) {
	// En el núcleo vivo también se recuperan tramos no grabados aún retenidos.
	// Las bases de disco solo saltan huecos ya perdidos.
	if cursor.Epoch == j.tail.Epoch {
		if e, ok := j.retainedNext(cursor.Index); ok {
			return eventDelivery(e), nil
		}
	}
	// Un cursor de una época anterior puede recuperar su prefijo durable.
	if j.recording != nil {
		d, valid, err := j.recording.read(cursor, j.start)
		if err != nil || d.Tag != DeliveryNone {
			return d, err
		}
		if !valid && cursor.Epoch != j.tail.Epoch {
			return gapDelivery(GapInvalidCursor, j.tail), nil
		}
	}
	if cursor.Epoch != j.tail.Epoch {
		// La grabación permite recuperar también la cola nueva. El modo volátil
		// reconstruye desde la foto actual y salta a su base.
		at := j.tail
		if j.recording != nil {
			at = j.start
		}
		return gapDelivery(GapCoreRestart, at), nil
	}
	if cursor.Index < j.start.Index || cursor.Index > j.tail.Index {
		return gapDelivery(GapInvalidCursor, j.tail), nil
	}
	if cursor.Index < j.lostBefore {
		return gapDelivery(GapRetention, j.tail), nil
	}
	if cursor == j.tail {
		return Delivery{}, nil
	}
	return gapDelivery(GapRetention, j.tail), nil
}
