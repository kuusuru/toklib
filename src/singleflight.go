package main

import "sync"

type flightCall[T any] struct {
	done chan struct{}
	val  T
	err  error
}

// flightGroup coalesces concurrent calls for the same key into one execution and shares the result.
type flightGroup[T any] struct {
	mu sync.Mutex
	m  map[string]*flightCall[T]
}

func (g *flightGroup[T]) Do(key string, fn func() (T, error)) (T, error) {
	g.mu.Lock()
	if g.m == nil {
		g.m = map[string]*flightCall[T]{}
	}
	if c, ok := g.m[key]; ok {
		g.mu.Unlock()
		<-c.done
		return c.val, c.err
	}
	c := &flightCall[T]{done: make(chan struct{})}
	g.m[key] = c
	g.mu.Unlock()
	func() {
		defer close(c.done)
		defer func() {
			g.mu.Lock()
			delete(g.m, key)
			g.mu.Unlock()
		}()
		c.val, c.err = fn()
	}()
	return c.val, c.err
}

func (g *flightGroup[T]) Size() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.m)
}
