package session

import (
	"sync"
	"time"
)

// DefaultSessionCacheTTL controls how long a stateful SessionClient and its CookieJar are reused.
const DefaultSessionCacheTTL = 30 * time.Minute

type cachedSession struct {
	client    *SessionClient
	expiresAt time.Time
}

// SessionCache stores and reuses stateful SessionClient instances (and their cookies) per key with TTL.
type SessionCache struct {
	mu      sync.RWMutex
	ttl     time.Duration
	now     func() time.Time
	entries map[string]cachedSession
}

// NewSessionCache creates a thread-safe cache of SessionClient instances with the provided TTL.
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

// GetOrCreate returns the active cached SessionClient for key or creates a new one if absent or expired.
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

// Invalidate removes the cached session for key so the next request starts with a fresh CookieJar.
func (c *SessionCache) Invalidate(key string) {
	c.mu.Lock()
	delete(c.entries, key)
	c.mu.Unlock()
}

// Clear drops all cached sessions and their cookies.
func (c *SessionCache) Clear() {
	c.mu.Lock()
	clear(c.entries)
	c.mu.Unlock()
}
