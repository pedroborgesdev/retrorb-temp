package session

import (
	"sync"
	"time"
)

const DefaultSessionCacheTTL = 30 * time.Minute

type cachedSession struct {
	client    *SessionClient
	expiresAt time.Time
}

type SessionCache struct {
	mu      sync.RWMutex
	ttl     time.Duration
	now     func() time.Time
	entries map[string]cachedSession
}

func NewSessionCache(ttl time.Duration) *SessionCache {
	if ttl <= 0 {
		ttl = DefaultSessionCacheTTL
	}
	return &SessionCache{
		ttl:     ttl,
		now:     time.Now,
		entries: make(map[string]cachedSession),
	}
}

func (c *SessionCache) GetOrCreate(key string, cfg Config) (*SessionClient, error) {
	now := c.now()
	c.mu.RLock()
	entry, ok := c.entries[key]
	c.mu.RUnlock()
	if ok && entry.client != nil && now.Before(entry.expiresAt) {
		return entry.client, nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	now = c.now()
	if entry, ok = c.entries[key]; ok && entry.client != nil && now.Before(entry.expiresAt) {
		return entry.client, nil
	}

	client, err := NewSessionClient(cfg)
	if err != nil {
		return nil, err
	}
	if c.entries == nil {
		c.entries = make(map[string]cachedSession)
	}
	c.entries[key] = cachedSession{
		client:    client,
		expiresAt: now.Add(c.ttl),
	}
	return client, nil
}

func (c *SessionCache) Invalidate(key string) {
	c.mu.Lock()
	delete(c.entries, key)
	c.mu.Unlock()
}

func (c *SessionCache) Clear() {
	c.mu.Lock()
	clear(c.entries)
	c.mu.Unlock()
}
