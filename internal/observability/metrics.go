package observability

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	rateLimitDecisions = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "sbx_rate_limit_decisions_total",
		Help: "Rate limit decisions by key kind and outcome.",
	}, []string{"key_kind", "decision"})

	quotaRejections = promauto.NewCounter(prometheus.CounterOpts{
		Name: "sbx_sandbox_quota_rejections_total",
		Help: "Sandbox creations rejected because a plan's concurrency limit was reached.",
	})

	requestDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "sbx_http_request_duration_seconds",
		Help:    "Request duration by route and status.",
		Buckets: prometheus.DefBuckets,
	}, []string{"method", "route", "status"})
)

func RecordRateLimitDecision(keyKind, decision string) {
	rateLimitDecisions.WithLabelValues(keyKind, decision).Inc()
}

func RecordQuotaRejection() { quotaRejections.Inc() }

func RecordRequest(method, route, status string, seconds float64) {
	requestDuration.WithLabelValues(method, route, status).Observe(seconds)
}
