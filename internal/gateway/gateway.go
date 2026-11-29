// Package gateway implements the OpenAI-compatible reverse proxy: request
// auth, rate limiting, cost caps, response caching, provider fallback with
// retries, and streaming passthrough.
package gateway

import (
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/vionarion/llm-gateway/internal/cache"
	"github.com/vionarion/llm-gateway/internal/config"
	"github.com/vionarion/llm-gateway/internal/costcap"
	"github.com/vionarion/llm-gateway/internal/provider"
	"github.com/vionarion/llm-gateway/internal/ratelimit"
)

type ChainEntry struct {
	Provider string
	Model    string
}

type Gateway struct {
	cfg       *config.Config
	providers map[string]provider.Provider
	chain     []ChainEntry
	limiter   *ratelimit.Limiter
	costs     *costcap.Tracker
	cache     cache.Cache
	log       *slog.Logger
}

func New(cfg *config.Config, providers map[string]provider.Provider, cacheBackend cache.Cache, log *slog.Logger) (*Gateway, error) {
	chain := make([]ChainEntry, 0, len(cfg.Fallback.Chain))
	for _, s := range cfg.Fallback.Chain {
		parts := strings.SplitN(s, ":", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("invalid fallback chain entry %q, want provider:model", s)
		}
		if _, ok := providers[parts[0]]; !ok {
			return nil, fmt.Errorf("fallback chain references unknown provider %q", parts[0])
		}
		chain = append(chain, ChainEntry{Provider: parts[0], Model: parts[1]})
	}
	if len(chain) == 0 {
		return nil, fmt.Errorf("fallback chain is empty")
	}

	pricing := cfg.Pricing

	return &Gateway{
		cfg:       cfg,
		providers: providers,
		chain:     chain,
		limiter:   ratelimit.New(cfg.RateLimit.DefaultRPS, cfg.RateLimit.DefaultBurst),
		costs:     costcap.New(cfg.CostCap, toCostcapPricing(pricing)),
		cache:     cacheBackend,
		log:       log,
	}, nil
}

func toCostcapPricing(p map[string]config.ModelPricing) map[string]config.ModelPricing {
	return p
}

// backoff returns the delay before retry attempt n (0-indexed), with full
// jitter, capped at maxBackoff.
func backoff(n int, base, max time.Duration) time.Duration {
	d := base << n
	if d > max || d <= 0 {
		d = max
	}
	return d
}
