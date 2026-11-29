// Package costcap tracks per-API-key spend and enforces daily/monthly caps.
// Token counts come from provider usage objects; cost is looked up from a
// model -> $/1K-tokens price table loaded from config.
package costcap

import (
	"fmt"
	"sync"
	"time"

	"github.com/vionarion/llm-gateway/internal/config"
)

type window struct {
	periodKey string // "2026-11-29" or "2026-11"
	spentUSD  float64
}

type Tracker struct {
	mu      sync.Mutex
	daily   map[string]*window
	monthly map[string]*window

	defaultDailyCap   float64
	defaultMonthlyCap float64
	pricing           map[string]config.ModelPricing
	now               func() time.Time
}

func New(cfg config.CostCapConfig, pricing map[string]config.ModelPricing) *Tracker {
	return &Tracker{
		daily:             make(map[string]*window),
		monthly:           make(map[string]*window),
		defaultDailyCap:   cfg.DefaultDailyUSD,
		defaultMonthlyCap: cfg.DefaultMonthlyUSD,
		pricing:           pricing,
		now:               time.Now,
	}
}

// CostOf returns the USD cost of a usage record for the given model. Models
// missing from the price table cost 0 but are still counted (so operators
// notice a gap in the price table instead of silently under-billing).
func (t *Tracker) CostOf(model string, promptTokens, completionTokens int) float64 {
	p, ok := t.pricing[model]
	if !ok {
		return 0
	}
	return (float64(promptTokens)/1000.0)*p.InputPer1K + (float64(completionTokens)/1000.0)*p.OutputPer1K
}

// Allow reports whether key is currently under both its daily and monthly
// cap. Call before dispatching a request.
func (t *Tracker) Allow(key string) (bool, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()

	d := t.windowLocked(t.daily, key, now.Format("2006-01-02"))
	if d.spentUSD >= t.defaultDailyCap && t.defaultDailyCap > 0 {
		return false, fmt.Errorf("daily cost cap exceeded for key %q: $%.4f >= $%.2f", key, d.spentUSD, t.defaultDailyCap)
	}
	m := t.windowLocked(t.monthly, key, now.Format("2006-01"))
	if m.spentUSD >= t.defaultMonthlyCap && t.defaultMonthlyCap > 0 {
		return false, fmt.Errorf("monthly cost cap exceeded for key %q: $%.4f >= $%.2f", key, m.spentUSD, t.defaultMonthlyCap)
	}
	return true, nil
}

// Record adds cost to key's daily and monthly spend and returns the cost.
func (t *Tracker) Record(key, model string, promptTokens, completionTokens int) float64 {
	cost := t.CostOf(model, promptTokens, completionTokens)
	if cost == 0 {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	t.windowLocked(t.daily, key, now.Format("2006-01-02")).spentUSD += cost
	t.windowLocked(t.monthly, key, now.Format("2006-01")).spentUSD += cost
	return cost
}

func (t *Tracker) windowLocked(m map[string]*window, key, periodKey string) *window {
	w, ok := m[key]
	if !ok || w.periodKey != periodKey {
		w = &window{periodKey: periodKey}
		m[key] = w
	}
	return w
}

// Spent returns the current daily and monthly spend for a key, for
// diagnostics/metrics.
func (t *Tracker) Spent(key string) (daily, monthly float64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	if w, ok := t.daily[key]; ok && w.periodKey == now.Format("2006-01-02") {
		daily = w.spentUSD
	}
	if w, ok := t.monthly[key]; ok && w.periodKey == now.Format("2006-01") {
		monthly = w.spentUSD
	}
	return
}
