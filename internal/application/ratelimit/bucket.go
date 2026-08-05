package ratelimit

import (
	"context"
	"math"
	"time"

	"commissary/internal/application/port"
)

type Policy struct {
	Capacity     float64
	RefillPerSec float64
}

func PerMinute(rate float64, burst float64) Policy {
	return Policy{Capacity: burst, RefillPerSec: rate / 60}
}

type Decision struct {
	Allowed    bool
	RetryAfter time.Duration
}

func (p Policy) Take(state port.BucketState, found bool, now time.Time) (port.BucketState, Decision) {
	tokens := p.Capacity
	if found {
		elapsed := now.Sub(state.UpdatedAt).Seconds()
		if elapsed < 0 {
			elapsed = 0
		}
		tokens = math.Min(p.Capacity, state.Tokens+elapsed*p.RefillPerSec)
	}

	if tokens >= 1 {
		return port.BucketState{Tokens: tokens - 1, UpdatedAt: now}, Decision{Allowed: true}
	}

	retry := time.Duration(0)
	if p.RefillPerSec > 0 {
		retry = time.Duration((1 - tokens) / p.RefillPerSec * float64(time.Second))
	}
	if retry < time.Second {
		retry = time.Second
	}
	return port.BucketState{Tokens: tokens, UpdatedAt: now}, Decision{RetryAfter: retry}
}

type Limiter struct {
	store port.RateLimitStore
	now   func() time.Time
}

func NewLimiter(store port.RateLimitStore) *Limiter {
	return &Limiter{store: store, now: func() time.Time { return time.Now().UTC() }}
}

func (l *Limiter) Allow(ctx context.Context, key string, p Policy) (Decision, error) {
	if l == nil || l.store == nil {
		return Decision{Allowed: true}, nil
	}
	var decision Decision
	allowed, err := l.store.Update(ctx, key, func(state port.BucketState, found bool) (port.BucketState, bool) {
		next, d := p.Take(state, found, l.now())
		decision = d
		return next, d.Allowed
	})
	if err != nil {
		return Decision{Allowed: true}, err
	}
	decision.Allowed = allowed
	return decision, nil
}
