// Package live fans values out to live subscribers such as SSE clients.
package live

import "sync"

type subscriber[T any] struct {
	ch      chan T
	dropped uint64
}

// Fanout delivers each published value to every subscriber without blocking:
// a subscriber whose buffer is full misses the value and the drop is counted.
// The zero value is ready to use.
type Fanout[T any] struct {
	mu      sync.Mutex
	subs    map[*subscriber[T]]struct{}
	dropped uint64 // all drops, including those of departed subscribers
}

// Subscribe registers a subscriber with a buffer of buf values. The returned
// function unsubscribes and closes the channel; it is safe to call repeatedly.
func (f *Fanout[T]) Subscribe(buf int) (<-chan T, func()) {
	s := &subscriber[T]{ch: make(chan T, max(buf, 0))}
	f.mu.Lock()
	if f.subs == nil {
		f.subs = map[*subscriber[T]]struct{}{}
	}
	f.subs[s] = struct{}{}
	f.mu.Unlock()
	return s.ch, func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		if _, ok := f.subs[s]; ok {
			delete(f.subs, s)
			close(s.ch)
		}
	}
}

// Publish offers v to every subscriber and never blocks. Sends happen under
// the lock so an unsubscribe cannot close a channel mid-send; they are
// non-blocking, so holding the lock stays cheap.
func (f *Fanout[T]) Publish(v T) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for s := range f.subs {
		select {
		case s.ch <- v:
		default:
			s.dropped++
			f.dropped++
		}
	}
}

// Dropped returns the total number of values dropped for slow subscribers.
func (f *Fanout[T]) Dropped() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dropped
}
