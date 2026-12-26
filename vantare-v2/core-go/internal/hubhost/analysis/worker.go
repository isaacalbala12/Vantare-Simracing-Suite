package analysis

import (
	"context"
	"encoding/json"
	"log"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"sync/atomic"
	"time"
	"vantare/core/internal/guard"

	"vantare/core/internal/hubhost/module"
)

const maxOfficialLaps = 8192

// hostError traduce un fallo de lectura a lo que ve la interfaz.
func hostError(err error) *module.Error {
	kind := code(err)
	if kind == IO {
		kind = Unreadable
	}
	return &module.Error{Kind: string(kind)}
}

func catalogError(err error) *module.Error {
	if code(err) == Limit {
		return &module.Error{Kind: "analysisTooMany"}
	}
	return hostError(err)
}

func failure(kind ErrorCode) *module.Error { return &module.Error{Kind: string(kind)} }

// SignalView es un canal de una vuelta, como lo ve la interfaz: los números
// salen como los escribe serde.
type SignalView struct {
	Reliable    uint32       `json:"reliable"`
	Estimated   uint32       `json:"estimated"`
	Stale       uint32       `json:"stale"`
	Unavailable uint32       `json:"unavailable"`
	Min         *json.Number `json:"min" strict:"required"`
	Mean        *json.Number `json:"mean" strict:"required"`
	Max         *json.Number `json:"max" strict:"required"`
}

func signalView(s Signal) SignalView {
	optional := func(v *float64) *json.Number {
		if v == nil {
			return nil
		}
		n := number(*v)
		return &n
	}
	return SignalView{s.Reliable, s.Estimated, s.Stale, s.Unavailable, optional(s.Min), optional(s.Mean), optional(s.Max)}
}

// LapView es una vuelta abierta, como la ve la interfaz.
type LapView struct {
	Index           uint32     `json:"index"`
	Lap             uint32     `json:"lap"`
	Car             uint32     `json:"car"`
	Sealed          bool       `json:"sealed"`
	Gap             bool       `json:"gap"`
	Samples         uint32     `json:"samples"`
	LapTimeApproxMs *uint32    `json:"lapTimeApproxMs" strict:"required"`
	Session         *uint32    `json:"session" strict:"required"`
	LapTimeMs       *uint32    `json:"lapTimeMs" strict:"required"`
	SectorsMs       *[]uint32  `json:"sectorsMs" strict:"required"`
	Speed           SignalView `json:"speed"`
	Throttle        SignalView `json:"throttle"`
	Brake           SignalView `json:"brake"`
}

// SessionView es una sesión, como la ve la interfaz.
type SessionView struct {
	Index                uint32            `json:"index"`
	Kind                 SessionKind       `json:"kind"`
	KindText             *string           `json:"kindText" strict:"required"`
	TrackName            *string           `json:"trackName" strict:"required"`
	Vehicle              *string           `json:"vehicle" strict:"required"`
	ClassName            *string           `json:"className" strict:"required"`
	StartedAtMs          uint64            `json:"startedAtMs"`
	EndedAtMs            *uint64           `json:"endedAtMs" strict:"required"`
	Sealed               bool              `json:"sealed"`
	EndReason            *SessionEndReason `json:"endReason" strict:"required"`
	PositionAtClose      *uint32           `json:"positionAtClose" strict:"required"`
	ClassPositionAtClose *uint32           `json:"classPositionAtClose" strict:"required"`
	LapsCompleted        *uint32           `json:"lapsCompleted" strict:"required"`
	BestLapMs            *uint32           `json:"bestLapMs" strict:"required"`
}

type inspectReply struct {
	State           string        `json:"state"` // complete, unconfirmed, locked, incompatible, unreadable
	Laps            uint32        `json:"laps"`
	BestLapApproxMs *uint32       `json:"bestLapApproxMs,omitempty"`
	Sessions        []SessionView `json:"sessions"`
}

type openReply struct {
	Session        string        `json:"session"`
	Watermark      string        `json:"watermark"`
	Finished       bool          `json:"finished"`
	Attempted      string        `json:"attempted"`
	Total          string        `json:"total"`
	LostBlocks     string        `json:"lostBlocks"`
	LostTailBlocks string        `json:"lostTailBlocks"`
	LossCause      *LossCause    `json:"lossCause,omitempty"`
	Laps           []LapView     `json:"laps"`
	Sessions       []SessionView `json:"sessions"`
}

type closeReply struct{}

// validSectors: exactamente tres sectores mayores que cero que sumen el tiempo
// oficial con 2 ms de margen de redondeo.
func validSectors(lapMs *uint32, sectors *[]uint32) *[]uint32 {
	if lapMs == nil || sectors == nil || len(*sectors) != 3 || slices.Contains(*sectors, 0) {
		return nil
	}
	s := *sectors
	sum := uint64(s[0]) + uint64(s[1]) + uint64(s[2])
	if max(sum, uint64(*lapMs))-min(sum, uint64(*lapMs)) > 2 {
		return nil
	}
	return sectors
}

func projectSessions(rows []SessionSummary) ([]SessionView, *module.Error) {
	const maxSafe = 1<<53 - 1
	nonEmpty := func(s boundedText) *string {
		if s == "" {
			return nil
		}
		return (*string)(&s)
	}
	out := make([]SessionView, len(rows))
	for i, r := range rows {
		if r.StartedAtMs > maxSafe || r.EndedAtMs != nil && *r.EndedAtMs > maxSafe {
			return nil, failure(Unreadable)
		}
		out[i] = SessionView{uint32(i), r.Kind, nonEmpty(r.KindText), nonEmpty(r.TrackName), nonEmpty(r.Vehicle),
			nonEmpty(r.ClassName), r.StartedAtMs, r.EndedAtMs, r.Sealed, r.EndReason, r.FinalPosition,
			r.FinalClassPosition, r.LapsCompleted, r.BestLapMs}
	}
	return out, nil
}

func approxMs(lap *Lap) *uint32 {
	s := lap.LapTimeApproxS()
	if s == nil {
		return nil
	}
	ms := math.Round(*s * 1000)
	if !(ms >= 0 && ms <= math.MaxUint32) {
		return nil
	}
	v := uint32(ms)
	return &v
}

// job es una orden para el trabajador. answered y method son solo del módulo.
type job struct {
	// ours: si está ocupada, la tiene Vantare.
	ours     bool
	id       uint32
	method   string
	kind     string // inspect, open, compare, close
	token    string // inspect: la fila; open: la sesión nueva
	path     string
	created  int64
	a, b     uint32
	cancel   context.Context
	stop     context.CancelFunc
	deadline time.Time
	answered bool
	// long: la grabación tiene vueltas que resumir aquí y el plazo se alarga.
	long atomic.Bool
}

func (j *job) until() time.Time {
	if j.long.Load() {
		return j.deadline.Add(longTimeout - jobTimeout)
	}
	return j.deadline
}

// opening: cancelar o fallar invalida la sesión abierta.
func (j *job) opening() bool { return j.kind == "open" || j.kind == "compare" }

func (j *job) check() *module.Error {
	if j.cancel.Err() != nil {
		return failure(Cancelled)
	}
	if !time.Now().Before(j.until()) {
		return failure(Deadline)
	}
	return nil
}

type result struct {
	id      uint32
	payload any
	err     *module.Error
}

type cached struct {
	stamp fileStamp
	reply inspectReply
}

// worker es la única goroutine que toca un Reader.
type worker struct {
	helper   string
	jobs     chan *job
	results  chan result
	reset    atomic.Bool
	wake     chan struct{}
	quit     chan struct{}
	finished chan struct{}
	// Solo de la goroutine.
	reader *Reader
	cache  map[string]cached
}

func startWorker(helper string) *worker {
	w := &worker{helper: helper, jobs: make(chan *job, 1), results: make(chan result, 1), wake: make(chan struct{}, 1),
		quit: make(chan struct{}), finished: make(chan struct{}), cache: map[string]cached{}}
	guard.Go("análisis", w.run)
	return w
}

// forget suelta el lector y la caché.
func (w *worker) forget() {
	w.reset.Store(true)
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *worker) close() {
	close(w.quit)
	select {
	case <-w.finished:
	case <-time.After(250 * time.Millisecond):
		log.Print("host-analysis: shutdown exceeded 250 ms; abandoning worker after cancellation")
	}
}

func (w *worker) drop() {
	if w.reader != nil {
		w.reader.Close()
		w.reader = nil
	}
}

func (w *worker) run() {
	defer close(w.finished)
	defer close(w.results)
	defer w.drop()
	for {
		var cancelled <-chan struct{}
		if w.reader != nil {
			cancelled = w.reader.cancel.Done()
		}
		var next *job
		select {
		case <-w.quit:
			return
		case <-cancelled:
			w.drop()
		case <-w.wake:
		case next = <-w.jobs:
		}
		if w.reset.Swap(false) {
			w.drop()
			clear(w.cache)
		}
		if next == nil {
			continue
		}
		out := result{id: next.id, err: failure(Cancelled)}
		if next.cancel.Err() == nil {
			out.payload, out.err = w.execute(next)
			if next.cancel.Err() != nil {
				if next.opening() {
					w.drop()
				}
				out.payload, out.err = nil, failure(Cancelled)
			}
		}
		select {
		case w.results <- out:
		default:
			return
		}
	}
}

func (w *worker) execute(j *job) (any, *module.Error) {
	switch j.kind {
	case "compare":
		return w.compare(j)
	case "close":
		w.drop()
		return closeReply{}, nil
	case "inspect":
		return w.inspect(j)
	}
	return w.open(j)
}

// read abre la grabación y lee vueltas y sesiones; el Reader queda del llamante.
func (w *worker) read(j *job) (*Reader, Summary, []SessionSummary, *module.Error) {
	paths, err := Recordings(filepath.Dir(j.path))
	if err != nil {
		return nil, Summary{}, nil, catalogError(err)
	}
	if !slices.Contains(paths, j.path) {
		return nil, Summary{}, nil, failure(Changed)
	}
	var summary Summary
	var sessions []SessionSummary
	reader, err := Open(j.cancel, w.helper, j.path, j.until())
	if err == nil {
		if reader.stamp.created != j.created {
			err = fail(Changed, "Recording replaced before opening")
		}
		if err == nil {
			summary, err = reader.Summaries(j.until())
		}
		if err == nil {
			sessions, err = reader.Sessions(j.until())
		}
		if err != nil {
			reader.Close()
		}
	}
	if err != nil {
		if j.ours && code(err) == Locked {
			err = fail(Closing, "La grabación se está terminando de guardar")
		}
		log.Printf("host-analysis: %s: %v", code(err), err)
		return nil, Summary{}, nil, hostError(err)
	}
	return reader, summary, sessions, nil
}

func (w *worker) inspect(j *job) (any, *module.Error) {
	before, err := stampOf(j.path)
	if err != nil {
		return nil, hostError(err)
	}
	if before.created != j.created {
		return nil, failure(Changed)
	}
	if c, ok := w.cache[j.token]; ok && c.stamp == before {
		return c.reply, nil
	}
	// Un lector temporal usa la cancelación de esta orden, nunca la de la sesión.
	reader, summary, sessions, failed := w.read(j)
	reply := inspectReply{Sessions: []SessionView{}}
	if failed == nil && !reader.timed {
		var official map[lapKey]LapTime
		if official, failed = w.officialTimes(j, &reader, summary.Laps, sessions); failed == nil {
			for i := range summary.Laps {
				lap := &summary.Laps[i]
				lap.OfficialMs = official[lapKey{lap.Epoch, lap.Session, lap.Car, lap.Lap}].OfficialMs
			}
			reader.summary = summary
			failed = reader.retime(summary.Laps, j.until(), j.check)
		}
		if failed != nil {
			reader.Close()
		}
	}
	if failed == nil {
		reader.Close()
		reply.State = "unconfirmed"
		if summary.Complete() {
			reply.State = "complete"
		}
		if summary.Total > math.MaxUint32 {
			return nil, errTooLarge
		}
		reply.Laps = uint32(summary.Total)
		for i := range summary.Laps {
			if ms := approxMs(&summary.Laps[i]); ms != nil && (reply.BestLapApproxMs == nil || *ms < *reply.BestLapApproxMs) {
				reply.BestLapApproxMs = ms
			}
		}
		if reply.Sessions, failed = projectSessions(sessions); failed != nil {
			return nil, failed
		}
	} else {
		reply.State = map[ErrorCode]string{Locked: "locked", Incompatible: "incompatible", Unreadable: "unreadable"}[ErrorCode(failed.Kind)]
		if reply.State == "" {
			return nil, failed
		}
	}
	if err := j.check(); err != nil {
		return nil, err
	}
	// Un bloqueo es pasajero aunque el sello no cambie.
	if after, err := stampOf(j.path); reply.State != "locked" && err == nil && after == before {
		if len(w.cache) >= maxRecordings {
			clear(w.cache)
		}
		w.cache[j.token] = cached{before, reply}
	}
	return reply, nil
}

type lapKey struct {
	epoch, session uint64
	car, lap       uint32
}

// officialTimes puede cambiar *reader por otro sobre la misma base.
func (w *worker) officialTimes(j *job, reader **Reader, laps []Lap, sessions []SessionSummary) (map[lapKey]LapTime, *module.Error) {
	official := map[lapKey]LapTime{}
	// El orden de sesiones del ayudante hace determinista el reparto del tope.
	for _, s := range sessions {
		if !slices.ContainsFunc(laps, func(l Lap) bool { return l.Epoch == s.Epoch && l.Session == s.Session }) {
			continue
		}
		if err := j.check(); err != nil {
			return nil, err
		}
		times, err := (*reader).LapTimes(s.Epoch, s.Session, j.until())
		switch {
		case err == nil && len(official)+len(times) <= maxOfficialLaps:
			for _, t := range times {
				official[lapKey{t.Epoch, t.Session, t.Car, t.Lap}] = t
			}
		case err == nil:
			log.Printf("host-analysis: official lap budget exceeded for %d/%d", s.Epoch, s.Session)
		case code(err) == Unreadable || code(err) == Limit:
			log.Printf("host-analysis: official laps unavailable for %d/%d: %v", s.Epoch, s.Session, err)
			// El fallo recogió el ayudante: reabrir y comprobar que es la misma base.
			old := *reader
			reopened, err := Open(j.cancel, w.helper, old.path, j.until())
			if err != nil {
				return nil, hostError(err)
			}
			if old.stamp != reopened.stamp || old.summary.Watermark != reopened.summary.Watermark ||
				old.summary.Finished != reopened.summary.Finished || old.summary.Attempted != reopened.summary.Attempted {
				reopened.Close()
				return nil, failure(Changed)
			}
			reopened.summary = old.summary
			*reader = reopened
		default:
			return nil, hostError(err)
		}
	}
	return official, nil
}

func (w *worker) open(j *job) (any, *module.Error) {
	w.drop()
	reader, summary, sessions, failed := w.read(j)
	if failed != nil {
		return nil, failed
	}
	keep := false
	defer func() {
		if !keep {
			reader.Close()
		}
	}()
	j.long.Store(summary.Total > uint64(len(summary.Laps)))
	if failed := reader.older(&summary, j.until(), j.check); failed != nil {
		return nil, failed
	}
	official, failed := w.officialTimes(j, &reader, summary.Laps, sessions)
	if failed != nil {
		return nil, failed
	}
	views, failed := projectSessions(sessions)
	if failed != nil {
		return nil, failed
	}
	for i := range summary.Laps {
		lap := &summary.Laps[i]
		lap.OfficialMs = official[lapKey{lap.Epoch, lap.Session, lap.Car, lap.Lap}].OfficialMs
	}
	if failed := reader.retime(summary.Laps, j.until(), j.check); failed != nil {
		return nil, failed
	}
	laps := make([]LapView, len(summary.Laps))
	for i := range summary.Laps {
		lap := &summary.Laps[i]
		view := LapView{Index: uint32(i), Lap: lap.Lap, Car: lap.Car, Sealed: lap.Sealed, Gap: lap.Gap,
			Samples: lap.Samples, LapTimeApproxMs: approxMs(lap),
			Speed: signalView(lap.Speed), Throttle: signalView(lap.Throttle), Brake: signalView(lap.Brake)}
		if at := slices.IndexFunc(sessions, func(s SessionSummary) bool { return s.Epoch == lap.Epoch && s.Session == lap.Session }); at >= 0 {
			view.Session = &views[at].Index
		}
		if t, ok := official[lapKey{lap.Epoch, lap.Session, lap.Car, lap.Lap}]; ok {
			view.LapTimeMs, view.SectorsMs = t.OfficialMs, validSectors(t.OfficialMs, t.SectorMs)
		}
		laps[i] = view
	}
	decimal := func(n uint64) string { return strconv.FormatUint(n, 10) }
	reply := openReply{Session: j.token, Watermark: decimal(summary.Watermark), Finished: summary.Finished,
		Attempted: decimal(summary.Attempted), Total: decimal(summary.Total), LostBlocks: decimal(summary.Lost),
		LostTailBlocks: decimal(summary.LostTail()), LossCause: summary.LossCause(), Laps: laps, Sessions: views}
	if err := j.check(); err != nil {
		return nil, err
	}
	keep = true
	reader.summary.Laps = summary.Laps
	w.reader = reader
	return reply, nil
}

func (w *worker) compare(j *job) (any, *module.Error) {
	reader := w.reader
	if reader == nil {
		return nil, failure(Missing)
	}
	laps := reader.summary.Laps
	if int64(j.a) >= int64(len(laps)) || int64(j.b) >= int64(len(laps)) {
		return nil, failure(Missing)
	}
	a, b := laps[j.a], laps[j.b]
	if a.Epoch != b.Epoch || a.Session != b.Session || a.Car != b.Car {
		return nil, errIncomparable
	}
	session := reader.cancel
	reader.cancel = j.cancel
	sa, failed := reader.samples(a, j.until(), j.check)
	sb := sa
	if failed == nil && j.a != j.b {
		sb, failed = reader.samples(b, j.until(), j.check)
	}
	if failed == nil && !reader.timed {
		failed = reader.rebuildLap(a, sa, j.until(), j.check)
		if failed == nil && j.a != j.b {
			failed = reader.rebuildLap(b, sb, j.until(), j.check)
		}
	}
	var out *Compare
	if failed == nil {
		length := max(farthest(sa), farthest(sb))
		official(&a, sa, length)
		if j.a != j.b {
			official(&b, sb, length)
		}
		out, failed = project(&a, &b, sa, sb)
	}
	if failed == nil {
		failed = j.check()
	}
	reader.cancel = session
	if reader.closed || failed != nil && (failed.Kind == string(Cancelled) || failed.Kind == string(Deadline)) {
		w.drop()
	}
	if failed != nil {
		return nil, failed
	}
	return out, nil
}
