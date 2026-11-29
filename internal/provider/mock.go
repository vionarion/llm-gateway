package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"strings"
	"time"
)

// Mock simulates an upstream provider for tests and load testing: it never
// makes a network call, so test suites and the load test runner can exercise
// retries, fallback and caps without needing real API keys or quota.
type Mock struct {
	name string

	// FailRate is the fraction (0..1) of requests that return a retryable
	// upstream error (HTTP 503-ish).
	FailRate float64
	// Latency is the base per-request latency; actual latency is
	// Latency +/- 30% jitter.
	Latency time.Duration
	// AlwaysFail makes every request fail; used to test exhausted fallback.
	AlwaysFail bool
	rng        *rand.Rand
}

func NewMock(name string, failRate float64, latency time.Duration) *Mock {
	return &Mock{
		name:     name,
		FailRate: failRate,
		Latency:  latency,
		rng:      rand.New(rand.NewSource(time.Now().UnixNano())),
	}
}

func (p *Mock) Name() string { return p.name }

func (p *Mock) jitteredSleep(ctx context.Context) error {
	if p.Latency <= 0 {
		return nil
	}
	jitter := time.Duration(float64(p.Latency) * (p.rng.Float64()*0.6 - 0.3))
	d := p.Latency + jitter
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *Mock) shouldFail() bool {
	if p.AlwaysFail {
		return true
	}
	return p.FailRate > 0 && p.rng.Float64() < p.FailRate
}

func (p *Mock) ChatCompletion(ctx context.Context, req *ChatRequest, upstreamModel string) (*ChatResponse, error) {
	if err := p.jitteredSleep(ctx); err != nil {
		return nil, err
	}
	if p.shouldFail() {
		return nil, &RetryableError{Err: fmt.Errorf("mock provider %s: simulated failure", p.name), StatusCode: 503}
	}

	promptTokens := estimateTokens(req.Raw)
	completion := fmt.Sprintf("Mock response from %s/%s to a %d-token prompt.", p.name, upstreamModel, promptTokens)
	completionTokens := estimateTokensForText(completion)

	body := map[string]any{
		"id":      "mock-" + fmt.Sprint(time.Now().UnixNano()),
		"object":  "chat.completion",
		"model":   upstreamModel,
		"choices": []map[string]any{{"index": 0, "finish_reason": "stop", "message": map[string]any{"role": "assistant", "content": completion}}},
		"usage": map[string]any{
			"prompt_tokens":     promptTokens,
			"completion_tokens": completionTokens,
			"total_tokens":      promptTokens + completionTokens,
		},
	}
	raw, _ := json.Marshal(body)
	return &ChatResponse{
		StatusCode: 200,
		Body:       raw,
		Usage:      Usage{PromptTokens: promptTokens, CompletionTokens: completionTokens, TotalTokens: promptTokens + completionTokens},
		Model:      upstreamModel,
	}, nil
}

func (p *Mock) ChatCompletionStream(ctx context.Context, req *ChatRequest, upstreamModel string) (io.ReadCloser, int, error) {
	if err := p.jitteredSleep(ctx); err != nil {
		return nil, 0, err
	}
	if p.shouldFail() {
		return nil, 503, &RetryableError{Err: fmt.Errorf("mock provider %s: simulated stream failure", p.name), StatusCode: 503}
	}

	words := strings.Fields("this is a streamed mock response used to exercise the SSE passthrough path")
	promptTokens := estimateTokens(req.Raw)

	pr, pw := io.Pipe()
	go func() {
		defer pw.Close()
		for i, w := range words {
			chunk := map[string]any{
				"id": "mock-stream", "object": "chat.completion.chunk", "model": upstreamModel,
				"choices": []map[string]any{{"index": 0, "delta": map[string]any{"content": w + " "}}},
			}
			b, _ := json.Marshal(chunk)
			fmt.Fprintf(pw, "data: %s\n\n", b)
			time.Sleep(2 * time.Millisecond)
			_ = i
		}
		final := map[string]any{
			"id": "mock-stream", "object": "chat.completion.chunk", "model": upstreamModel,
			"choices": []map[string]any{{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}},
			"usage": map[string]any{
				"prompt_tokens": promptTokens, "completion_tokens": len(words), "total_tokens": promptTokens + len(words),
			},
		}
		b, _ := json.Marshal(final)
		fmt.Fprintf(pw, "data: %s\n\n", b)
		fmt.Fprint(pw, "data: [DONE]\n\n")
	}()
	return pr, 200, nil
}

// estimateTokens is a rough ~4-chars-per-token heuristic over message
// content, used by the mock provider and as a fallback cost estimator when
// an upstream response has no usage field (e.g. mid-stream).
func estimateTokens(raw map[string]any) int {
	msgs, _ := raw["messages"].([]any)
	var sb strings.Builder
	for _, m := range msgs {
		if mm, ok := m.(map[string]any); ok {
			if c, ok := mm["content"].(string); ok {
				sb.WriteString(c)
			}
		}
	}
	return estimateTokensForText(sb.String())
}

func estimateTokensForText(s string) int {
	n := len(s) / 4
	if n < 1 {
		n = 1
	}
	return n
}
