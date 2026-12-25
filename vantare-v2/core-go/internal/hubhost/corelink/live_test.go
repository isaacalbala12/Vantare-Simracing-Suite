package corelink

import (
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
)

type feedFake struct {
	next    *domain.Snapshot
	demands []ipc.Demand
}

func (f *feedFake) Activity() uint64   { return 1 }
func (f *feedFake) Incompatible() bool { return false }
func (f *feedFake) Close() error       { return nil }
func (f *feedFake) SetDemand(d ipc.Demand) error {
	f.demands = append(f.demands, d)
	return nil
}
func (f *feedFake) Next() (*domain.Snapshot, bool) {
	s := f.next
	f.next = nil
	return s, s != nil
}

func running(cars int) *domain.Snapshot {
	s := domain.DefaultSnapshot()
	s.Origin.Source.Kind = domain.SourceKindLive
	s.State.SourceState = domain.SourceStateLive
	s.State.Cars = make([]domain.Car, cars)
	return &s
}

func TestLiveFramesAreKeptOnlyWhileAsked(t *testing.T) {
	feed := &feedFake{next: running(1)}
	l := &Link{source: feed}
	now := time.Unix(1000, 0)
	at := func(d time.Duration, s *domain.Snapshot) {
		feed.next = s
		l.SourceConnected(now.Add(d))
	}
	l.SourceConnected(now)
	if len(l.live.frames) != 0 || len(feed.demands) != 0 {
		t.Fatal("sin «En vivo» no se guarda ni se pide nada")
	}
	if len(l.LiveFrames(now)) != 0 || len(feed.demands) != 1 || feed.demands[0] != liveDemand() ||
		!feed.demands[0].Contains(ipc.Pedals) {
		t.Fatal("no pide la foto completa")
	}
	first := running(2)
	at(time.Second, first)
	at(2*time.Second, running(0)) // aún con la demanda de siempre: sin coches
	got := l.LiveFrames(now.Add(2 * time.Second))
	if len(got) != 1 || got[0].Snapshot != first || got[0].At != now.Add(time.Second) || len(feed.demands) != 1 {
		t.Fatal("la foto se guarda sin copiar", got)
	}
	// Tope de 64 y de 10 s.
	for i := range 100 {
		l.live.asked = now.Add(3 * time.Second)
		at(3*time.Second+time.Duration(i)*time.Millisecond, running(1))
	}
	if len(l.live.frames) != liveFrames {
		t.Fatal(len(l.live.frames))
	}
	l.live.asked = now.Add(13 * time.Second)
	at(13*time.Second+90*time.Millisecond, running(1))
	// De 3.090 a 3.099 más la nueva.
	if n := len(l.live.frames); n != 11 {
		t.Fatal("quedan las de los últimos 10 s", n)
	}
	// Sin fuente, fuera: lo de antes no es «en vivo».
	lost := running(1)
	lost.State.SourceState = domain.SourceStateLost
	at(14*time.Second, lost)
	if len(l.live.frames) != 0 {
		t.Fatal("datos de una fuente perdida")
	}
	at(15*time.Second, running(1))
	// Nadie pide: se vuelve a la demanda de siempre y se suelta todo.
	at(13*time.Second+liveIdle+time.Millisecond, nil)
	if l.live.on || l.live.frames != nil || len(feed.demands) != 2 || feed.demands[1] != SourceDemand() {
		t.Fatal(l.live.on, len(feed.demands))
	}
}
