package flows

import (
	"errors"
	"os"
	"testing"
	"time"
)

// Storage falso y reloj falso: cada espera adelanta el reloj lo pedido.
type scriptedClose struct {
	start, clock time.Time
	responses    []time.Duration
	confirms     time.Duration // 0: nunca
	exits        time.Duration // 0: nunca
	exitFails    bool
}

func (f *scriptedClose) elapsed() time.Duration { return f.clock.Sub(f.start) }
func (f *scriptedClose) due(at time.Duration) bool {
	return at != 0 && f.elapsed() >= at
}

func (f *scriptedClose) progress() uint64 {
	var n uint64
	for _, at := range f.responses {
		if f.elapsed() >= at {
			n++
		}
	}
	if f.due(f.confirms) {
		n++
	}
	return n
}

func (f *scriptedClose) confirmation(wait time.Duration) (SeriesStorageState, error, bool) {
	if f.due(f.confirms) {
		return SeriesStorageState{Watermark: 3, Finished: true, Attempted: 3}, nil, true
	}
	f.clock = f.clock.Add(wait)
	return SeriesStorageState{}, nil, false
}

func (f *scriptedClose) exit(wait time.Duration) (error, bool) {
	if f.due(f.exits) {
		if f.exitFails {
			return errors.New("storage terminó con error"), true
		}
		return nil, true
	}
	f.clock = f.clock.Add(wait)
	return nil, false
}

func every(step, until time.Duration) (out []time.Duration) {
	for at := step; at <= until; at += step {
		out = append(out, at)
	}
	return out
}

func TestCloseByProgress(t *testing.T) {
	const s, ms = time.Second, time.Millisecond
	product := ProductCloseLimits
	cases := []struct {
		name             string
		script           scriptedClose
		limits           CloseLimits
		kind             CloseKind
		timedOut         bool
		ended, confirmed time.Duration // 0: no se comprueba / no confirmó
	}{
		{"lento pero responde", scriptedClose{responses: every(3*s, 9*s), confirms: 11 * s, exits: 14 * s}, product, CloseClean, false, 14 * s, 11 * s},
		{"cierre lento medido (#2865)", scriptedClose{responses: []time.Duration{325 * ms}, confirms: 540 * ms, exits: 1790 * ms}, product, CloseClean, false, 0, 540 * ms},
		{"10 s sin avanzar", scriptedClose{responses: []time.Duration{2 * s}}, product, CloseUnconfirmed, true, 12 * s, 0},
		{"cada avance renueva el margen", scriptedClose{responses: every(6*s, 12*s), confirms: 13 * s, exits: 14 * s}, product, CloseClean, false, 0, 13 * s},
		{"tope absoluto", scriptedClose{responses: every(s, 60*s)}, product, CloseUnconfirmed, true, 15 * s, 0},
		{"confirmado, el checkpoint no acaba", scriptedClose{confirms: s}, product, CloseConfirmedUnclosed, true, 11 * s, s},
		{"confirmado, sale con error", scriptedClose{confirms: s, exits: 2 * s, exitFails: true}, product, CloseConfirmedUnclosed, false, 0, s},
		{"plazo fijo", scriptedClose{responses: every(100*ms, 5*s), confirms: 3 * s}, FixedCloseLimits(s), CloseUnconfirmed, true, s, 0},
		{"finished justo en el tope (#2876)", scriptedClose{responses: every(s, 30*s), confirms: 15 * s}, product, CloseConfirmedUnclosed, true, 15 * s, 15 * s},
		{"salida justo en el tope", scriptedClose{responses: every(s, 30*s), confirms: s, exits: 15 * s}, product, CloseClean, false, 15 * s, s},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fake := c.script
			fake.start = time.Unix(1000, 0)
			fake.clock = fake.start
			var confirmed time.Duration
			closed := runClose(&fake, func() time.Time { return fake.clock },
				newDeadline(c.limits, fake.start, fake.progress()),
				func(SeriesStorageState) { confirmed = fake.elapsed() })
			if closed.Kind != c.kind || errors.Is(closed.Err, os.ErrDeadlineExceeded) != c.timedOut {
				t.Fatalf("cierre %v %v", closed.Kind, closed.Err)
			}
			if closed.Kind != CloseUnconfirmed && !closed.State.Finished {
				t.Fatal("confirmado sin finished")
			}
			if confirmed != c.confirmed || (c.ended != 0 && fake.elapsed() != c.ended) {
				t.Fatalf("confirmado %v, fin %v", confirmed, fake.elapsed())
			}
		})
	}
}

func TestTheDeadlineCountsFromTheRequestAndTheLastProgress(t *testing.T) {
	start := time.Unix(1000, 0)
	at := func(s int) time.Time { return start.Add(time.Duration(s) * time.Second) }
	d := newDeadline(CloseLimits{Stall: 10 * time.Second, Cap: time.Minute}, start, 0)
	for _, step := range []struct {
		second   int
		progress uint64
		ok       bool
	}{{9, 0, true}, {9, 1, true}, {18, 1, true}, {19, 1, false}} {
		if (d.check(at(step.second), step.progress) == nil) != step.ok {
			t.Fatalf("segundo %d", step.second)
		}
	}
	d = newDeadline(ProductCloseLimits, start, 0)
	if d.check(at(14), 3) != nil || d.check(at(15), 4) == nil {
		t.Fatal("el tope no se prorroga")
	}
}
