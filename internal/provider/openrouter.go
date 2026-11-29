package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// OpenRouter talks to any OpenAI-compatible HTTP endpoint; despite the name
// it works for OpenRouter, OpenAI itself, or any compatible self-hosted
// gateway, since the only moving part is base URL + bearer key.
type OpenRouter struct {
	name    string
	baseURL string
	apiKey  string
	client  *http.Client
}

func NewOpenRouter(name, baseURL, apiKey string, timeout time.Duration) *OpenRouter {
	return &OpenRouter{
		name:    name,
		baseURL: baseURL,
		apiKey:  apiKey,
		client:  &http.Client{Timeout: timeout},
	}
}

func (p *OpenRouter) Name() string { return p.name }

func (p *OpenRouter) do(ctx context.Context, body []byte) (*http.Response, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return nil, &RetryableError{Err: err, StatusCode: 0}
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return nil, &RetryableError{Err: fmt.Errorf("upstream %s: %s", resp.Status, string(b)), StatusCode: resp.StatusCode}
	}
	return resp, nil
}

func (p *OpenRouter) ChatCompletion(ctx context.Context, req *ChatRequest, upstreamModel string) (*ChatResponse, error) {
	body, err := req.BodyForModel(upstreamModel)
	if err != nil {
		return nil, err
	}
	resp, err := p.do(ctx, body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, &RetryableError{Err: err}
	}
	if resp.StatusCode >= 400 {
		return &ChatResponse{StatusCode: resp.StatusCode, Body: raw}, nil
	}

	var decoded struct {
		Usage Usage `json:"usage"`
	}
	_ = json.Unmarshal(raw, &decoded)

	return &ChatResponse{
		StatusCode: resp.StatusCode,
		Body:       raw,
		Usage:      decoded.Usage,
		Model:      upstreamModel,
	}, nil
}

func (p *OpenRouter) ChatCompletionStream(ctx context.Context, req *ChatRequest, upstreamModel string) (io.ReadCloser, int, error) {
	m := make(map[string]any, len(req.Raw)+2)
	for k, v := range req.Raw {
		m[k] = v
	}
	m["model"] = upstreamModel
	m["stream"] = true
	so, _ := m["stream_options"].(map[string]any)
	if so == nil {
		so = map[string]any{}
	}
	so["include_usage"] = true
	m["stream_options"] = so

	body, err := json.Marshal(m)
	if err != nil {
		return nil, 0, err
	}
	resp, err := p.do(ctx, body)
	if err != nil {
		return nil, 0, err
	}
	return resp.Body, resp.StatusCode, nil
}
