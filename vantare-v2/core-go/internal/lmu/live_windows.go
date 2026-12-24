package lmu

import (
	"context"
	"errors"
	"math"
	"time"

	"vantare/core/internal/adapter"
	"vantare/core/internal/domain"
)

const (
	// El juego escribe sin avisar: el dato espera de media medio intervalo. A 60 Hz
	// eran 8 ms, casi todo el retraso hasta el overlay. Una mirada sin cambios
	// cuesta unos microsegundos.
	readInterval  = time.Second / 120
	retryInterval = time.Second
	restInterval  = 250 * time.Millisecond
)

type frameSource interface {
	read(destination, scratch []byte) error
	Close() error
}

type Lmu struct {
	t                        translator
	poller                   *poller
	open                     func() (frameSource, string, error)
	source                   frameSource
	build                    string
	frame, previous, scratch []byte
	nextRead, retryAt        time.Duration
	failure                  error
	closed                   bool
}

var _ adapter.Adapter = (*Lmu)(nil)

// NewLmu starts loopback REST polling. Close releases the process and waits for
// the REST worker to exit.
func NewLmu(ctx context.Context) *Lmu {
	l := newLive(func() (frameSource, string, error) {
		source, err := openRunning()
		if err != nil {
			return nil, "", err
		}
		return source, source.build, nil
	})
	l.poller = startPoller(ctx, newRESTClient(6397), restInterval)
	return l
}

func newLive(open func() (frameSource, string, error)) *Lmu {
	return &Lmu{t: translator{reuse: true}, open: open, frame: make([]byte, objectOutSize), previous: make([]byte, objectOutSize),
		scratch: make([]byte, objectOutSize), failure: adapter.ErrDisconnected}
}

func (l *Lmu) Close() error {
	l.closed = true
	if l.poller != nil {
		l.poller.close()
		l.poller = nil
	}
	if l.source == nil {
		return nil
	}
	source := l.source
	l.source = nil
	return source.Close()
}

func (l *Lmu) FreshnessDetail(s *domain.Snapshot) string { return freshnessDetail(s) }

func (l *Lmu) NextPoll() (time.Duration, bool) {
	if l.closed {
		return 0, false
	}
	if l.source != nil {
		return l.nextRead, true
	}
	return l.retryAt, true
}

func (l *Lmu) Poll(now time.Duration) (domain.Observation, bool, error) {
	if l.closed {
		return domain.Observation{}, false, adapter.ErrDisconnected
	}
	if l.source == nil {
		if now < l.retryAt {
			return domain.Observation{}, false, l.failure
		}
		l.retryAt = schedule(now, retryInterval)
		source, build, err := l.open()
		if err != nil {
			l.failure = err
			return domain.Observation{}, false, err
		}
		l.source, l.build = source, build
	} else if now < l.nextRead {
		return domain.Observation{}, false, nil
	}
	l.nextRead = schedule(now, readInterval-now%readInterval)
	restUpdated := l.poller != nil && l.poller.take(now, &l.t.rest)
	if err := l.source.read(l.frame, l.scratch); err != nil {
		if errors.Is(err, errUnstable) {
			return domain.Observation{}, false, nil
		}
		_ = l.source.Close()
		l.source, l.failure = nil, adapter.ErrDisconnected
		l.retryAt = schedule(now, retryInterval)
		return domain.Observation{}, false, l.failure
	}
	if sameUsed(l.frame, l.previous) && !restUpdated && !l.t.needsRefresh(now) {
		return domain.Observation{}, false, nil
	}
	observation, err := l.t.observe(l.frame, l.build, now)
	if err != nil {
		return domain.Observation{}, false, adapter.RejectedError(err.Error())
	}
	l.frame, l.previous = l.previous, l.frame
	return observation, true, nil
}

func schedule(now, period time.Duration) time.Duration {
	return min(now, math.MaxInt64-period) + period
}
