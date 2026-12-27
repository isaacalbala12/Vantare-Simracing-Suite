package lmu

import (
	"errors"
	"fmt"
	"io"
	"math"
	"time"

	"vantare/core/internal/adapter"
	"vantare/core/internal/domain"
)

type ReplayEventKind uint8

const (
	ReplayEventShm ReplayEventKind = iota
	ReplayEventRest
	ReplayEventEndpoint
	ReplayEventTick
	ReplayEventDisconnected
)

type ReplayEvent struct {
	Kind                             ReplayEventKind
	At                               time.Duration
	Frame                            []byte
	Standings, Session               []byte
	StandingsStarted, SessionStarted time.Duration
	Path                             string
	Body                             []byte
	Started                          time.Duration
}

type Replay struct {
	build                  string
	next                   func() (ReplayEvent, error)
	closer                 io.Closer
	t                      translator
	latest                 []byte
	pending                ReplayEvent
	pendingErr, errorState error
	peeked                 bool
}

var _ adapter.Adapter = (*Replay)(nil)

func NewReplay(build string, events []ReplayEvent) *Replay {
	return newReplay(build, func() (ReplayEvent, error) {
		if len(events) == 0 {
			return ReplayEvent{}, io.EOF
		}
		event := events[0]
		events = events[1:]
		return event, nil
	}, nil)
}

func newReplay(build string, next func() (ReplayEvent, error), closer io.Closer) *Replay {
	return &Replay{build: build, next: next, closer: closer, t: translator{kind: domain.SourceKindReplay}}
}

func (r *Replay) peek() {
	if !r.peeked {
		r.pending, r.pendingErr = r.next()
		r.peeked = true
		if r.pendingErr != nil {
			_ = r.closeSource()
		}
	}
}

func (r *Replay) Close() error {
	r.pending, r.pendingErr, r.peeked = ReplayEvent{}, io.EOF, true
	r.latest = nil
	return r.closeSource()
}

func (r *Replay) closeSource() error {
	r.next = nil
	if r.closer == nil {
		return nil
	}
	c := r.closer
	r.closer = nil
	return c.Close()
}

func (r *Replay) NextRecordedAt() (time.Duration, bool) {
	if r.errorState != nil {
		return 0, false
	}
	r.peek()
	return r.pending.At, r.pendingErr != io.EOF
}

// NextPoll evita girar cada 2 ms entre registros: nada cambia hasta el
// siguiente, y agotada o rota la grabación ya no llega ninguno.
func (r *Replay) NextPoll() (time.Duration, bool) {
	if at, more := r.NextRecordedAt(); more && r.pendingErr == nil {
		return at, true
	}
	return math.MaxInt64, true
}

func (r *Replay) FreshnessDetail(s *domain.Snapshot) string { return freshnessDetail(s) }

func (r *Replay) Poll(now time.Duration) (domain.Observation, bool, error) {
	if r.errorState != nil {
		return domain.Observation{}, false, r.errorState
	}
	r.peek()
	if r.pendingErr == io.EOF {
		return domain.Observation{}, false, nil
	}
	if r.pendingErr != nil {
		r.errorState = adapter.RejectedError(fmt.Sprintf("corpus LMU inválido: %v", r.pendingErr))
		return domain.Observation{}, false, r.errorState
	}
	e := r.pending
	if e.At > now {
		return domain.Observation{}, false, nil
	}
	r.pending, r.peeked = ReplayEvent{}, false
	switch e.Kind {
	case ReplayEventTick:
		return domain.Observation{}, false, nil
	case ReplayEventDisconnected:
		r.latest = nil
		return domain.Observation{}, false, adapter.ErrDisconnected
	case ReplayEventShm:
		r.latest = e.Frame
		if r.latest == nil {
			r.latest = []byte{}
		}
	case ReplayEventEndpoint:
		var err error
		if e.Body == nil {
			return domain.Observation{}, false, nil
		}
		switch e.Path {
		case standingsPath:
			err = r.t.rest.acceptStandings(e.Body, e.Started)
		case sessionPath:
			err = r.t.rest.acceptSession(e.Body, e.Started)
		default:
			return domain.Observation{}, false, nil
		}
		if err != nil {
			return domain.Observation{}, false, nil
		}
	case ReplayEventRest:
		standingsErr := r.t.rest.acceptStandings(e.Standings, e.StandingsStarted)
		sessionErr := r.t.rest.acceptSession(e.Session, e.SessionStarted)
		if err := firstError(standingsErr, sessionErr); err != nil {
			return domain.Observation{}, false, adapter.RejectedError("respuesta REST grabada inválida: " + err.Error())
		}
	default:
		return domain.Observation{}, false, adapter.RejectedError("evento LMU desconocido")
	}
	if r.latest == nil {
		return domain.Observation{}, false, nil
	}
	observation, err := r.t.observe(r.latest, r.build, now)
	if err != nil {
		return domain.Observation{}, false, adapter.RejectedError(err.Error())
	}
	return observation, true, nil
}

func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func invalid(message string) error { return errors.New(message) }
