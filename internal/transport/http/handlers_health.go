package httpapi

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
)

// Pinger reports dependency health for the readiness probe.
type Pinger interface {
	PingPostgres(ctx context.Context) error
	PingRedis(ctx context.Context) error
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, r, http.StatusOK, map[string]string{"status": "ok"})
}

// handleReadyz reports whether this replica can serve traffic.
func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	if err := s.deps.Pinger.PingPostgres(r.Context()); err != nil {
		WriteError(w, r, fmt.Errorf("postgres unavailable: %w", errUnavailable))
		return
	}

	body := map[string]string{"status": "ready", "redis": "ok"}
	if err := s.deps.Pinger.PingRedis(r.Context()); err != nil {
		slog.WarnContext(r.Context(), "redis unavailable, reporting ready but degraded",
			"error", err, "request_id", RequestIDFromContext(r.Context()))
		body["redis"] = "degraded"
	}
	WriteJSON(w, r, http.StatusOK, body)
}
