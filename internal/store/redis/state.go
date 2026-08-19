package redisstore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/debankole/sbx/internal/domain"
)

// StateStore holds in-flight OAuth flows.
type StateStore struct {
	client *redis.Client
}

func NewStateStore(client *redis.Client) *StateStore {
	return &StateStore{client: client}
}

func (s *StateStore) Put(ctx context.Context, state, verifier string, ttl time.Duration) error {
	if err := s.client.Set(ctx, stateKey(state), verifier, ttl).Err(); err != nil {
		return fmt.Errorf("store oauth state: %w", err)
	}
	return nil
}

// Take consumes a state atomically.
func (s *StateStore) Take(ctx context.Context, state string) (string, error) {
	verifier, err := s.client.GetDel(ctx, stateKey(state)).Result()
	if errors.Is(err, redis.Nil) {
		return "", fmt.Errorf("%w: unknown or expired state", domain.ErrInvalidArgument)
	}
	if err != nil {
		return "", fmt.Errorf("take oauth state: %w", err)
	}
	return verifier, nil
}

func stateKey(state string) string { return "oauth:state:" + state }
