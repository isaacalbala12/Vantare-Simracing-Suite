package adapter

import (
	"errors"
	"time"
)

// Adapter reads at the consumer's monotonic clock. A nil observation means
// there is no new data.
type Adapter[Observation any] interface {
	Poll(now time.Duration) (*Observation, error)
}

// NextPoller optionally reports the next useful instant in the Poll clock.
type NextPoller interface {
	NextPoll() (time.Duration, bool)
}

// FreshnessDetailer optionally provides a local diagnostic for a snapshot.
type FreshnessDetailer[Snapshot any] interface {
	FreshnessDetail(snapshot *Snapshot) string
}

var ErrDisconnected = errors.New("fuente desconectada")

type Rejected string

func (r Rejected) Error() string { return "dato rechazado: " + string(r) }
