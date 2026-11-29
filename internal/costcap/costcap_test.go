package costcap

import (
	"testing"
	"time"

	"github.com/vionarion/llm-gateway/internal/config"
)

func newTestTracker(dailyCap, monthlyCap float64) *Tracker {
	pricing := map[string]config.ModelPricing{
		"model-a": {InputPer1K: 1.0, OutputPer1K: 2.0}, // deliberately large for easy arithmetic
	}
	return New(config.CostCapConfig{DefaultDailyUSD: dailyCap, DefaultMonthlyUSD: monthlyCap}, pricing)
}

func TestCostOf(t *testing.T) {
	tr := newTestTracker(0, 0)
	// 1000 prompt tokens @ $1/1k + 500 completion tokens @ $2/1k = $1 + $1 = $2
	got := tr.CostOf("model-a", 1000, 500)
	if got != 2.0 {
		t.Fatalf("CostOf() = %v, want 2.0", got)
	}
}

func TestCostOfUnknownModelIsZero(t *testing.T) {
	tr := newTestTracker(0, 0)
	if got := tr.CostOf("unknown-model", 1000, 1000); got != 0 {
		t.Fatalf("CostOf(unknown) = %v, want 0", got)
	}
}

func TestDailyCapBlocksAfterExceeded(t *testing.T) {
	tr := newTestTracker(3.0, 0)
	key := "k1"

	if ok, err := tr.Allow(key); !ok || err != nil {
		t.Fatalf("expected first call to be allowed, got ok=%v err=%v", ok, err)
	}
	tr.Record(key, "model-a", 1000, 500) // $2 spent, cap $3

	if ok, err := tr.Allow(key); !ok || err != nil {
		t.Fatalf("expected call under cap to be allowed, got ok=%v err=%v", ok, err)
	}
	tr.Record(key, "model-a", 1000, 500) // $4 spent total, cap $3

	ok, err := tr.Allow(key)
	if ok || err == nil {
		t.Fatalf("expected call over daily cap to be blocked, got ok=%v err=%v", ok, err)
	}
}

func TestSpentIsPerKey(t *testing.T) {
	tr := newTestTracker(0, 0)
	tr.Record("k1", "model-a", 1000, 0) // $1
	tr.Record("k2", "model-a", 2000, 0) // $2

	d1, _ := tr.Spent("k1")
	d2, _ := tr.Spent("k2")
	if d1 != 1.0 {
		t.Fatalf("k1 daily spend = %v, want 1.0", d1)
	}
	if d2 != 2.0 {
		t.Fatalf("k2 daily spend = %v, want 2.0", d2)
	}
}

func TestWindowResetsOnNewPeriod(t *testing.T) {
	tr := newTestTracker(1.0, 0)
	key := "k1"
	fixed := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	tr.now = func() time.Time { return fixed }

	tr.Record(key, "model-a", 1000, 0) // $1, hits cap
	if ok, _ := tr.Allow(key); ok {
		t.Fatalf("expected key to be capped on day 1")
	}

	tr.now = func() time.Time { return fixed.Add(25 * time.Hour) } // next day
	if ok, err := tr.Allow(key); !ok {
		t.Fatalf("expected cap to reset on new day, got err=%v", err)
	}
}
