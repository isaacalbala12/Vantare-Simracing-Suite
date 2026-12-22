// Captura pura de metadatos de sesión; el reloj de pared lo inyecta el dueño.

package flows

import (
	"math"
	"time"
	"unicode/utf8"

	"vantare/core/internal/domain"
	"vantare/core/internal/jsonx"
)

// SessionTag es la variante de SessionEvent.
type SessionTag uint8

const (
	SessionOpen SessionTag = iota
	SessionLap
	SessionClose
)

// SessionEvent es una orden de sesión para storage; solo valen los campos de su
// Tag además de Epoch y Session.
type SessionEvent struct {
	Tag     SessionTag
	Epoch   uint64
	Session uint64

	Kind, KindText, TrackName, Vehicle, ClassName string // Open
	StartedAtMs                                   uint64

	Car, Lap   uint32 // Lap (Car)
	OfficialMs *uint32
	SectorMs   []uint32

	EndedAtMs          uint64 // Close
	SimElapsedS        *float64
	FinalPosition      *uint32
	FinalClassPosition *uint32
	LapsCompleted      *uint32
	BestLapMs          *uint32
	EndReason          string
}

// command es la orden en el cable. Las claves salen ordenadas, como el mapa de
// serde_json.
func (e *SessionEvent) command() []any {
	m := map[string]any{"epoch": e.Epoch, "session": e.Session}
	switch e.Tag {
	case SessionOpen:
		m["kind"], m["kindText"], m["trackName"] = e.Kind, e.KindText, e.TrackName
		m["vehicle"], m["className"], m["startedAtMs"] = e.Vehicle, e.ClassName, e.StartedAtMs
		return []any{"session-open", m}
	case SessionLap:
		m["car"], m["lap"], m["officialMs"], m["sectorMs"] = e.Car, e.Lap, e.OfficialMs, e.SectorMs
		return []any{"lap", m}
	}
	m["endedAtMs"], m["simElapsedS"] = e.EndedAtMs, (*jsonx.F64)(e.SimElapsedS)
	m["finalPosition"], m["finalClassPosition"] = e.FinalPosition, e.FinalClassPosition
	m["lapsCompleted"], m["bestLapMs"], m["endReason"] = e.LapsCompleted, e.BestLapMs, e.EndReason
	return []any{"session-close", m}
}

func (e *SessionEvent) acknowledgment() []any {
	switch e.Tag {
	case SessionOpen:
		return []any{"ack-session", "open", e.Epoch, e.Session}
	case SessionLap:
		return []any{"ack-lap", e.Epoch, e.Session, e.Car, e.Lap}
	}
	return []any{"ack-session", "close", e.Epoch, e.Session}
}

func (e *SessionEvent) sameSession(o *SessionEvent) bool {
	return e.Epoch == o.Epoch && e.Session == o.Session
}

type optional[T any] struct {
	v  T
	ok bool
}

func some[T any](v T) optional[T] { return optional[T]{v, true} }

func (o optional[T]) pointer() *T {
	if !o.ok {
		return nil
	}
	v := o.v
	return &v
}

type activeSession struct {
	epoch, session uint64
	car            domain.CarID
	wallMs         uint64
	laps           optional[uint32]
	lastLap        optional[float64]
	pending        optional[uint32] // vuelta sin tiempo oficial todavía
	pendingSince   time.Duration
	position       optional[uint32]
	classPosition  optional[uint32]
	bestLap        optional[uint32]
	elapsed        optional[float64]
}

// SessionTracker saca las órdenes de sesión de las fotos.
type SessionTracker struct {
	active activeSession
	open   bool
}

// Observe añade a dst los eventos de esta foto y lo devuelve.
func (t *SessionTracker) Observe(dst []SessionEvent, s *domain.Snapshot, wallMs uint64) []SessionEvent {
	a := &t.active
	epoch, session := s.Epoch, uint64(s.State.Session.ID)
	if t.open && (a.epoch != epoch || a.session != session) {
		t.open = false
		dst = a.flushPending(dst)
		dst = append(dst, a.close(a.wallMs, "sessionChanged"))
	}
	car := s.State.PlayerCar()
	if car == nil {
		if t.open {
			a.updateSession(s, wallMs)
		}
		return dst
	}
	source := s.Origin.ReceivedAt
	if s.Origin.HasSourceTime {
		source = s.Origin.SourceTime
	}
	if !t.open {
		kind, text := "unknown", ""
		if q := s.State.Session.Kind; q.Level == domain.QualityReliable {
			switch q.Value.Tag {
			case domain.SessionKindPractice:
				kind = "practice"
			case domain.SessionKindQualifying:
				kind = "qualifying"
			case domain.SessionKindRace:
				kind = "race"
			case domain.SessionKindOther:
				kind, text = "other", bounded(q.Value.Other)
			}
		}
		class := ""
		if car.Class != nil {
			class = bounded(car.Class.Name)
		}
		track, _ := s.State.Session.TrackName.LastKnown()
		dst = append(dst, SessionEvent{
			Tag: SessionOpen, Epoch: epoch, Session: session, Kind: kind, KindText: text,
			TrackName: bounded(track), Vehicle: bounded(car.Vehicle), ClassName: class, StartedAtMs: wallMs,
		})
		*a = newActive(epoch, session, car, wallMs)
		t.open = true
	}
	if a.car != car.ID {
		dst = a.flushPending(dst)
		// El resumen sigue abierto y conserva el primer coche. El cierre y las
		// líneas base pertenecen ahora al último coche observado.
		*a = newActive(epoch, session, car, wallMs)
	}
	dst = a.observe(dst, car, source)
	a.updateSession(s, wallMs)
	return dst
}

// Finish cierra la sesión abierta porque el núcleo para.
func (t *SessionTracker) Finish(dst []SessionEvent, wallMs uint64) []SessionEvent {
	if !t.open {
		return dst
	}
	t.open = false
	dst = t.active.flushPending(dst)
	return append(dst, t.active.close(wallMs, "coreStopped"))
}

func newActive(epoch, session uint64, car *domain.Car, wallMs uint64) activeSession {
	a := activeSession{epoch: epoch, session: session, car: car.ID, wallMs: wallMs, lastLap: reliableTime(car.LastLapS)}
	if v, ok := car.Laps.LastKnown(); ok {
		a.laps = some(v)
	}
	return a
}

func (a *activeSession) updateSession(s *domain.Snapshot, wallMs uint64) {
	a.wallMs = wallMs
	if v, ok := s.State.Session.ElapsedS.LastKnown(); ok && v >= 0 && !math.IsInf(v, 1) {
		a.elapsed = some(v)
	}
}

func (a *activeSession) observe(dst []SessionEvent, car *domain.Car, source time.Duration) []SessionEvent {
	if laps, ok := car.Laps.LastKnown(); ok {
		if a.laps.ok && laps > a.laps.v {
			// Un salto del contador no inventa las vueltas no observadas.
			dst = a.flushPending(dst)
			a.pending, a.pendingSince = some(laps-1), source
		}
		a.laps = some(laps)
	}
	last := reliableTime(car.LastLapS)
	if a.pending.ok {
		if last.ok && last != a.lastLap {
			dst = append(dst, a.lapEvent(milliseconds(last.v).pointer(), sectors(car)))
			a.pending.ok = false
		} else if source-a.pendingSince >= 3*time.Second {
			dst = a.flushPending(dst)
		}
	}
	if last.ok {
		a.lastLap = last
	}
	if v, ok := car.Position.LastKnown(); ok {
		a.position = some(v)
	}
	if v, ok := car.ClassPosition.LastKnown(); ok {
		a.classPosition = some(v)
	}
	if v, ok := car.BestLapS.LastKnown(); ok {
		a.bestLap = optional[uint32]{}
		if v > 0 {
			a.bestLap = milliseconds(v)
		}
	}
	return dst
}

func (a *activeSession) lapEvent(official *uint32, sectors []uint32) SessionEvent {
	return SessionEvent{
		Tag: SessionLap, Epoch: a.epoch, Session: a.session, Car: uint32(a.car), Lap: a.pending.v,
		OfficialMs: official, SectorMs: sectors,
	}
}

func (a *activeSession) flushPending(dst []SessionEvent) []SessionEvent {
	if a.pending.ok {
		dst = append(dst, a.lapEvent(nil, nil))
		a.pending.ok = false
	}
	return dst
}

func (a *activeSession) close(wallMs uint64, reason string) SessionEvent {
	return SessionEvent{
		Tag: SessionClose, Epoch: a.epoch, Session: a.session, EndedAtMs: wallMs,
		SimElapsedS: a.elapsed.pointer(), FinalPosition: a.position.pointer(),
		FinalClassPosition: a.classPosition.pointer(), LapsCompleted: a.laps.pointer(),
		BestLapMs: a.bestLap.pointer(), EndReason: reason,
	}
}

func reliableTime(q domain.Quality[float64]) optional[float64] {
	if q.Level == domain.QualityReliable && milliseconds(q.Value).ok {
		return some(q.Value)
	}
	return optional[float64]{}
}

func milliseconds(seconds float64) optional[uint32] {
	ms := math.Round(seconds * 1000)
	if seconds >= 0 && ms >= 0 && ms <= math.MaxUint32 {
		return some(uint32(ms))
	}
	return optional[uint32]{}
}

func sectors(car *domain.Car) []uint32 {
	if len(car.LastSectorsS) == 0 || len(car.LastSectorsS) > 16 {
		return nil
	}
	out := make([]uint32, 0, len(car.LastSectorsS))
	for _, q := range car.LastSectorsS {
		t := reliableTime(q)
		if !t.ok {
			return nil
		}
		out = append(out, milliseconds(t.v).v)
	}
	return out
}

// bounded recorta a 256 bytes sin partir un carácter.
func bounded(s string) string {
	if len(s) <= 256 {
		return s
	}
	end := 256
	for !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}
