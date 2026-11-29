package cache

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

// Redis is the optional shared-cache backend for multi-instance deployments,
// where an in-memory cache would give every replica its own cold cache.
type Redis struct {
	client *redis.Client
	prefix string
}

func NewRedis(addr, prefix string) *Redis {
	return &Redis{
		client: redis.NewClient(&redis.Options{Addr: addr}),
		prefix: prefix,
	}
}

func (r *Redis) Get(ctx context.Context, key string) ([]byte, bool) {
	val, err := r.client.Get(ctx, r.prefix+key).Bytes()
	if err != nil {
		return nil, false
	}
	return val, true
}

func (r *Redis) Set(ctx context.Context, key string, value []byte, ttl time.Duration) {
	r.client.Set(ctx, r.prefix+key, value, ttl)
}

func (r *Redis) Close() error { return r.client.Close() }
