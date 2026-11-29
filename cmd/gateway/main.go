// Command gateway runs the llm-gateway OpenAI-compatible reverse proxy.
package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/vionarion/llm-gateway/internal/cache"
	"github.com/vionarion/llm-gateway/internal/config"
	"github.com/vionarion/llm-gateway/internal/gateway"
	"github.com/vionarion/llm-gateway/internal/logging"
	"github.com/vionarion/llm-gateway/internal/provider"
)

func main() {
	configPath := flag.String("config", "configs/config.yaml", "path to config YAML")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "load config:", err)
		os.Exit(1)
	}

	log := logging.New(cfg.Logging.Level, cfg.Logging.Format)

	providers := make(map[string]provider.Provider, len(cfg.Providers))
	for _, pc := range cfg.Providers {
		switch pc.Kind {
		case "openrouter", "":
			timeout := pc.Timeout
			if timeout == 0 {
				timeout = 60 * time.Second
			}
			providers[pc.Name] = provider.NewOpenRouter(pc.Name, pc.BaseURL, pc.APIKey, timeout)
		case "mock":
			providers[pc.Name] = provider.NewMock(pc.Name, pc.MockFailRate, pc.MockLatency)
		default:
			log.Error("unknown provider kind", "name", pc.Name, "kind", pc.Kind)
			os.Exit(1)
		}
	}

	var cacheBackend cache.Cache
	if cfg.Cache.Enabled {
		if cfg.Cache.Backend == "redis" {
			cacheBackend = cache.NewRedis(cfg.Cache.RedisAddr, "llmgw:")
		} else {
			cacheBackend = cache.NewInMemory(cfg.Cache.MaxKeys)
		}
	}

	gw, err := gateway.New(cfg, providers, cacheBackend, log)
	if err != nil {
		log.Error("build gateway", "error", err)
		os.Exit(1)
	}

	mux := gw.Routes()
	mux.Handle("/metrics", promhttp.Handler())

	srv := &http.Server{
		Addr:         cfg.Server.Addr,
		Handler:      mux,
		ReadTimeout:  cfg.Server.ReadTimeout,
		WriteTimeout: cfg.Server.WriteTimeout,
		IdleTimeout:  cfg.Server.IdleTimeout,
	}

	go func() {
		log.Info("gateway listening", "addr", cfg.Server.Addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("server error", "error", err)
			os.Exit(1)
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()

	log.Info("shutting down", "timeout", cfg.Server.ShutdownTimeout)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.Server.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error("graceful shutdown failed", "error", err)
	}
}
