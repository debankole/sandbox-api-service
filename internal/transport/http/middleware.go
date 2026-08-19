package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"

	"github.com/debankole/sbx/internal/auth"
	"github.com/debankole/sbx/internal/domain"
	"github.com/debankole/sbx/internal/limits"
	"github.com/debankole/sbx/internal/observability"
)

const maxRequestBodyBytes = 1 << 20

// LimitRequestBody caps every request body before anything downstream can read it.
func LimitRequestBody(limit int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Body != nil {
				r.Body = http.MaxBytesReader(w, r.Body, limit)
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequestID stamps every request with an identifier, echoes it in a header, and
// puts it in the context.
func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-Id")
		if id == "" {
			generated, err := uuid.NewV7()
			if err != nil {
				id = "unknown"
			} else {
				id = generated.String()
			}
		}
		w.Header().Set("X-Request-Id", id)
		next.ServeHTTP(w, r.WithContext(ContextWithRequestID(r.Context(), id)))
	})
}

// RequestLogger emits one line per request with the fields an operator needs.
func RequestLogger(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)

			next.ServeHTTP(ww, r)

			observability.RecordRequest(normalizeMethod(r.Method), routePattern(r),
				strconv.Itoa(ww.Status()), time.Since(start).Seconds())

			logger.InfoContext(r.Context(), "request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", ww.Status(),
				"bytes", ww.BytesWritten(),
				"duration_ms", time.Since(start).Milliseconds(),
				"request_id", RequestIDFromContext(r.Context()),
			)
		})
	}
}

var knownHTTPMethods = map[string]bool{
	http.MethodGet:     true,
	http.MethodHead:    true,
	http.MethodPost:    true,
	http.MethodPut:     true,
	http.MethodPatch:   true,
	http.MethodDelete:  true,
	http.MethodConnect: true,
	http.MethodOptions: true,
	http.MethodTrace:   true,
}

// normalizeMethod collapses anything outside the nine known HTTP methods to
// "other" before it is ever used as a metric label.
func normalizeMethod(method string) string {
	if knownHTTPMethods[method] {
		return method
	}
	return "other"
}

// clientIP extracts the caller's address for the unauthenticated rate limiter.
func clientIP(r *http.Request, trustedProxyHops int) string {
	remote := hostOnly(r.RemoteAddr)

	if trustedProxyHops <= 0 {
		return remote
	}

	forwarded := r.Header.Get("X-Forwarded-For")
	if forwarded == "" {
		return remote
	}

	entries := strings.Split(forwarded, ",")
	idx := len(entries) - trustedProxyHops
	if idx < 0 {
		return remote
	}
	return hostOnly(strings.TrimSpace(entries[idx]))
}

// hostOnly strips a trailing ":port" from addr, tolerating a bare IPv6.
func hostOnly(addr string) string {
	if addr == "" {
		return addr
	}
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return host
	}
	return strings.Trim(addr, "[]")
}

type principalKey struct{}

func ContextWithPrincipal(ctx context.Context, p domain.Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

func PrincipalFromContext(ctx context.Context) (domain.Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(domain.Principal)
	return p, ok
}

type TokenVerifier interface {
	Verify(ctx context.Context, raw string) (auth.Claims, error)
}

type PrincipalResolver interface {
	Resolve(ctx context.Context, claims auth.Claims) (domain.Principal, error)
}

// Authenticate verifies the bearer token and attaches the resolved principal.
func Authenticate(verifier TokenVerifier, resolver PrincipalResolver) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, ok := bearerToken(r)
			if !ok {
				WriteError(w, r, fmt.Errorf("%w: bearer token required", domain.ErrUnauthenticated))
				return
			}

			claims, err := verifier.Verify(r.Context(), raw)
			if err != nil {
				WriteError(w, r, fmt.Errorf("%w: invalid token", domain.ErrUnauthenticated))
				return
			}

			principal, err := resolver.Resolve(r.Context(), claims)
			if err != nil {
				if errors.Is(err, domain.ErrNotFound) {
					WriteError(w, r, fmt.Errorf("%w: unknown subject", domain.ErrUnauthenticated))
					return
				}
				WriteError(w, r, err)
				return
			}

			next.ServeHTTP(w, r.WithContext(ContextWithPrincipal(r.Context(), principal)))
		})
	}
}

func bearerToken(r *http.Request) (string, bool) {
	header := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if len(header) <= len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return "", false
	}
	token := strings.TrimSpace(header[len(prefix):])
	return token, token != ""
}

type projectIDKey struct{}

func ContextWithProjectID(ctx context.Context, id uuid.UUID) context.Context {
	return context.WithValue(ctx, projectIDKey{}, id)
}

func ProjectIDFromContext(ctx context.Context) (uuid.UUID, bool) {
	id, ok := ctx.Value(projectIDKey{}).(uuid.UUID)
	return id, ok
}

// MembershipChecker answers the two authorization questions this API asks.
type MembershipChecker interface {
	IsMember(ctx context.Context, projectID, userID uuid.UUID) (bool, error)
	ProjectForSandbox(ctx context.Context, sandboxID, userID uuid.UUID) (uuid.UUID, error)
}

// RequireProjectMember gates routes carrying {projectId}. On success the project
// id is put in the context.
func RequireProjectMember(checker MembershipChecker) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			principal, ok := PrincipalFromContext(r.Context())
			if !ok {
				WriteError(w, r, domain.ErrUnauthenticated)
				return
			}
			projectID, err := uuid.Parse(chi.URLParam(r, "projectId"))
			if err != nil {
				WriteError(w, r, fmt.Errorf("%w: projectId must be a uuid", domain.ErrInvalidArgument))
				return
			}

			member, err := checker.IsMember(r.Context(), projectID, principal.UserID)
			if err != nil {
				WriteError(w, r, err)
				return
			}
			if !member {
				WriteError(w, r, fmt.Errorf("%w: project", domain.ErrNotFound))
				return
			}

			next.ServeHTTP(w, r.WithContext(ContextWithProjectID(r.Context(), projectID)))
		})
	}
}

// RequireSandboxMember gates routes carrying {sandboxId}, where the project is
// not in the URL. Resolution and authorization are the same query.
func RequireSandboxMember(checker MembershipChecker) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			principal, ok := PrincipalFromContext(r.Context())
			if !ok {
				WriteError(w, r, domain.ErrUnauthenticated)
				return
			}
			sandboxID, err := uuid.Parse(chi.URLParam(r, "sandboxId"))
			if err != nil {
				WriteError(w, r, fmt.Errorf("%w: sandboxId must be a uuid", domain.ErrInvalidArgument))
				return
			}

			projectID, err := checker.ProjectForSandbox(r.Context(), sandboxID, principal.UserID)
			if err != nil {
				WriteError(w, r, err)
				return
			}
			next.ServeHTTP(w, r.WithContext(ContextWithProjectID(r.Context(), projectID)))
		})
	}
}

// PlanSource supplies the limits for a project's tier.
type PlanSource interface {
	PlanForProject(ctx context.Context, projectID uuid.UUID) (domain.Plan, error)
}

// RateLimitConfig holds the limits that are not plan-derived.
type RateLimitConfig struct {
	UserRPM          int
	UserBurst        int
	IPRPM            int
	IPBurst          int
	TrustedProxyHops int
}

// RateLimitIP guards the unauthenticated auth routes, where no identity exists
// yet and the client address is the only available key.
func RateLimitIP(limiter limits.Limiter, cfg RateLimitConfig) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rule := limits.Rule{Burst: cfg.IPBurst, RequestsPerMinute: cfg.IPRPM}
			if !enforce(w, r, limiter, limits.IPKey(clientIP(r, cfg.TrustedProxyHops)), rule, limits.DefaultCost) {
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RateLimitIdentity runs before any database work, so a flood of requests that
// will fail authorization costs one Redis round-trip rather than a membership
// query each.
func RateLimitIdentity(limiter limits.Limiter, cfg RateLimitConfig) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			principal, ok := PrincipalFromContext(r.Context())
			if !ok {
				WriteError(w, r, domain.ErrUnauthenticated)
				return
			}
			rule := limits.Rule{Burst: cfg.UserBurst, RequestsPerMinute: cfg.UserRPM}
			cost := limits.Cost(r.Method, routePattern(r))
			if !enforce(w, r, limiter, limits.UserKey(principal.UserID.String()), rule, cost) {
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RateLimitProject applies the project's plan limits. It must be mounted after
// RequireProjectMember: a project's bucket may only be drained by its own
// members.
func RateLimitProject(limiter limits.Limiter, plans PlanSource) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			projectID, ok := ProjectIDFromContext(r.Context())
			if !ok {
				WriteError(w, r, fmt.Errorf("%w: project", domain.ErrNotFound))
				return
			}
			plan, err := plans.PlanForProject(r.Context(), projectID)
			if err != nil {
				WriteError(w, r, err)
				return
			}

			rule := limits.Rule{Burst: plan.Burst, RequestsPerMinute: plan.RequestsPerMinute}
			if rule.Burst <= 0 || rule.RequestsPerMinute <= 0 {
				slog.ErrorContext(r.Context(), "plan has a non-positive rate limit rule, failing open",
					"project_id", projectID, "plan_id", plan.ID,
					"burst", rule.Burst, "requests_per_minute", rule.RequestsPerMinute,
					"request_id", RequestIDFromContext(r.Context()))
				observability.RecordRateLimitDecision("project", "invalid_rule")
				next.ServeHTTP(w, r)
				return
			}
			cost := limits.Cost(r.Method, routePattern(r))
			if !enforce(w, r, limiter, limits.ProjectKey(projectID.String()), rule, cost) {
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// enforce consumes tokens and writes the rate-limit headers. It returns false
// when the request has been rejected and a response already written.
//
// Tokens consumed by an earlier stage are not refunded when a later stage
// rejects: a rejected request still cost the caller an attempt, and refunding
// would let a client probe a rate-limited project for free.
func enforce(w http.ResponseWriter, r *http.Request, limiter limits.Limiter, key string, rule limits.Rule, cost int) bool {
	decision, err := limiter.Allow(r.Context(), key, rule, cost)
	if err != nil {
		slog.ErrorContext(r.Context(), "rate limiter unavailable, failing open",
			"error", err, "key", key, "request_id", RequestIDFromContext(r.Context()))
		observability.RecordRateLimitDecision(keyKind(key), "error")
		return true
	}

	w.Header().Set("X-RateLimit-Limit", strconv.Itoa(decision.Limit))
	w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(decision.Remaining))
	w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(
		time.Now().Add(resetAfter(rule, decision)).Unix(), 10))

	if !decision.Allowed {
		observability.RecordRateLimitDecision(keyKind(key), "reject")
		seconds := int(math.Ceil(decision.RetryAfter.Seconds()))
		WriteRateLimited(w, r, seconds)
		return false
	}
	observability.RecordRateLimitDecision(keyKind(key), "allow")
	return true
}

// resetAfter reports how long until the bucket is back at full capacity.
func resetAfter(rule limits.Rule, decision limits.Decision) time.Duration {
	if !decision.Allowed {
		return decision.RetryAfter
	}
	deficit := decision.Limit - decision.Remaining
	if deficit <= 0 || rule.RequestsPerMinute <= 0 {
		return 0
	}
	perToken := time.Minute / time.Duration(rule.RequestsPerMinute)
	return time.Duration(deficit) * perToken
}

func routePattern(r *http.Request) string {
	if rc := chi.RouteContext(r.Context()); rc != nil {
		return rc.RoutePattern()
	}
	return r.URL.Path
}

func keyKind(key string) string {
	switch {
	case strings.HasPrefix(key, "rl:user:"):
		return "user"
	case strings.HasPrefix(key, "rl:proj:"):
		return "project"
	case strings.HasPrefix(key, "rl:ip:"):
		return "ip"
	default:
		return "other"
	}
}
