// Package metrics provides Prometheus metrics for the GitHub proxy.
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	// RequestsTotal counts the total number of proxied requests.
	RequestsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "github_proxy_requests_total",
			Help: "Total number of proxied requests",
		},
		[]string{"method", "status_code", "app_name"},
	)

	// RequestDuration tracks the duration of proxied requests.
	RequestDuration = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "github_proxy_request_duration_seconds",
			Help:    "Duration of proxied requests in seconds",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"method", "app_name"},
	)

	// RateLimitRemaining tracks the remaining rate limit for each app.
	RateLimitRemaining = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "github_proxy_rate_limit_remaining",
			Help: "Remaining rate limit for each GitHub App",
		},
		[]string{"app_name"},
	)

	// RateLimitUsed tracks the used rate limit for each app.
	RateLimitUsed = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "github_proxy_rate_limit_used",
			Help: "Used rate limit for each GitHub App",
		},
		[]string{"app_name"},
	)

	// RateLimitLimit tracks the rate limit ceiling for each app.
	RateLimitLimit = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "github_proxy_rate_limit_limit",
			Help: "Rate limit ceiling for each GitHub App",
		},
		[]string{"app_name"},
	)

	// CacheHits counts cache hits and misses.
	CacheHits = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "github_proxy_cache_hits_total",
			Help: "Total number of cache hits and misses",
		},
		[]string{"result"}, // "hit" or "miss"
	)

	// CircuitBreakerState tracks circuit breaker state for each app.
	// 0 = closed (healthy), 1 = open (failing), 2 = half-open (testing)
	CircuitBreakerState = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "github_proxy_circuit_breaker_state",
			Help: "Circuit breaker state: 0=closed, 1=open, 2=half-open",
		},
		[]string{"app_name"},
	)

	// AppExhausted tracks whether an app is rate limit exhausted.
	// 0 = available, 1 = exhausted
	AppExhausted = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "github_proxy_app_exhausted",
			Help: "Whether app is rate limit exhausted: 0=available, 1=exhausted",
		},
		[]string{"app_name"},
	)
)

// UpdateRateLimitMetrics updates the rate limit gauges for an app.
func UpdateRateLimitMetrics(appName string, limit, remaining, used int) {
	RateLimitLimit.WithLabelValues(appName).Set(float64(limit))
	RateLimitRemaining.WithLabelValues(appName).Set(float64(remaining))
	RateLimitUsed.WithLabelValues(appName).Set(float64(used))
}
