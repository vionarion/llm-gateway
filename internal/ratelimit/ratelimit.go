// Package ratelimit gives each API key its own token-bucket limiter.
package ratelimit

import (
	"sync"

	"golang.org/x/time/rate"
)

type Limiter struct {
	mu           sync.Mutex
	buckets      map[string]*rate.Limiter
	defaultRPS   rate.Limit
	defaultBurst int
}

func New(defaultRPS float64, defaultBurst int) *Limiter {
	return &Limiter{
		buckets:      make(map[string]*rate.Limiter),
		defaultRPS:   rate.Limit(defaultRPS),
		defaultBurst: defaultBurst,
	}
}

// Allow reports whether a request for the given key may proceed now.
func (l *Limiter) Allow(key string) bool {
	return l.bucketFor(key).Allow()
}

func (l *Limiter) bucketFor(key string) *rate.Limiter {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[key]
	if !ok {
		b = rate.NewLimiter(l.defaultRPS, l.defaultBurst)
		l.buckets[key] = b
	}
	return b
}
