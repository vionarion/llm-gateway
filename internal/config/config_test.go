package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadExpandsEnvAndAppliesDefaults(t *testing.T) {
	t.Setenv("TEST_GATEWAY_KEY", "secret-123")

	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	yaml := `
auth:
  keys:
    ${TEST_GATEWAY_KEY}: "client-a"
providers:
  - name: mock
    kind: mock
fallback:
  chain:
    - "mock:mock-model"
pricing:
  "mock-model":
    input_per_1k: 0.001
    output_per_1k: 0.002
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if name, ok := cfg.Auth.Keys["secret-123"]; !ok || name != "client-a" {
		t.Fatalf("expected env-expanded key to map to client-a, got %q, %v", name, ok)
	}
	if cfg.Server.Addr != ":8080" {
		t.Fatalf("expected default addr :8080, got %q", cfg.Server.Addr)
	}
	if cfg.RateLimit.DefaultRPS != 5 {
		t.Fatalf("expected default RPS 5, got %v", cfg.RateLimit.DefaultRPS)
	}
	if cfg.Fallback.MaxRetries != 2 {
		t.Fatalf("expected default max_retries 2, got %v", cfg.Fallback.MaxRetries)
	}
	if cfg.Cache.TTL != 5*time.Minute {
		t.Fatalf("expected default cache TTL 5m, got %v", cfg.Cache.TTL)
	}
}

func TestLoadMissingFile(t *testing.T) {
	if _, err := Load("/nonexistent/path/config.yaml"); err == nil {
		t.Fatal("expected error for missing config file")
	}
}
