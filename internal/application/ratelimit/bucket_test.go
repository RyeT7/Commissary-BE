package ratelimit

import (
	"testing"
	"time"

	"commissary/internal/application/port"
)

func TestFirstRequestAllowedAndConsumesOneToken(t *testing.T) {
	p := Policy{Capacity: 5, RefillPerSec: 1}
	now := time.Unix(1000, 0)

	state, d := p.Take(port.BucketState{}, false, now)
	if !d.Allowed {
		t.Fatal("first request should be allowed")
	}
	if state.Tokens != 4 {
		t.Errorf("tokens = %v, want 4", state.Tokens)
	}
}

func TestBurstThenDenied(t *testing.T) {
	p := Policy{Capacity: 3, RefillPerSec: 1}
	now := time.Unix(1000, 0)

	state, _ := p.Take(port.BucketState{}, false, now)
	for i := 0; i < 2; i++ {
		var d Decision
		state, d = p.Take(state, true, now)
		if !d.Allowed {
			t.Fatalf("request %d within burst should be allowed", i+2)
		}
	}

	_, d := p.Take(state, true, now)
	if d.Allowed {
		t.Fatal("request beyond burst should be denied")
	}
	if d.RetryAfter < time.Second {
		t.Errorf("RetryAfter = %v, want at least 1s", d.RetryAfter)
	}
}

func TestRefillOverTime(t *testing.T) {
	p := Policy{Capacity: 10, RefillPerSec: 2}
	start := time.Unix(1000, 0)

	drained := port.BucketState{Tokens: 0, UpdatedAt: start}
	if _, d := p.Take(drained, true, start); d.Allowed {
		t.Fatal("empty bucket should deny")
	}

	_, d := p.Take(drained, true, start.Add(time.Second))
	if !d.Allowed {
		t.Fatal("one second of refill at 2/s should allow a request")
	}
}

func TestRefillIsCappedAtCapacity(t *testing.T) {
	p := Policy{Capacity: 4, RefillPerSec: 5}
	start := time.Unix(1000, 0)

	state, d := p.Take(port.BucketState{Tokens: 0, UpdatedAt: start}, true, start.Add(time.Hour))
	if !d.Allowed {
		t.Fatal("long idle bucket should allow")
	}
	if state.Tokens != 3 {
		t.Errorf("tokens = %v, want 3 (capped at capacity then one consumed)", state.Tokens)
	}
}

func TestClockSkewDoesNotGrantTokens(t *testing.T) {
	p := Policy{Capacity: 2, RefillPerSec: 1}
	start := time.Unix(1000, 0)

	state := port.BucketState{Tokens: 0, UpdatedAt: start}
	if _, d := p.Take(state, true, start.Add(-time.Hour)); d.Allowed {
		t.Fatal("a backwards clock must not refill the bucket")
	}
}

func TestPerMinute(t *testing.T) {
	p := PerMinute(60, 10)
	if p.Capacity != 10 {
		t.Errorf("capacity = %v, want 10", p.Capacity)
	}
	if p.RefillPerSec != 1 {
		t.Errorf("refill = %v, want 1/s", p.RefillPerSec)
	}
}
