package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/vionarion/llm-gateway/internal/cache"
	"github.com/vionarion/llm-gateway/internal/logging"
	"github.com/vionarion/llm-gateway/internal/metrics"
	"github.com/vionarion/llm-gateway/internal/provider"
)

const maxBodyBytes = 2 << 20 // 2MiB, generous for chat completion payloads

func (g *Gateway) Routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/chat/completions", g.handleChatCompletions)
	mux.HandleFunc("/healthz", g.handleHealthz)
	mux.HandleFunc("/readyz", g.handleReadyz)
	return mux
}

func (g *Gateway) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"status":"ok"}`))
}

func (g *Gateway) handleReadyz(w http.ResponseWriter, _ *http.Request) {
	// Ready as soon as the process is up: the gateway has no required
	// external dependency at startup (providers/cache are dialed lazily).
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"status":"ready"}`))
}

func (g *Gateway) handleChatCompletions(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	client, ok := g.clientFor(r)
	if !ok {
		metrics.RequestsTotal.WithLabelValues("unknown", "unauthorized").Inc()
		http.Error(w, `{"error":"invalid or missing API key"}`, http.StatusUnauthorized)
		return
	}

	if !g.limiter.Allow(client) {
		metrics.RequestsTotal.WithLabelValues(client, "rate_limited").Inc()
		http.Error(w, `{"error":"rate limit exceeded"}`, http.StatusTooManyRequests)
		return
	}
	if allowed, err := g.costs.Allow(client); !allowed {
		metrics.RequestsTotal.WithLabelValues(client, "cost_capped").Inc()
		http.Error(w, `{"error":"`+logging.Redact(err.Error())+`"}`, http.StatusPaymentRequired)
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, maxBodyBytes))
	if err != nil {
		http.Error(w, `{"error":"failed to read request body"}`, http.StatusBadRequest)
		return
	}
	req, err := provider.DecodeChatRequest(body)
	if err != nil {
		http.Error(w, `{"error":"invalid JSON body"}`, http.StatusBadRequest)
		return
	}

	g.log.Info("request received", "client", client, "model", req.Model, "stream", req.Stream)

	if req.Stream {
		g.handleStream(w, r.Context(), client, req, start)
		return
	}
	g.handleNonStream(w, r.Context(), client, req, start)
}

func (g *Gateway) handleNonStream(w http.ResponseWriter, ctx context.Context, client string, req *provider.ChatRequest, start time.Time) {
	var cacheKey string
	if g.cache != nil {
		cacheKey = cache.KeyFor(req.Model, mustJSON(req.Raw))
		if cached, hit := g.cache.Get(ctx, cacheKey); hit {
			metrics.CacheHitsTotal.WithLabelValues("hit").Inc()
			metrics.RequestsTotal.WithLabelValues(client, "ok").Inc()
			w.Header().Set("X-Cache", "HIT")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(cached)
			return
		}
		metrics.CacheHitsTotal.WithLabelValues("miss").Inc()
	}

	resp, usedProvider, err := g.dispatchNonStream(ctx, client, req)
	metrics.RequestDuration.WithLabelValues(client, usedProvider).Observe(time.Since(start).Seconds())

	if err != nil {
		metrics.RequestsTotal.WithLabelValues(client, "error").Inc()
		g.log.Error("all providers exhausted", "client", client, "error", logging.Redact(err.Error()))
		http.Error(w, `{"error":"all providers failed or unavailable"}`, http.StatusBadGateway)
		return
	}

	cost := g.costs.Record(client, resp.Model, resp.Usage.PromptTokens, resp.Usage.CompletionTokens)
	metrics.TokensTotal.WithLabelValues(client, usedProvider, "prompt").Add(float64(resp.Usage.PromptTokens))
	metrics.TokensTotal.WithLabelValues(client, usedProvider, "completion").Add(float64(resp.Usage.CompletionTokens))
	metrics.CostUSDTotal.WithLabelValues(client, usedProvider).Add(cost)
	metrics.RequestsTotal.WithLabelValues(client, "ok").Inc()

	if resp.StatusCode >= 400 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(resp.Body)
		return
	}

	if g.cache != nil && cacheKey != "" {
		g.cache.Set(ctx, cacheKey, resp.Body, g.cfg.Cache.TTL)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Cache", "MISS")
	w.Header().Set("X-Upstream-Provider", usedProvider)
	_, _ = w.Write(resp.Body)
}

// dispatchNonStream walks the fallback chain, retrying each entry with
// backoff, until one returns a non-retryable response or the chain is
// exhausted.
func (g *Gateway) dispatchNonStream(ctx context.Context, client string, req *provider.ChatRequest) (*provider.ChatResponse, string, error) {
	var lastErr error
	var lastProvider string

	for i, entry := range g.chain {
		p := g.providers[entry.Provider]
		if i > 0 {
			metrics.FallbacksTotal.WithLabelValues(lastProvider, entry.Provider).Inc()
		}
		lastProvider = entry.Provider

		for attempt := 0; attempt <= g.cfg.Fallback.MaxRetries; attempt++ {
			if attempt > 0 {
				d := backoff(attempt-1, g.cfg.Fallback.BaseBackoff, g.cfg.Fallback.MaxBackoff)
				t := time.NewTimer(d)
				select {
				case <-t.C:
				case <-ctx.Done():
					t.Stop()
					return nil, lastProvider, ctx.Err()
				}
			}
			resp, err := p.ChatCompletion(ctx, req, entry.Model)
			if err == nil {
				return resp, entry.Provider, nil
			}
			lastErr = err
			var re *provider.RetryableError
			if !errors.As(err, &re) {
				return nil, entry.Provider, err
			}
			statusClass := "network"
			if re.StatusCode > 0 {
				statusClass = http.StatusText(re.StatusCode)
			}
			metrics.UpstreamErrorsTotal.WithLabelValues(entry.Provider, statusClass).Inc()
			g.log.Warn("upstream attempt failed", "provider", entry.Provider, "model", entry.Model, "attempt", attempt, "error", logging.Redact(err.Error()))
		}
	}
	return nil, lastProvider, lastErr
}

func mustJSON(v map[string]any) []byte {
	clean := make(map[string]any, len(v))
	for k, val := range v {
		if k == "stream" {
			continue
		}
		clean[k] = val
	}
	b, _ := json.Marshal(clean)
	return b
}
