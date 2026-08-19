package redisstore_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/debankole/sbx/internal/limits"
	redisstore "github.com/debankole/sbx/internal/store/redis"
	"github.com/debankole/sbx/internal/testsupport"
)

// clock is a hand-controlled time source.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func newLimiter(t *testing.T) (*redisstore.Limiter, *clock) {
	t.Helper()
	client := testsupport.Redis(t)
	clk := &clock{now: time.Date(2026, 8, 18, 12, 0, 0, 0, time.UTC)}
	return redisstore.NewLimiter(client, clk.Now), clk
}

func TestLimiterAllowsBurstThenRejects(t *testing.T) {
	limiter, _ := newLimiter(t)
	ctx := context.Background()
	rule := limits.Rule{Burst: 3, RequestsPerMinute: 60}

	for i := range 3 {
		decision, err := limiter.Allow(ctx, "rl:user:burst", rule, 1)
		if err != nil {
			t.Fatalf("Allow #%d: %v", i, err)
		}
		if !decision.Allowed {
			t.Fatalf("request %d rejected, want allowed within burst", i)
		}
		if want := 2 - i; decision.Remaining != want {
			t.Errorf("Remaining after %d = %d, want %d", i+1, decision.Remaining, want)
		}
	}

	decision, err := limiter.Allow(ctx, "rl:user:burst", rule, 1)
	if err != nil {
		t.Fatalf("Allow: %v", err)
	}
	if decision.Allowed {
		t.Error("fourth request allowed, want rejected once the burst is spent")
	}
	if decision.RetryAfter <= 0 {
		t.Error("RetryAfter = 0 on rejection, want a positive wait so clients can back off")
	}
	if decision.Limit != 3 {
		t.Errorf("Limit = %d, want 3", decision.Limit)
	}
}

func TestLimiterRefillsOverTime(t *testing.T) {
	limiter, clk := newLimiter(t)
	ctx := context.Background()
	rule := limits.Rule{Burst: 2, RequestsPerMinute: 60} // one token per second

	for range 2 {
		if _, err := limiter.Allow(ctx, "rl:user:refill", rule, 1); err != nil {
			t.Fatalf("Allow: %v", err)
		}
	}
	decision, err := limiter.Allow(ctx, "rl:user:refill", rule, 1)
	if err != nil {
		t.Fatalf("Allow: %v", err)
	}
	if decision.Allowed {
		t.Fatal("bucket not exhausted after spending the burst")
	}

	clk.Advance(1100 * time.Millisecond) // one token's worth
	decision, err = limiter.Allow(ctx, "rl:user:refill", rule, 1)
	if err != nil {
		t.Fatalf("Allow after refill: %v", err)
	}
	if !decision.Allowed {
		t.Error("request rejected after a full token refilled")
	}
}

func TestLimiterRefillIsCappedAtBurst(t *testing.T) {
	limiter, clk := newLimiter(t)
	ctx := context.Background()
	rule := limits.Rule{Burst: 2, RequestsPerMinute: 60}

	if _, err := limiter.Allow(ctx, "rl:user:cap", rule, 1); err != nil {
		t.Fatalf("Allow: %v", err)
	}
	// An hour of idleness must not accumulate an hour of tokens, or the first
	// burst after a quiet period would be unbounded.
	clk.Advance(time.Hour)

	for i := range 2 {
		decision, err := limiter.Allow(ctx, "rl:user:cap", rule, 1)
		if err != nil {
			t.Fatalf("Allow #%d: %v", i, err)
		}
		if !decision.Allowed {
			t.Fatalf("request %d rejected, want burst available after idling", i)
		}
	}
	decision, err := limiter.Allow(ctx, "rl:user:cap", rule, 1)
	if err != nil {
		t.Fatalf("Allow: %v", err)
	}
	if decision.Allowed {
		t.Error("third request allowed, want the bucket capped at Burst = 2")
	}
}

func TestLimiterChargesWeightedCost(t *testing.T) {
	limiter, _ := newLimiter(t)
	ctx := context.Background()
	rule := limits.Rule{Burst: 10, RequestsPerMinute: 60}

	decision, err := limiter.Allow(ctx, "rl:user:cost", rule, 5)
	if err != nil {
		t.Fatalf("Allow: %v", err)
	}
	if !decision.Allowed {
		t.Fatal("cost-5 request rejected against a 10-token bucket")
	}
	if decision.Remaining != 5 {
		t.Errorf("Remaining = %d, want 5 after a cost-5 request", decision.Remaining)
	}

	if _, err := limiter.Allow(ctx, "rl:user:cost", rule, 5); err != nil {
		t.Fatalf("Allow: %v", err)
	}
	decision, err = limiter.Allow(ctx, "rl:user:cost", rule, 1)
	if err != nil {
		t.Fatalf("Allow: %v", err)
	}
	if decision.Allowed {
		t.Error("request allowed after two cost-5 requests drained the bucket")
	}
}

func TestLimiterAdmitsExactlyOneUnderConcurrency(t *testing.T) {
	limiter, _ := newLimiter(t)
	ctx := context.Background()
	rule := limits.Rule{Burst: 1, RequestsPerMinute: 60}

	const goroutines = 20
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		allowed int
	)
	for range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			decision, err := limiter.Allow(ctx, "rl:user:race", rule, 1)
			if err != nil {
				return
			}
			if decision.Allowed {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if allowed != 1 {
		t.Errorf("allowed = %d, want exactly 1 from a single-token bucket", allowed)
	}
}
