package lmu

import "time"

const stallLimit = 500 * time.Millisecond

type optional[T comparable] struct {
	value T
	ok    bool
}

func when[T comparable](value T, ok bool) optional[T] {
	if !ok {
		return optional[T]{}
	}
	return optional[T]{value, true}
}

type gate struct {
	previous        optional[time.Duration]
	since           optional[time.Duration]
	stale, recovery bool
}

func (g *gate) stalled(now time.Duration) bool {
	return g.since.ok && now >= g.since.value && now-g.since.value >= stallLimit
}

func (g *gate) staleAt(now time.Duration) bool {
	return g.stale || g.stalled(now)
}

func (g *gate) observe(now time.Duration, source optional[time.Duration]) bool {
	advanced := source.ok && source != g.previous
	if source.ok {
		g.previous = source
	} else {
		g.recovery = false
	}
	return g.observeChange(now, advanced)
}

func (g *gate) observeChange(now time.Duration, advanced bool) bool {
	rewound := g.since.ok && now < g.since.value
	if g.stalled(now) {
		g.stale, g.recovery = true, false
	}
	if rewound {
		g.recovery = false
	}
	if advanced || !g.since.ok || rewound {
		g.since = when(now, true)
	}
	switch {
	case advanced && g.stale:
		g.stale, g.recovery = !g.recovery, !g.recovery
	case g.stalled(now):
		g.stale = true
	}
	return g.stale
}
