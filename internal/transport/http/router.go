package httpapi

import (
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/debankole/sbx/internal/domain"
	"github.com/debankole/sbx/internal/limits"
)

// Deps is everything the HTTP layer needs.
type Deps struct {
	Logger      *slog.Logger
	Pinger      Pinger
	Verifier    TokenVerifier
	Resolver    PrincipalResolver
	Users       UserReader
	Flow        AuthFlow
	Provisioner Provisioner
	Projects    ProjectService
	Members     ProjectMembers
	Membership  MembershipChecker
	Sandboxes   SandboxService
	Limiter     limits.Limiter
	Plans       PlanSource
	RateLimits  RateLimitConfig
}

type Server struct {
	deps Deps
}

// NewRouter builds the request tree.
func NewRouter(deps Deps) http.Handler {
	if deps.Limiter == nil {
		panic("httpapi.NewRouter: deps.Limiter is nil")
	}
	if deps.Plans == nil {
		panic("httpapi.NewRouter: deps.Plans is nil")
	}

	s := &Server{deps: deps}
	r := chi.NewRouter()

	r.Use(LimitRequestBody(maxRequestBodyBytes))
	r.Use(RequestID)
	r.Use(RequestLogger(deps.Logger))
	r.Use(middleware.Recoverer)
	r.Use(middleware.Timeout(30 * time.Second))

	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		WriteError(w, r, fmt.Errorf("%w: no such route", domain.ErrNotFound))
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, r, http.StatusMethodNotAllowed, errorBody{
			Code:      "method_not_allowed",
			Message:   "method not allowed",
			RequestID: RequestIDFromContext(r.Context()),
		})
	})

	r.Get("/healthz", s.handleHealthz)
	r.Get("/readyz", s.handleReadyz)
	r.Handle("/metrics", promhttp.Handler())

	validate, err := SpecValidator()
	if err != nil {
		panic(fmt.Sprintf("build openapi validator: %v", err))
	}

	// /auth: contract validation, then per-IP limiting — no identity exists
	// yet, so the client address is the only available key.
	auth := r.With(validate, RateLimitIP(deps.Limiter, deps.RateLimits))
	auth.Get("/auth/login", s.handleAuthLogin)
	auth.Get("/auth/callback", s.handleAuthCallback)
	auth.Post("/auth/refresh", s.handleAuthRefresh)

	// /v1: contract validation, then auth, then the identity rate-limit bucket
	v1 := r.With(validate, Authenticate(deps.Verifier, deps.Resolver), RateLimitIdentity(deps.Limiter, deps.RateLimits))
	v1.Get("/v1/me", s.handleGetMe)
	v1.Post("/v1/projects", s.handleCreateProject)
	v1.Get("/v1/projects", s.handleListProjects)

	// Project-scoped routes additionally require membership, then the
	// project's own plan-derived bucket. The bucket runs only after
	// membership is proven.
	project := v1.With(RequireProjectMember(deps.Membership), RateLimitProject(deps.Limiter, deps.Plans))
	project.Get("/v1/projects/{projectId}", s.handleGetProject)
	project.Post("/v1/projects/{projectId}/members", s.handleAddMember)
	project.Get("/v1/projects/{projectId}/members", s.handleListMembers)
	project.Post("/v1/projects/{projectId}/sandboxes", s.handleCreateSandbox)
	project.Get("/v1/projects/{projectId}/sandboxes", s.handleListSandboxes)

	sandbox := v1.With(RequireSandboxMember(deps.Membership), RateLimitProject(deps.Limiter, deps.Plans))
	sandbox.Delete("/v1/sandboxes/{sandboxId}", s.handleStopSandbox)

	return r
}
