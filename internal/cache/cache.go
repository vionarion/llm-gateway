// Package cache stores complete responses for identical requests so repeat
// calls (common in demos, retried client code, and some agent loops) skip
// the upstream provider entirely.
package cache

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"time"
)

type Cache interface {
	Get(ctx context.Context, key string) ([]byte, bool)
	Set(ctx context.Context, key string, value []byte, ttl time.Duration)
}

// KeyFor derives a cache key from a request body plus the resolved upstream
// model, so the same prompt sent through different fallback targets does not
// collide.
func KeyFor(upstreamModel string, body []byte) string {
	h := sha256.Sum256(append([]byte(upstreamModel+"|"), body...))
	return hex.EncodeToString(h[:])
}

type entry struct {
	key       string
	value     []byte
	expiresAt time.Time
}

// InMemory is a bounded LRU with per-entry TTL. Safe for concurrent use.
type InMemory struct {
	mu      sync.Mutex
	maxKeys int
	ll      *list.List
	items   map[string]*list.Element
}

func NewInMemory(maxKeys int) *InMemory {
	return &InMemory{
		maxKeys: maxKeys,
		ll:      list.New(),
		items:   make(map[string]*list.Element),
	}
}

func (c *InMemory) Get(_ context.Context, key string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[key]
	if !ok {
		return nil, false
	}
	e := el.Value.(*entry)
	if time.Now().After(e.expiresAt) {
		c.removeLocked(el)
		return nil, false
	}
	c.ll.MoveToFront(el)
	return e.value, true
}

func (c *InMemory) Set(_ context.Context, key string, value []byte, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		el.Value.(*entry).value = value
		el.Value.(*entry).expiresAt = time.Now().Add(ttl)
		c.ll.MoveToFront(el)
		return
	}
	el := c.ll.PushFront(&entry{key: key, value: value, expiresAt: time.Now().Add(ttl)})
	c.items[key] = el
	for c.ll.Len() > c.maxKeys {
		back := c.ll.Back()
		if back == nil {
			break
		}
		c.removeLocked(back)
	}
}

func (c *InMemory) removeLocked(el *list.Element) {
	c.ll.Remove(el)
	delete(c.items, el.Value.(*entry).key)
}

func (c *InMemory) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ll.Len()
}
