package provider

import (
	"context"
	"io"
)

// RetryableError wraps an upstream error that is safe to retry or fall back
// on (timeouts, 429, 5xx). Non-retryable errors (4xx client errors other
// than 429) are returned unwrapped.
type RetryableError struct {
	Err        error
	StatusCode int
}

func (e *RetryableError) Error() string { return e.Err.Error() }
func (e *RetryableError) Unwrap() error { return e.Err }

// Provider is an upstream LLM backend reachable through an OpenAI-compatible
// chat completions API.
type Provider interface {
	Name() string
	ChatCompletion(ctx context.Context, req *ChatRequest, upstreamModel string) (*ChatResponse, error)
	ChatCompletionStream(ctx context.Context, req *ChatRequest, upstreamModel string) (io.ReadCloser, int, error)
}
