package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vionarion/llm-gateway/internal/cache"
	"github.com/vionarion/llm-gateway/internal/config"
	"github.com/vionarion/llm-gateway/internal/logging"
	"github.com/vionarion/llm-gateway/internal/provider"
)

// countingProvider wraps a provider.Provider and counts calls, so tests can
// assert cache hits/misses and fallback behavior without a real network.
type countingProvider struct {
	provider.Provider
	calls atomic.Int64
}

func (c *countingProvider) ChatCompletion(ctx context.Context, req *provider.ChatRequest, model string) (*provider.ChatResponse, error) {
	c.calls.Add(1)
	return c.Provider.ChatCompletion(ctx, req, model)
}

func (c *countingProvider) ChatCompletionStream(ctx context.Context, req *provider.ChatRequest, model string) (io.ReadCloser, int, error) {
	c.calls.Add(1)
	return c.Provider.ChatCompletionStream(ctx, req, model)
}

func testConfig() *config.Config {
	return &config.Config{
		Auth: config.AuthConfig{Keys: map[string]string{"test-key": "test-client"}},
		Fallback: config.FallbackConfig{
			Chain:       []string{"primary:model-a", "secondary:model-b"},
			MaxRetries:  1,
			BaseBackoff: time.Millisecond,
			MaxBackoff:  5 * time.Millisecond,
		},
		RateLimit: config.RateLimitConfig{DefaultRPS: 1000, DefaultBurst: 1000},
		CostCap:   config.CostCapConfig{DefaultDailyUSD: 1000, DefaultMonthlyUSD: 1000},
		Cache:     config.CacheConfig{TTL: time.Minute, MaxKeys: 100},
		Pricing: map[string]config.ModelPricing{
			"model-a": {InputPer1K: 1, OutputPer1K: 1},
			"model-b": {InputPer1K: 1, OutputPer1K: 1},
		},
	}
}

func newTestGateway(t *testing.T, cfg *config.Config, primary, secondary *countingProvider) *Gateway {
	t.Helper()
	providers := map[string]provider.Provider{"primary": primary, "secondary": secondary}
	log := logging.New("error", "text")
	gw, err := New(cfg, providers, cache.NewInMemory(cfg.Cache.MaxKeys), log)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return gw
}

func doRequest(t *testing.T, srv *httptest.Server, apiKey, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/v1/chat/completions", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestUnauthorizedWithoutKey(t *testing.T) {
	cfg := testConfig()
	primary := &countingProvider{Provider: provider.NewMock("primary", 0, 0)}
	secondary := &countingProvider{Provider: provider.NewMock("secondary", 0, 0)}
	gw := newTestGateway(t, cfg, primary, secondary)
	srv := httptest.NewServer(gw.Routes())
	defer srv.Close()

	resp := doRequest(t, srv, "", `{"model":"model-a","messages":[{"role":"user","content":"hi"}]}`)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
}

func TestSuccessfulRequest(t *testing.T) {
	cfg := testConfig()
	primary := &countingProvider{Provider: provider.NewMock("primary", 0, 0)}
	secondary := &countingProvider{Provider: provider.NewMock("secondary", 0, 0)}
	gw := newTestGateway(t, cfg, primary, secondary)
	srv := httptest.NewServer(gw.Routes())
	defer srv.Close()

	resp := doRequest(t, srv, "test-key", `{"model":"model-a","messages":[{"role":"user","content":"hi"}]}`)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if primary.calls.Load() != 1 {
		t.Fatalf("primary calls = %d, want 1", primary.calls.Load())
	}
	if secondary.calls.Load() != 0 {
		t.Fatalf("secondary calls = %d, want 0 (fallback should not trigger)", secondary.calls.Load())
	}
}

func TestFallbackToSecondaryOnPrimaryFailure(t *testing.T) {
	cfg := testConfig()
	primaryMock := provider.NewMock("primary", 0, 0)
	primaryMock.AlwaysFail = true
	primary := &countingProvider{Provider: primaryMock}
	secondary := &countingProvider{Provider: provider.NewMock("secondary", 0, 0)}
	gw := newTestGateway(t, cfg, primary, secondary)
	srv := httptest.NewServer(gw.Routes())
	defer srv.Close()

	resp := doRequest(t, srv, "test-key", `{"model":"model-a","messages":[{"role":"user","content":"hi"}]}`)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d, want 200, body=%s", resp.StatusCode, body)
	}
	// MaxRetries=1 means 2 attempts against primary before moving on.
	if got := primary.calls.Load(); got != 2 {
		t.Fatalf("primary calls = %d, want 2", got)
	}
	if secondary.calls.Load() != 1 {
		t.Fatalf("secondary calls = %d, want 1", secondary.calls.Load())
	}
	if provider := resp.Header.Get("X-Upstream-Provider"); provider != "secondary" {
		t.Fatalf("X-Upstream-Provider = %q, want secondary", provider)
	}
}

func TestAllProvidersFailReturns502(t *testing.T) {
	cfg := testConfig()
	cfg.Fallback.MaxRetries = 0
	p1 := provider.NewMock("primary", 0, 0)
	p1.AlwaysFail = true
	p2 := provider.NewMock("secondary", 0, 0)
	p2.AlwaysFail = true
	primary := &countingProvider{Provider: p1}
	secondary := &countingProvider{Provider: p2}
	gw := newTestGateway(t, cfg, primary, secondary)
	srv := httptest.NewServer(gw.Routes())
	defer srv.Close()

	resp := doRequest(t, srv, "test-key", `{"model":"model-a","messages":[{"role":"user","content":"hi"}]}`)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", resp.StatusCode)
	}
}

func TestCacheServesSecondIdenticalRequestWithoutCallingProvider(t *testing.T) {
	cfg := testConfig()
	primary := &countingProvider{Provider: provider.NewMock("primary", 0, 0)}
	secondary := &countingProvider{Provider: provider.NewMock("secondary", 0, 0)}
	gw := newTestGateway(t, cfg, primary, secondary)
	srv := httptest.NewServer(gw.Routes())
	defer srv.Close()

	body := `{"model":"model-a","messages":[{"role":"user","content":"same every time"}]}`
	resp1 := doRequest(t, srv, "test-key", body)
	resp1.Body.Close()
	if resp1.Header.Get("X-Cache") != "MISS" {
		t.Fatalf("first request X-Cache = %q, want MISS", resp1.Header.Get("X-Cache"))
	}

	resp2 := doRequest(t, srv, "test-key", body)
	defer resp2.Body.Close()
	if resp2.Header.Get("X-Cache") != "HIT" {
		t.Fatalf("second request X-Cache = %q, want HIT", resp2.Header.Get("X-Cache"))
	}
	if got := primary.calls.Load(); got != 1 {
		t.Fatalf("primary calls = %d, want 1 (second request should be served from cache)", got)
	}
}

func TestRateLimitReturns429(t *testing.T) {
	cfg := testConfig()
	cfg.RateLimit = config.RateLimitConfig{DefaultRPS: 0.001, DefaultBurst: 1}
	primary := &countingProvider{Provider: provider.NewMock("primary", 0, 0)}
	secondary := &countingProvider{Provider: provider.NewMock("secondary", 0, 0)}
	gw := newTestGateway(t, cfg, primary, secondary)
	srv := httptest.NewServer(gw.Routes())
	defer srv.Close()

	body := `{"model":"model-a","messages":[{"role":"user","content":"a"}]}`
	resp1 := doRequest(t, srv, "test-key", body)
	resp1.Body.Close()
	if resp1.StatusCode != http.StatusOK {
		t.Fatalf("first request status = %d, want 200", resp1.StatusCode)
	}

	resp2 := doRequest(t, srv, "test-key", body+" ") // different body, bypasses cache
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("second immediate request status = %d, want 429", resp2.StatusCode)
	}
}

func TestCostCapReturns402(t *testing.T) {
	cfg := testConfig()
	cfg.CostCap = config.CostCapConfig{DefaultDailyUSD: 0.0001, DefaultMonthlyUSD: 1000}
	primary := &countingProvider{Provider: provider.NewMock("primary", 0, 0)}
	secondary := &countingProvider{Provider: provider.NewMock("secondary", 0, 0)}
	gw := newTestGateway(t, cfg, primary, secondary)
	srv := httptest.NewServer(gw.Routes())
	defer srv.Close()

	body := `{"model":"model-a","messages":[{"role":"user","content":"this prompt is long enough to cost more than the tiny cap allows"}]}`
	resp1 := doRequest(t, srv, "test-key", body)
	resp1.Body.Close() // first call spends some amount, likely exceeding the $0.0001 cap already

	resp2 := doRequest(t, srv, "test-key", body+" ")
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusPaymentRequired {
		t.Fatalf("status = %d, want 402 once daily cap is exceeded", resp2.StatusCode)
	}
}

func TestStreamingPassthroughIncludesUsage(t *testing.T) {
	cfg := testConfig()
	primary := &countingProvider{Provider: provider.NewMock("primary", 0, 0)}
	secondary := &countingProvider{Provider: provider.NewMock("secondary", 0, 0)}
	gw := newTestGateway(t, cfg, primary, secondary)
	srv := httptest.NewServer(gw.Routes())
	defer srv.Close()

	body := `{"model":"model-a","stream":true,"messages":[{"role":"user","content":"stream please"}]}`
	resp := doRequest(t, srv, "test-key", body)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "[DONE]") {
		t.Fatalf("expected SSE stream to end with [DONE], got: %s", data)
	}
	if !strings.Contains(string(data), `"usage"`) {
		t.Fatalf("expected final chunk to carry usage, got: %s", data)
	}
}

func TestInvalidJSONBodyReturns400(t *testing.T) {
	cfg := testConfig()
	primary := &countingProvider{Provider: provider.NewMock("primary", 0, 0)}
	secondary := &countingProvider{Provider: provider.NewMock("secondary", 0, 0)}
	gw := newTestGateway(t, cfg, primary, secondary)
	srv := httptest.NewServer(gw.Routes())
	defer srv.Close()

	resp := doRequest(t, srv, "test-key", `not json`)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
}

func TestHealthz(t *testing.T) {
	cfg := testConfig()
	primary := &countingProvider{Provider: provider.NewMock("primary", 0, 0)}
	secondary := &countingProvider{Provider: provider.NewMock("secondary", 0, 0)}
	gw := newTestGateway(t, cfg, primary, secondary)
	srv := httptest.NewServer(gw.Routes())
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	var out map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out["status"] != "ok" {
		t.Fatalf("status field = %q, want ok", out["status"])
	}
}
