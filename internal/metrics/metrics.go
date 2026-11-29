// Package metrics defines the Prometheus metrics exported by the gateway.
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	RequestsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "llmgw_requests_total",
		Help: "Chat completion requests handled, by client key and outcome.",
	}, []string{"client", "outcome"}) // outcome: ok|error|rate_limited|cost_capped

	RequestDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "llmgw_request_duration_seconds",
		Help:    "End-to-end request latency as seen by the client.",
		Buckets: prometheus.ExponentialBuckets(0.05, 2, 12),
	}, []string{"client", "provider"})

	TokensTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "llmgw_tokens_total",
		Help: "Tokens processed, by client, provider and direction.",
	}, []string{"client", "provider", "direction"}) // direction: prompt|completion

	CostUSDTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "llmgw_cost_usd_total",
		Help: "Estimated USD cost of completed requests, by client and provider.",
	}, []string{"client", "provider"})

	FallbacksTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "llmgw_fallbacks_total",
		Help: "Times the gateway fell back from one provider/model to the next.",
	}, []string{"from_provider", "to_provider"})

	CacheHitsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "llmgw_cache_hits_total",
		Help: "Cache lookups, by hit/miss.",
	}, []string{"result"}) // result: hit|miss

	UpstreamErrorsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "llmgw_upstream_errors_total",
		Help: "Upstream provider errors, by provider and status class.",
	}, []string{"provider", "status_class"})
)
