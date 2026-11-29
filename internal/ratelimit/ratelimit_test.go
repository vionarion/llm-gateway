package ratelimit

import "testing"

func TestAllowBurstThenThrottle(t *testing.T) {
	l := New(1, 3) // 1 rps, burst 3
	key := "k1"
	for i := 0; i < 3; i++ {
		if !l.Allow(key) {
			t.Fatalf("expected request %d within burst to be allowed", i)
		}
	}
	if l.Allow(key) {
		t.Fatalf("expected 4th immediate request to be throttled")
	}
}

func TestSeparateKeysIndependent(t *testing.T) {
	l := New(1, 1)
	if !l.Allow("a") {
		t.Fatal("expected first request for key a to be allowed")
	}
	if !l.Allow("b") {
		t.Fatal("expected first request for key b to be allowed independently of key a")
	}
	if l.Allow("a") {
		t.Fatal("expected second immediate request for key a to be throttled")
	}
}
