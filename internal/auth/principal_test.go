package auth_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/debankole/sbx/internal/auth"
	"github.com/debankole/sbx/internal/domain"
)

type countingLookup struct {
	calls atomic.Int64
	user  domain.User
	err   error
	delay time.Duration
}

func (c *countingLookup) UserBySubject(context.Context, string) (domain.User, error) {
	c.calls.Add(1)
	if c.delay > 0 {
		time.Sleep(c.delay)
	}
	return c.user, c.err
}

func TestResolverCachesLookups(t *testing.T) {
	user := domain.User{ID: uuid.New(), ExternalID: "sub-1", Email: "a@b.c"}
	lookup := &countingLookup{user: user}
	resolver := auth.NewResolver(lookup, time.Minute, time.Now)
	ctx := context.Background()

	for range 5 {
		principal, err := resolver.Resolve(ctx, auth.Claims{Subject: "sub-1"})
		if err != nil {
			t.Fatalf("Resolve: %v", err)
		}
		if principal.UserID != user.ID {
			t.Errorf("UserID = %v, want %v", principal.UserID, user.ID)
		}
	}

	// Without caching, a hot agent loop costs one database round-trip per
	// request just to turn a subject into a user id.
	if got := lookup.calls.Load(); got != 1 {
		t.Errorf("lookup called %d times, want 1", got)
	}
}

func TestResolverExpiresCacheEntries(t *testing.T) {
	lookup := &countingLookup{user: domain.User{ID: uuid.New(), ExternalID: "sub-1"}}
	now := time.Now()
	clock := func() time.Time { return now }
	resolver := auth.NewResolver(lookup, 30*time.Second, clock)
	ctx := context.Background()

	if _, err := resolver.Resolve(ctx, auth.Claims{Subject: "sub-1"}); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	now = now.Add(31 * time.Second)
	if _, err := resolver.Resolve(ctx, auth.Claims{Subject: "sub-1"}); err != nil {
		t.Fatalf("Resolve after expiry: %v", err)
	}

	if got := lookup.calls.Load(); got != 2 {
		t.Errorf("lookup called %d times, want 2 after the entry expired", got)
	}
}

func TestResolverCollapsesConcurrentMisses(t *testing.T) {
	lookup := &countingLookup{
		user:  domain.User{ID: uuid.New(), ExternalID: "sub-1"},
		delay: 50 * time.Millisecond,
	}
	resolver := auth.NewResolver(lookup, time.Minute, time.Now)

	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := resolver.Resolve(context.Background(), auth.Claims{Subject: "sub-1"}); err != nil {
				t.Errorf("Resolve: %v", err)
			}
		}()
	}
	wg.Wait()

	// A cold cache under a burst must not stampede the database.
	if got := lookup.calls.Load(); got != 1 {
		t.Errorf("lookup called %d times under concurrency, want 1", got)
	}
}

func TestResolverDoesNotCacheFailures(t *testing.T) {
	lookup := &countingLookup{err: domain.ErrNotFound}
	resolver := auth.NewResolver(lookup, time.Minute, time.Now)
	ctx := context.Background()

	for range 3 {
		if _, err := resolver.Resolve(ctx, auth.Claims{Subject: "ghost"}); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("Resolve = %v, want ErrNotFound", err)
		}
	}
	// Caching a miss would keep a newly provisioned user locked out for the
	// cache's lifetime.
	if got := lookup.calls.Load(); got != 3 {
		t.Errorf("lookup called %d times, want 3: failures must not be cached", got)
	}
}
