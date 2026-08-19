// Package redisstore holds the Redis-backed rate limiter and OAuth state store.
package redisstore

import (
	"context"
	_ "embed"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/debankole/sbx/internal/limits"
)

//go:embed bucket.lua
var bucketScript string

type Limiter struct {
	client *redis.Client
	script *redis.Script
	now    func() time.Time
}

// NewLimiter builds a token-bucket limiter.
func NewLimiter(client *redis.Client, now func() time.Time) *Limiter {
	if now == nil {
		now = time.Now
	}
	return &Limiter{
		client: client,
		script: redis.NewScript(bucketScript),
		now:    now,
	}
}

var _ limits.Limiter = (*Limiter)(nil)

func (l *Limiter) Allow(ctx context.Context, key string, rule limits.Rule, cost int) (limits.Decision, error) {
	if rule.Burst <= 0 || rule.RequestsPerMinute <= 0 {
		return limits.Decision{}, fmt.Errorf("invalid rule: burst=%d rpm=%d", rule.Burst, rule.RequestsPerMinute)
	}
	if cost <= 0 {
		cost = limits.DefaultCost
	}

	ratePerMs := float64(rule.RequestsPerMinute) / 60000.0
	nowMs := l.now().UnixMilli()

	raw, err := l.script.Run(ctx, l.client, []string{key},
		nowMs, rule.Burst, ratePerMs, cost).Slice()
	if err != nil {
		return limits.Decision{}, fmt.Errorf("run limiter script: %w", err)
	}
	if len(raw) != 3 {
		return limits.Decision{}, fmt.Errorf("limiter script returned %d values, want 3", len(raw))
	}

	allowed, err := toInt(raw[0])
	if err != nil {
		return limits.Decision{}, err
	}
	remaining, err := toInt(raw[1])
	if err != nil {
		return limits.Decision{}, err
	}
	retryMs, err := toInt(raw[2])
	if err != nil {
		return limits.Decision{}, err
	}

	return limits.Decision{
		Allowed:    allowed == 1,
		Limit:      rule.Burst,
		Remaining:  remaining,
		RetryAfter: time.Duration(retryMs) * time.Millisecond,
	}, nil
}

func toInt(v any) (int, error) {
	n, ok := v.(int64)
	if !ok {
		return 0, fmt.Errorf("limiter script returned %T, want int64", v)
	}
	return int(n), nil
}
