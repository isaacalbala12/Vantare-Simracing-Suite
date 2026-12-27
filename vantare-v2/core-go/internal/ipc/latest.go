package ipc

import (
	"sync"
	"time"
)

const maxClients = 8

type latestSlot[T any] struct {
	mu         sync.Mutex
	value      T
	generation uint64
	closed     bool
	signals    [maxClients]chan struct{}
}

func (s *latestSlot[T]) watch(index int) chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := make(chan struct{}, 1)
	if s.closed {
		close(ch)
	} else {
		s.signals[index] = ch
	}
	return ch
}
func (s *latestSlot[T]) unwatch(index int) {
	s.mu.Lock()
	s.signals[index] = nil
	s.mu.Unlock()
}
func (s *latestSlot[T]) put(value T) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.value = value
	s.generation++
	for _, ch := range s.signals {
		if ch != nil {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}
}
func (s *latestSlot[T]) get() (T, uint64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.value, s.generation, s.closed
}
func (s *latestSlot[T]) wait(seen uint64, ch <-chan struct{}, timeout time.Duration, timer *time.Timer) (T, uint64, bool) {
	timer.Reset(timeout)
	defer timer.Stop()
	for {
		value, generation, closed := s.get()
		if closed || generation != seen {
			return value, generation, closed
		}
		select {
		case <-ch:
		case <-timer.C:
			return value, generation, closed
		}
	}
}
func (s *latestSlot[T]) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	for _, ch := range s.signals {
		if ch != nil {
			close(ch)
		}
	}
}
