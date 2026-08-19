package auth

import (
	"context"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/debankole/sbx/internal/domain"
)

// UserLookup resolves a Hydra subject to a provisioned user.
type UserLookup interface {
	UserBySubject(ctx context.Context, subject string) (domain.User, error)
}

// Resolver turns verified claims into a Principal, caching the subject-to-user mapping.
type Resolver struct {
	lookup UserLookup
	ttl    time.Duration
	now    func() time.Time

	group singleflight.Group

	mu      sync.RWMutex
	entries map[string]cacheEntry
}

type cacheEntry struct {
	user      domain.User
	expiresAt time.Time
}

const maxCacheEntries = 10000

func NewResolver(lookup UserLookup, ttl time.Duration, now func() time.Time) *Resolver {
	if now == nil {
		now = time.Now
	}
	return &Resolver{
		lookup:  lookup,
		ttl:     ttl,
		now:     now,
		entries: make(map[string]cacheEntry),
	}
}

func (r *Resolver) Resolve(ctx context.Context, claims Claims) (domain.Principal, error) {
	if user, ok := r.cached(claims.Subject); ok {
		return principalOf(user, claims), nil
	}

	// singleflight collapses a burst of concurrent misses for the same subject into one query.
	result, err, _ := r.group.Do(claims.Subject, func() (any, error) {
		user, err := r.lookup.UserBySubject(ctx, claims.Subject)
		if err != nil {
			return nil, err
		}
		r.store(claims.Subject, user)
		return user, nil
	})
	if err != nil {
		return domain.Principal{}, err
	}
	return principalOf(result.(domain.User), claims), nil
}

func principalOf(user domain.User, claims Claims) domain.Principal {
	return domain.Principal{
		UserID:  user.ID,
		Subject: claims.Subject,
		Scopes:  claims.Scopes,
	}
}

func (r *Resolver) cached(subject string) (domain.User, bool) {
	r.mu.RLock()
	entry, ok := r.entries[subject]
	r.mu.RUnlock()
	if !ok || r.now().After(entry.expiresAt) {
		return domain.User{}, false
	}
	return entry.user, true
}

func (r *Resolver) store(subject string, user domain.User) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.entries) >= maxCacheEntries {
		r.entries = make(map[string]cacheEntry)
	}
	r.entries[subject] = cacheEntry{user: user, expiresAt: r.now().Add(r.ttl)}
}
