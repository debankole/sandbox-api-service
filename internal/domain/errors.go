package domain

import "errors"

// These sentinels are the vocabulary services use to signal failure. The
// transport layer maps them to HTTP statuses.
var (
	ErrNotFound = errors.New("not found")

	ErrConflict        = errors.New("conflict")
	ErrInvalidArgument = errors.New("invalid argument")

	// ErrQuotaExceeded means a plan's concurrent-sandbox limit is reached.
	// Waiting does not help; the caller must stop a sandbox.
	ErrQuotaExceeded = errors.New("quota exceeded")

	// ErrRateLimited means a token bucket is empty. Waiting does help.
	ErrRateLimited = errors.New("rate limited")

	ErrUnauthenticated = errors.New("unauthenticated")

	// ErrEmailTaken arises when two Hydra subjects resolve to one email
	// address; users.email is UNIQUE, so this is a 409 rather than a 500.
	ErrEmailTaken = errors.New("email already registered")
)
