package analysis

import (
	"context"
	"log"
	"math"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"vantare/core/internal/hubhost/module"
)

const maxOfficialLaps = 8192

var (
	errNotFound  = &module.Error{Kind: "analysisNotFound"}
	errChanged   = &module.Error{Kind: "analysisChanged"}
	errCancelled = &module.Error{Kind: "analysisCancelled"}
	errTimeout   = &module.Error{Kind: "analysisTimeout"}
	errUnread    = &module.Error{Kind: "analysisUnreadable"}
	errLocked    = &module.Error{Kind: "analysisLocked"}
)

// hostError traduce un código de lectura; IO y entrada mala son lo mismo.
func hostError(err error) *module.Error {
	switch code(err) {
	case Missing:
		return errNotFound
	case Locked:
		return errLocked
	case Incompatible:
		return &module.Error{Kind: "analysisIncompatible"}
	case Changed:
		return errChanged
	case Limit:
		return errTooLarge
	case Cancelled:
		return errCancelled
	case Deadline:
		return errTimeout
	}
	return errUnread
}

func catalogError(err error) *module.Error {
	if code(err) == Limit {
		return &module.Error{Kind: "analysisTooMany"}
	}
	return hostError(err)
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
	if lapMs == nil || sectors == nil || len(*sectors) != 3 {
		return nil
	}
	var sum uint64
	for _, s := range *sectors {
		if s == 0 {
			return nil
		}
		sum += uint64(s)
	}
	if max(sum, uint64(*lapMs))-min(sum, uint64(*lapMs)) > 2 {
		return nil
	}
	out := slices.Clone(*sectors)
	return &out
}

func projectSessions(rows []SessionSummary) ([]SessionView, *module.Error) {
	const maxSafe = 1<<53 - 1
	nonEmpty := func(s boundedText) *string {
		if s == "" {
			return nil
		}
		v := string(s)
		return &v
	}
	out := make([]SessionView, len(rows))
	for i, r := range rows {
		if r.StartedAtMs > maxSafe || r.EndedAtMs != nil && *r.EndedAtMs > maxSafe {
			return nil, errUnread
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

type operation struct {
	kind    string // inspect, open, compare, close
	id      string // inspect: token de la fila; open: token de la sesión nueva
	path    string
	created int64
	a, b    uint32
}

type job struct {
	id       uint32
	op       operation
	cancel   context.Context
	stop     context.CancelFunc
	deadline time.Time
}

type result struct {
	id      uint32
	payload any
	err     *module.Error
}

// worker es la única goroutine que toca un Reader.
type worker struct {
	jobs     chan job
	results  chan result
	reset    atomic.Bool
	wake     chan struct{}
	quit     chan struct{}
	finished chan struct{}
}

func startWorker(helper string) *worker {
	w := &worker{jobs: make(chan job, 1), results: make(chan result, 1), wake: make(chan struct{}, 1),
		quit: make(chan struct{}), finished: make(chan struct{})}
	go w.run(helper)
	return w
}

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

type cached struct {
	stamp fileStamp
	reply inspectReply
}

type jobs struct {
	helper string
	reader *Reader
	cache  map[string]cached
}

func (j *jobs) drop() {
	if j.reader != nil {
		j.reader.Close()
		j.reader = nil
	}
}

func (w *worker) run(helper string) {
	j := &jobs{helper: helper, cache: map[string]cached{}}
	defer close(w.finished)
	defer close(w.results)
	defer j.drop()
	for {
		var cancelled <-chan struct{}
		if j.reader != nil {
			cancelled = j.reader.cancel.Done()
		}
		var next *job
		select {
		case <-w.quit:
			return
		case <-cancelled:
			j.drop()
		case <-w.wake:
		case n := <-w.jobs:
			next = &n
		}
		if w.reset.Swap(false) {
			j.drop()
			clear(j.cache)
		}
		if next == nil {
			continue
		}
		out := result{id: next.id, err: errCancelled}
		if next.cancel.Err() == nil {
			out.payload, out.err = j.execute(next)
			if next.cancel.Err() != nil {
				if next.op.kind == "open" || next.op.kind == "compare" {
					j.drop()
				}
				out.payload, out.err = nil, errCancelled
			}
		}
		select {
		case w.results <- out:
		default:
			return
		}
	}
}

func check(j *job) *module.Error {
	if j.cancel.Err() != nil {
		return errCancelled
	}
	if !time.Now().Before(j.deadline) {
		return errTimeout
	}
	return nil
}

func (w *jobs) execute(j *job) (any, *module.Error) {
	switch j.op.kind {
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

func (w *jobs) read(j *job) (*Reader, Summary, []SessionSummary, *module.Error) {
	paths, err := Recordings(parent(j.op.path))
	if err != nil {
		return nil, Summary{}, nil, catalogError(err)
	}
	if !slices.Contains(paths, j.op.path) {
		return nil, Summary{}, nil, errChanged
	}
	reader, err := openUntil(j.cancel, w.helper, j.op.path, j.deadline, helperTimeout)
	var summary Summary
	var sessions []SessionSummary
	if err == nil {
		if reader.stamp.created != j.op.created {
			err = fail(Changed, "Recording replaced before opening")
		}
		if err == nil {
			summary, err = reader.summariesUntil(j.deadline)
		}
		if err == nil {
			sessions, err = reader.sessionsUntil(j.deadline)
		}
		if err != nil {
			reader.Close()
		}
	}
	if err != nil {
		log.Printf("host-analysis: %d: %v", code(err), err)
		return nil, Summary{}, nil, hostError(err)
	}
	return reader, summary, sessions, nil
}

func (w *jobs) inspect(j *job) (any, *module.Error) {
	before, err := stampOf(j.op.path)
	if err != nil {
		return nil, hostError(err)
	}
	if before.created != j.op.created {
		return nil, errChanged
	}
	if c, ok := w.cache[j.op.id]; ok && c.stamp == before {
		return c.reply, nil
	}
	// Un lector temporal usa la cancelación de esta orden, nunca la de la sesión.
	reader, summary, sessions, failed := w.read(j)
	reply := inspectReply{Sessions: []SessionView{}}
	switch {
	case failed == nil:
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
	case failed == errLocked:
		reply.State = "locked"
	case failed.Kind == "analysisIncompatible":
		reply.State = "incompatible"
	case failed == errUnread:
		reply.State = "unreadable"
	default:
		return nil, failed
	}
	if err := check(j); err != nil {
		return nil, err
	}
	// Un bloqueo es pasajero aunque el sello no cambie.
	if after, err := stampOf(j.op.path); reply.State != "locked" && err == nil && after == before {
		if len(w.cache) >= maxRecordings {
			clear(w.cache)
		}
		w.cache[j.op.id] = cached{before, reply}
	}
	return reply, nil
}

type lapKey struct {
	epoch, session uint64
	car, lap       uint32
}

func (w *jobs) officialTimes(j *job, reader **Reader, laps []Lap, sessions []SessionSummary) (map[lapKey]LapTime, *module.Error) {
	official := map[lapKey]LapTime{}
	// El orden de sesiones del ayudante hace determinista el reparto del tope.
	for _, s := range sessions {
		if !slices.ContainsFunc(laps, func(l Lap) bool { return l.Epoch == s.Epoch && l.Session == s.Session }) {
			continue
		}
		if err := check(j); err != nil {
			return nil, err
		}
		times, err := (*reader).lapTimesUntil(s.Epoch, s.Session, j.deadline)
		switch {
		case err == nil && len(official)+len(times) <= maxOfficialLaps:
			for _, t := range times {
				official[lapKey{t.Epoch, t.Session, t.Car, t.Lap}] = t
			}
		case err == nil:
			log.Printf("host-analysis: official lap budget exceeded for %d/%d", s.Epoch, s.Session)
		case code(err) == Unreadable || code(err) == Limit:
			log.Printf("host-analysis: official laps unavailable for %d/%d: %d", s.Epoch, s.Session, code(err))
			// El fallo recogió el ayudante: reabrir y comprobar que es la misma base.
			old := *reader
			reopened, err := openUntil(j.cancel, w.helper, old.path, j.deadline, old.timeout)
			if err != nil {
				return nil, hostError(err)
			}
			if old.stamp != reopened.stamp || old.summary.Watermark != reopened.summary.Watermark ||
				old.summary.Finished != reopened.summary.Finished || old.summary.Attempted != reopened.summary.Attempted {
				reopened.Close()
				return nil, errChanged
			}
			reopened.summary = old.summary
			*reader = reopened
		default:
			return nil, hostError(err)
		}
	}
	return official, nil
}

func (w *jobs) open(j *job) (any, *module.Error) {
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
	official, failed := w.officialTimes(j, &reader, summary.Laps, sessions)
	if failed != nil {
		return nil, failed
	}
	views, failed := projectSessions(sessions)
	if failed != nil {
		return nil, failed
	}
	laps := make([]LapView, len(summary.Laps))
	for i := range summary.Laps {
		lap := &summary.Laps[i]
		view := LapView{Index: uint32(i), Lap: lap.Lap, Car: lap.Car, Sealed: lap.Sealed, Gap: lap.Gap,
			Samples: lap.Samples, LapTimeApproxMs: approxMs(lap),
			Speed: signalView(lap.Speed), Throttle: signalView(lap.Throttle), Brake: signalView(lap.Brake)}
		for at, s := range sessions {
			if s.Epoch == lap.Epoch && s.Session == lap.Session {
				index := uint32(at)
				view.Session = &index
			}
		}
		if t, ok := official[lapKey{lap.Epoch, lap.Session, lap.Car, lap.Lap}]; ok {
			view.LapTimeMs = t.OfficialMs
			view.SectorsMs = validSectors(t.OfficialMs, t.SectorMs)
		}
		laps[i] = view
	}
	decimalOf := func(n uint64) string { return strconv.FormatUint(n, 10) }
	reply := openReply{Session: j.op.id, Watermark: decimalOf(summary.Watermark), Finished: summary.Finished,
		Attempted: decimalOf(summary.Attempted), Total: decimalOf(summary.Total), LostBlocks: decimalOf(summary.Lost),
		LostTailBlocks: decimalOf(summary.LostTail()), LossCause: summary.LossCause(), Laps: laps, Sessions: views}
	if err := check(j); err != nil {
		return nil, err
	}
	keep = true
	w.reader = reader
	return reply, nil
}

func samplesOf(reader *Reader, lap Lap, j *job) ([]*Sample, *module.Error) {
	cursor, err := reader.Cursor(lap)
	if err != nil {
		return nil, hostError(err)
	}
	var out []*Sample
	for !cursor.Done {
		if err := check(j); err != nil {
			return nil, err
		}
		deadline := time.Now().Add(helperTimeout)
		if j.deadline.Before(deadline) {
			deadline = j.deadline
		}
		page, err := reader.readPage(cursor, 16, deadline)
		if err = reader.finish(err); err != nil {
			return nil, hostError(err)
		}
		if len(out)+len(page.Samples) > MaxSamples {
			return nil, errTooLarge
		}
		out = append(out, page.Samples...)
	}
	return out, check(j)
}

func (w *jobs) compare(j *job) (any, *module.Error) {
	reader := w.reader
	if reader == nil {
		return nil, errNotFound
	}
	laps := reader.summary.Laps
	if int64(j.op.a) >= int64(len(laps)) || int64(j.op.b) >= int64(len(laps)) {
		return nil, errNotFound
	}
	a, b := laps[j.op.a], laps[j.op.b]
	if a.Epoch != b.Epoch || a.Session != b.Session || a.Car != b.Car {
		return nil, errIncomparable
	}
	session := reader.cancel
	reader.cancel = j.cancel
	out, failed := func() (*Compare, *module.Error) {
		sa, err := samplesOf(reader, a, j)
		if err != nil {
			return nil, err
		}
		sb := sa
		if j.op.a != j.op.b {
			if sb, err = samplesOf(reader, b, j); err != nil {
				return nil, err
			}
		}
		out, projected := project(&a, &b, sa, sb)
		if projected != nil {
			return nil, projected.(*module.Error)
		}
		return out, check(j)
	}()
	reader.cancel = session
	if reader.closed || failed == errCancelled || failed == errTimeout {
		w.drop()
	}
	if failed != nil {
		return nil, failed
	}
	return out, nil
}
