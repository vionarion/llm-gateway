// Package config loads the gateway configuration from a YAML file with
// ${ENV_VAR} placeholders expanded from the process environment, so secrets
// never need to live in the file itself.
package config

import (
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Server    ServerConfig            `yaml:"server"`
	Auth      AuthConfig              `yaml:"auth"`
	Providers []ProviderConfig        `yaml:"providers"`
	Fallback  FallbackConfig          `yaml:"fallback"`
	RateLimit RateLimitConfig         `yaml:"rate_limit"`
	CostCap   CostCapConfig           `yaml:"cost_cap"`
	Cache     CacheConfig             `yaml:"cache"`
	Pricing   map[string]ModelPricing `yaml:"pricing"`
	Logging   LoggingConfig           `yaml:"logging"`
}

type ServerConfig struct {
	Addr            string        `yaml:"addr"`
	ReadTimeout     time.Duration `yaml:"read_timeout"`
	WriteTimeout    time.Duration `yaml:"write_timeout"`
	IdleTimeout     time.Duration `yaml:"idle_timeout"`
	ShutdownTimeout time.Duration `yaml:"shutdown_timeout"`
}

// AuthConfig lists API keys the gateway accepts from clients. Each key maps
// to a logical client name used for rate limiting, cost caps and metrics.
type AuthConfig struct {
	Keys map[string]string `yaml:"keys"` // gateway api key -> client name
}

type ProviderConfig struct {
	Name    string        `yaml:"name"`
	Kind    string        `yaml:"kind"` // "openrouter" | "mock"
	BaseURL string        `yaml:"base_url"`
	APIKey  string        `yaml:"api_key"`
	Timeout time.Duration `yaml:"timeout"`

	// Mock-only knobs, used by tests and the load test runner.
	MockFailRate float64       `yaml:"mock_fail_rate"`
	MockLatency  time.Duration `yaml:"mock_latency"`
}

type FallbackConfig struct {
	// Chain lists provider/model pairs tried in order, e.g. "openrouter:openai/gpt-4o-mini".
	Chain       []string      `yaml:"chain"`
	MaxRetries  int           `yaml:"max_retries"`
	BaseBackoff time.Duration `yaml:"base_backoff"`
	MaxBackoff  time.Duration `yaml:"max_backoff"`
}

type RateLimitConfig struct {
	DefaultRPS   float64 `yaml:"default_rps"`
	DefaultBurst int     `yaml:"default_burst"`
}

type CostCapConfig struct {
	DefaultDailyUSD   float64 `yaml:"default_daily_usd"`
	DefaultMonthlyUSD float64 `yaml:"default_monthly_usd"`
}

type CacheConfig struct {
	Enabled   bool          `yaml:"enabled"`
	Backend   string        `yaml:"backend"` // "memory" | "redis"
	TTL       time.Duration `yaml:"ttl"`
	MaxKeys   int           `yaml:"max_keys"`
	RedisAddr string        `yaml:"redis_addr"`
}

type ModelPricing struct {
	InputPer1K  float64 `yaml:"input_per_1k"`
	OutputPer1K float64 `yaml:"output_per_1k"`
}

type LoggingConfig struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"` // "json" | "text"
}

func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	expanded := os.ExpandEnv(string(raw))

	var cfg Config
	if err := yaml.Unmarshal([]byte(expanded), &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	applyDefaults(&cfg)
	return &cfg, nil
}

func applyDefaults(c *Config) {
	if c.Server.Addr == "" {
		c.Server.Addr = ":8080"
	}
	if c.Server.ReadTimeout == 0 {
		c.Server.ReadTimeout = 30 * time.Second
	}
	if c.Server.WriteTimeout == 0 {
		c.Server.WriteTimeout = 120 * time.Second
	}
	if c.Server.IdleTimeout == 0 {
		c.Server.IdleTimeout = 60 * time.Second
	}
	if c.Server.ShutdownTimeout == 0 {
		c.Server.ShutdownTimeout = 10 * time.Second
	}
	if c.Fallback.MaxRetries == 0 {
		c.Fallback.MaxRetries = 2
	}
	if c.Fallback.BaseBackoff == 0 {
		c.Fallback.BaseBackoff = 200 * time.Millisecond
	}
	if c.Fallback.MaxBackoff == 0 {
		c.Fallback.MaxBackoff = 5 * time.Second
	}
	if c.RateLimit.DefaultRPS == 0 {
		c.RateLimit.DefaultRPS = 5
	}
	if c.RateLimit.DefaultBurst == 0 {
		c.RateLimit.DefaultBurst = 10
	}
	if c.Cache.TTL == 0 {
		c.Cache.TTL = 5 * time.Minute
	}
	if c.Cache.MaxKeys == 0 {
		c.Cache.MaxKeys = 10000
	}
	if c.Logging.Level == "" {
		c.Logging.Level = "info"
	}
	if c.Logging.Format == "" {
		c.Logging.Format = "json"
	}
}
