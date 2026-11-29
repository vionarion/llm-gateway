package cache

import (
	"context"
	"testing"
	"time"
)

func TestInMemorySetGet(t *testing.T) {
	c := NewInMemory(10)
	ctx := context.Background()
	c.Set(ctx, "k1", []byte("v1"), time.Minute)

	v, ok := c.Get(ctx, "k1")
	if !ok || string(v) != "v1" {
		t.Fatalf("Get() = %q, %v; want v1, true", v, ok)
	}
}

func TestInMemoryMiss(t *testing.T) {
	c := NewInMemory(10)
	if _, ok := c.Get(context.Background(), "missing"); ok {
		t.Fatal("expected miss for absent key")
	}
}

func TestInMemoryExpires(t *testing.T) {
	c := NewInMemory(10)
	ctx := context.Background()
	c.Set(ctx, "k1", []byte("v1"), -time.Second) // already expired

	if _, ok := c.Get(ctx, "k1"); ok {
		t.Fatal("expected expired entry to be a miss")
	}
}

func TestInMemoryEvictsOldestWhenFull(t *testing.T) {
	c := NewInMemory(2)
	ctx := context.Background()
	c.Set(ctx, "a", []byte("1"), time.Minute)
	c.Set(ctx, "b", []byte("2"), time.Minute)
	c.Set(ctx, "c", []byte("3"), time.Minute) // evicts "a" (least recently used)

	if _, ok := c.Get(ctx, "a"); ok {
		t.Fatal("expected oldest key to be evicted")
	}
	if _, ok := c.Get(ctx, "b"); !ok {
		t.Fatal("expected b to survive eviction")
	}
	if _, ok := c.Get(ctx, "c"); !ok {
		t.Fatal("expected c to survive eviction")
	}
	if got := c.Len(); got != 2 {
		t.Fatalf("Len() = %d, want 2", got)
	}
}

func TestKeyForIsStableAndModelSensitive(t *testing.T) {
	body := []byte(`{"messages":[{"role":"user","content":"hi"}]}`)
	k1 := KeyFor("model-a", body)
	k2 := KeyFor("model-a", body)
	k3 := KeyFor("model-b", body)

	if k1 != k2 {
		t.Fatal("expected identical input to produce identical key")
	}
	if k1 == k3 {
		t.Fatal("expected different model to produce different key")
	}
}
