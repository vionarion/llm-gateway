# llm-gateway

[![CI](https://github.com/vionarion/llm-gateway/actions/workflows/ci.yml/badge.svg)](https://github.com/vionarion/llm-gateway/actions/workflows/ci.yml)

An OpenAI-compatible reverse proxy in front of multiple LLM providers:
model fallback chains, retries with backoff, per-API-key rate limiting and
cost caps, response caching, streaming passthrough, Prometheus metrics and a
Grafana dashboard. Written in Go.

Built as a portfolio project to demonstrate the platform-engineering side of
running LLM workloads in production (the parts that matter once a chat
feature has to survive real traffic: provider outages, runaway cost,
duplicate requests, and needing to see what's happening).

## Architecture

```mermaid
flowchart LR
    Client -->|"POST /v1/chat/completions\nBearer <gateway key>"| GW[llm-gateway]

    subgraph GW[llm-gateway]
        Auth[Auth: key -> client] --> RL[Rate limiter\nper client]
        RL --> Cap[Cost cap\ndaily/monthly USD]
        Cap --> Cache{Cache hit?}
        Cache -- yes --> Resp[Return cached response]
        Cache -- no --> Chain[Fallback chain]
        Chain --> P1[Provider 1 + model]
        P1 -- error/timeout --> Retry1[Retry w/ backoff]
        Retry1 -- exhausted --> P2[Provider 2 + model]
        P2 -- error/timeout --> P3[Provider N + model]
        P1 -- ok --> Usage[Record usage/cost]
        P2 -- ok --> Usage
        P3 -- ok --> Usage
        Usage --> Metrics[Prometheus metrics]
        Usage --> Resp
    end

    GW --> OR[OpenRouter / any OpenAI-compatible API]
    Metrics --> Prom[Prometheus] --> Graf[Grafana]
```

Request path, in order: **auth → rate limit → cost cap → cache lookup →
fallback chain (provider → retry/backoff → next provider) → usage recording
→ response**. Streaming requests skip the cache (responses aren't complete
until the stream ends) but still fall back on connection errors before the
first byte reaches the client, and still get their cost recorded from the
final SSE chunk's `usage` field.

## Features

- **OpenAI-compatible** `/v1/chat/completions`, both buffered and
  streaming (SSE passthrough, `stream_options.include_usage` injected
  automatically so cost tracking works for streams too).
- **Fallback chain**: an ordered list of `provider:model` pairs
  (`internal/gateway`). Each is retried with exponential backoff before
  falling through to the next.
- **Rate limiting**: per-API-key token bucket (`internal/ratelimit`,
  `golang.org/x/time/rate`).
- **Cost caps**: per-key daily/monthly USD caps against a YAML price table,
  computed from each response's token usage (`internal/costcap`).
- **Response cache**: in-memory LRU with TTL, or Redis for multi-instance
  deployments (`internal/cache`). Keyed on the normalized request body plus
  resolved model.
- **Secret redaction**: bearer tokens and API-key-shaped strings are
  scrubbed from every log line (`internal/logging`).
- **Prometheus metrics**: request rate/latency, token counts, cost,
  fallback rate, cache hit ratio, upstream error rate (`internal/metrics`,
  `/metrics`). Grafana dashboard JSON in `deployments/`.
- **Health endpoints**: `/healthz`, `/readyz`; graceful shutdown on
  SIGINT/SIGTERM.
- **Mock provider**: a zero-network provider used by the test suite and the
  load test, with configurable latency and failure rate, so the fallback and
  retry logic can be exercised deterministically.

## Running it

```bash
cp .env.example .env   # fill in OPENROUTER_API_KEY and GATEWAY_CLIENT_KEY
docker compose up --build
curl -s http://127.0.0.1:8080/healthz

curl -s http://127.0.0.1:8080/v1/chat/completions \
  -H "Authorization: Bearer $GATEWAY_CLIENT_KEY" \
  -H "Content-Type: application/json" \
  -d '{"model":"openai/gpt-4o-mini","messages":[{"role":"user","content":"hi"}]}'
```

Or run the binary directly:

```bash
go build -o bin/gateway ./cmd/gateway
OPENROUTER_API_KEY=... GATEWAY_CLIENT_KEY=... ./bin/gateway -config configs/config.yaml
```

Grafana at `:3000` (admin/admin, local use only; change before exposing it), Prometheus at `:9090`. Import
`deployments/grafana-dashboard.json` and point it at the Prometheus
datasource.

## Configuration

`configs/config.yaml`, with `${ENV_VAR}` placeholders expanded from the
process environment — see `internal/config/config.go` for every field and
its default. Fallback chain, pricing table, rate limits and cost caps are
all config, not code.

## Tests

```bash
go test ./... -race -cover
```

Unit and integration tests cover: rate limiter bucket behavior per key,
cost cap accrual/reset across day/month boundaries, cache hit/miss/eviction,
secret redaction, config loading and env expansion, and — via `httptest`
against the real handler wired to the mock provider — auth, fallback on
provider failure, exhausted-fallback 502s, cache short-circuiting the
provider call, rate-limit 429s, cost-cap 402s, and streaming passthrough
with usage parsing.

## Load test

`cmd/loadtest` is a small concurrent HTTP client used in place of k6 (not
available in the environment this was built in) to get real numbers against
the mock provider, run on a small shared VM (3 vCPU / 11GiB):

| Scenario | Requests | Concurrency | Throughput | p50 | p90 | p99 |
|---|---|---|---|---|---|---|
| A. Unique prompts, cache cold, 80ms mock upstream | 5000 | 50 | 613 req/s | 81ms | 100ms | 105ms |
| B. Repeated prompt, served from cache after warmup | 5000 | 50 | 9590 req/s | 3.2ms | 8.8ms | 19ms |
| C. Primary always fails, every request falls back to secondary | 2000 | 50 | 169 req/s | 292ms | 324ms | 347ms |

Reproduce:

```bash
go build -o bin/gateway ./cmd/gateway && go build -o bin/loadtest ./cmd/loadtest
./bin/gateway -config configs/config.loadtest.yaml &
./bin/loadtest -url http://127.0.0.1:18081/v1/chat/completions -c 50 -n 5000 -unique=true
./bin/loadtest -url http://127.0.0.1:18081/v1/chat/completions -c 50 -n 5000 -unique=false

./bin/gateway -config configs/config.loadtest-fallback.yaml &
./bin/loadtest -url http://127.0.0.1:18082/v1/chat/completions -c 50 -n 2000 -unique=true
```

Takeaways from the numbers: the cache turns a cold 80ms-upstream workload
into a ~3ms one (~15x throughput) for repeated prompts — the realistic case
for anything with templated or retried prompts. The fallback path adds
roughly one full upstream round trip plus backoff per failed attempt before
succeeding on the next provider, visible directly in the p50/p99 gap between
scenarios A and C.

## What's deliberately out of scope

- No request queuing/backpressure beyond the token bucket — a saturated
  gateway returns 429 rather than buffering.
- Cost accounting trusts the upstream's `usage` object; it does not
  independently tokenize prompts.
- No auth beyond static API keys in config — no JWT/OAuth client auth.
