package cache

import "sync"

type call[T any] struct {
	wg  sync.WaitGroup
	val T
	err error
}

// SingleFlight coalesces concurrent duplicate calls for the same key so upstream work executes once.
type SingleFlight[T any] struct {
	mu    sync.Mutex
	calls map[string]*call[T]
}

// Do executes fn at most once concurrently per key, sharing its result with overlapping callers.
func (g *SingleFlight[T]) Do(key string, fn func() (T, error)) (T, error) {
	g.mu.Lock()
	if g.calls == nil {
		g.calls = make(map[string]*call[T])
	}
	if c, exists := g.calls[key]; exists {
		g.mu.Unlock()
		c.wg.Wait()
		return c.val, c.err
	}
	c := &call[T]{}
	c.wg.Add(1)
	g.calls[key] = c
	g.mu.Unlock()

	val, err := fn()
	c.val = val
	c.err = err
	c.wg.Done()

	g.mu.Lock()
	delete(g.calls, key)
	g.mu.Unlock()

	return val, err
}
