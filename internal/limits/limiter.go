// Package limits defines the rate-limiting contract. The implementation lives
// in the Redis store; this package holds the vocabulary and the route cost
// table so services and transport can talk about limits without importing a
// storage driver.
package limits

import (
	"context"
	"time"
)

// Rule is a bucket's shape: Burst is its capacity, RequestsPerMinute its refill rate.
type Rule struct {
	Burst             int
	RequestsPerMinute int
}

type Decision struct {
	Allowed    bool
	Limit      int
	Remaining  int
	RetryAfter time.Duration
}

type Limiter interface {
	// Allow consumes cost tokens from key's bucket, atomically. Exactly one key
	// per call: the middleware chain checks the identity bucket before touching
	// the database and the project bucket after membership is proven.
	Allow(ctx context.Context, key string, rule Rule, cost int) (Decision, error)
}

// DefaultCost is charged by any route without an entry in the table below.
const DefaultCost = 1

// routeCosts charges expensive endpoints proportionally instead of running a
// separate limiter per route.
var routeCosts = map[string]int{
	"POST /v1/projects":                       5,
	"POST /v1/projects/{projectId}/sandboxes": 5,
	"POST /v1/projects/{projectId}/members":   2,
}

// Cost returns the token cost for a matched route.
func Cost(method, routePattern string) int {
	if cost, ok := routeCosts[method+" "+routePattern]; ok {
		return cost
	}
	return DefaultCost
}

// Keys namespace the three limiter dimensions.
func UserKey(userID string) string       { return "rl:user:" + userID }
func ProjectKey(projectID string) string { return "rl:proj:" + projectID }
func IPKey(ip string) string             { return "rl:ip:" + ip }
