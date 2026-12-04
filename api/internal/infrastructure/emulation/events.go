package emulation

import (
	"context"
	"sync"
	"time"

	"retromancy/api/internal/domain"
)

// EventBroker broadcasts live emulation installation and process lifecycle events to SSE clients.
type EventBroker struct {
	mu          sync.RWMutex
	subscribers map[uint64]chan domain.EmulationEvent
	nextID      uint64
}

func NewEventBroker() *EventBroker {
	return &EventBroker{
		subscribers: make(map[uint64]chan domain.EmulationEvent),
	}
}

func (b *EventBroker) Publish(evt domain.EmulationEvent) {
	if b == nil {
		return
	}
	if evt.Timestamp == "" {
		evt.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, ch := range b.subscribers {
		select {
		case ch <- evt:
		default:
			// Drop oldest buffered event when slow consumer lags.
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- evt:
			default:
			}
		}
	}
}

func (b *EventBroker) Subscribe(ctx context.Context) (<-chan domain.EmulationEvent, func()) {
	ch := make(chan domain.EmulationEvent, 32)
	b.mu.Lock()
	b.nextID++
	id := b.nextID
	b.subscribers[id] = ch
	b.mu.Unlock()

	var once sync.Once
	cancel := func() {
		once.Do(func() {
			b.mu.Lock()
			if existing, ok := b.subscribers[id]; ok {
				delete(b.subscribers, id)
				close(existing)
			}
			b.mu.Unlock()
		})
	}

	if ctx != nil {
		go func() {
			<-ctx.Done()
			cancel()
		}()
	}

	return ch, cancel
}
