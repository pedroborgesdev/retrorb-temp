package providers

import (
	"sync"

	"retrorb/api/internal/ports"
)

type Registry struct {
	mu    sync.RWMutex
	order []string
	items map[string]ports.Provider
}

func NewRegistry(list ...ports.Provider) *Registry {
	r := &Registry{}
	r.Replace(list...)
	return r
}

func (r *Registry) Replace(list ...ports.Provider) {
	order := make([]string, 0, len(list))
	items := make(map[string]ports.Provider, len(list))
	for _, p := range list {
		if p == nil {
			continue
		}
		id := p.ID()
		if _, exists := items[id]; !exists {
			order = append(order, id)
		}
		items[id] = p
	}

	r.mu.Lock()
	r.order = order
	r.items = items
	r.mu.Unlock()
}

func (r *Registry) Get(id string) (ports.Provider, bool) {
	r.mu.RLock()
	p, ok := r.items[id]
	r.mu.RUnlock()
	return p, ok
}

func (r *Registry) Keys() []string {
	r.mu.RLock()
	out := make([]string, len(r.order))
	copy(out, r.order)
	r.mu.RUnlock()
	return out
}

func (r *Registry) All() []ports.Provider {
	r.mu.RLock()
	out := make([]ports.Provider, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, r.items[id])
	}
	r.mu.RUnlock()
	return out
}
