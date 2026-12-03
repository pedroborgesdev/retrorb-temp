package providers

import (
	"sync"

	"retromancy/api/internal/ports"
)

// Registry maintains registered providers in deterministic display order with thread-safe live updates.
type Registry struct {
	mu    sync.RWMutex
	order []string
	items map[string]ports.Provider
}

// NewRegistry creates an ordered Registry from the provided provider slice.
func NewRegistry(list ...ports.Provider) *Registry {
	r := &Registry{}
	r.Replace(list...)
	return r
}

// Replace atomically replaces all registered providers in deterministic registration order.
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

// Get returns the provider for id, if registered.
func (r *Registry) Get(id string) (ports.Provider, bool) {
	r.mu.RLock()
	p, ok := r.items[id]
	r.mu.RUnlock()
	return p, ok
}

// Keys returns provider identifiers in registration order.
func (r *Registry) Keys() []string {
	r.mu.RLock()
	out := make([]string, len(r.order))
	copy(out, r.order)
	r.mu.RUnlock()
	return out
}

// All returns all providers in registration order.
func (r *Registry) All() []ports.Provider {
	r.mu.RLock()
	out := make([]ports.Provider, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, r.items[id])
	}
	r.mu.RUnlock()
	return out
}
