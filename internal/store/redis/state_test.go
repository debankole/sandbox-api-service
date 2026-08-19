package redisstore_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/debankole/sbx/internal/domain"
	redisstore "github.com/debankole/sbx/internal/store/redis"
	"github.com/debankole/sbx/internal/testsupport"
)

func TestStateStoreTakeIsSingleUse(t *testing.T) {
	store := redisstore.NewStateStore(testsupport.Redis(t))
	ctx := context.Background()

	if err := store.Put(ctx, "state-abc", "verifier-xyz", 10*time.Minute); err != nil {
		t.Fatalf("Put: %v", err)
	}

	verifier, err := store.Take(ctx, "state-abc")
	if err != nil {
		t.Fatalf("Take: %v", err)
	}
	if verifier != "verifier-xyz" {
		t.Errorf("verifier = %q, want %q", verifier, "verifier-xyz")
	}

	// A replayed callback must find nothing: GETDEL makes consumption atomic.
	if _, err := store.Take(ctx, "state-abc"); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("second Take() = %v, want ErrInvalidArgument", err)
	}
}

func TestStateStoreTakeRejectsUnknownState(t *testing.T) {
	store := redisstore.NewStateStore(testsupport.Redis(t))

	if _, err := store.Take(context.Background(), "never-issued"); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Take(unknown) = %v, want ErrInvalidArgument", err)
	}
}
