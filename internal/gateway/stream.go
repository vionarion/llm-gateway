package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/vionarion/llm-gateway/internal/logging"
	"github.com/vionarion/llm-gateway/internal/metrics"
	"github.com/vionarion/llm-gateway/internal/provider"
)

// handleStream opens the upstream SSE stream (retrying/falling back only
// before the first byte is sent to the client, since partial output cannot
// be un-sent) and copies it through line by line, parsing the final chunk's
// usage object for cost accounting on the way.
func (g *Gateway) handleStream(w http.ResponseWriter, ctx context.Context, client string, req *provider.ChatRequest, start time.Time) {
	body, usedProvider, upstreamModel, err := g.dispatchStream(ctx, req)
	if err != nil {
		metrics.RequestsTotal.WithLabelValues(client, "error").Inc()
		http.Error(w, `{"error":"all providers failed or unavailable"}`, http.StatusBadGateway)
		return
	}
	defer body.Close()

	flusher, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Upstream-Provider", usedProvider)
	w.WriteHeader(http.StatusOK)

	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), 1<<20)

	var usage provider.Usage
	for scanner.Scan() {
		line := scanner.Text()
		if _, werr := io.WriteString(w, line+"\n"); werr != nil {
			break
		}
		if flusher != nil {
			flusher.Flush()
		}
		if u, ok := parseUsageLine(line); ok {
			usage = u
		}
	}

	metrics.RequestDuration.WithLabelValues(client, usedProvider).Observe(time.Since(start).Seconds())
	cost := g.costs.Record(client, upstreamModel, usage.PromptTokens, usage.CompletionTokens)
	metrics.TokensTotal.WithLabelValues(client, usedProvider, "prompt").Add(float64(usage.PromptTokens))
	metrics.TokensTotal.WithLabelValues(client, usedProvider, "completion").Add(float64(usage.CompletionTokens))
	metrics.CostUSDTotal.WithLabelValues(client, usedProvider).Add(cost)
	metrics.RequestsTotal.WithLabelValues(client, "ok").Inc()
	g.log.Info("stream completed", "client", client, "provider", usedProvider, "prompt_tokens", usage.PromptTokens, "completion_tokens", usage.CompletionTokens)
}

func parseUsageLine(line string) (provider.Usage, bool) {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "data: ") {
		return provider.Usage{}, false
	}
	payload := strings.TrimPrefix(line, "data: ")
	if payload == "[DONE]" {
		return provider.Usage{}, false
	}
	var chunk struct {
		Usage *provider.Usage `json:"usage"`
	}
	if err := json.Unmarshal([]byte(payload), &chunk); err != nil || chunk.Usage == nil {
		return provider.Usage{}, false
	}
	return *chunk.Usage, true
}

func (g *Gateway) dispatchStream(ctx context.Context, req *provider.ChatRequest) (io.ReadCloser, string, string, error) {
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
					return nil, lastProvider, entry.Model, ctx.Err()
				}
			}
			body, status, err := p.ChatCompletionStream(ctx, req, entry.Model)
			if err == nil && status < 400 {
				return body, entry.Provider, entry.Model, nil
			}
			if err == nil {
				body.Close()
			}
			if err == nil {
				err = &provider.RetryableError{Err: fmt.Errorf("upstream returned status %d", status), StatusCode: status}
			}
			lastErr = err
			var re *provider.RetryableError
			if !errors.As(err, &re) {
				return nil, entry.Provider, entry.Model, err
			}
			g.log.Warn("upstream stream attempt failed", "provider", entry.Provider, "model", entry.Model, "attempt", attempt, "error", logging.Redact(err.Error()))
		}
	}
	return nil, lastProvider, "", lastErr
}
