package agg

import (
	"math"
	"testing"
	"time"

	"github.com/MisakiNet/agy-usage/internal/pricing"
	"github.com/MisakiNet/agy-usage/internal/source"
)

func TestBuildModesAndFilters(t *testing.T) {
	tbl, err := pricing.Load("", false)
	if err != nil {
		t.Fatal(err)
	}
	recs := []source.Record{
		{
			Timestamp:    time.Date(2026, 12, 20, 23, 30, 0, 0, time.UTC), // Sun W51 in UTC, Mon W52 in UTC+8
			Model:        "gemini-4-neon-high",
			InputTokens:  1000,
			CacheRead:    2000,
			OutputTokens: 500,
		},
		{
			Timestamp:    time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC), // Tue W52
			Model:        "claude-opus-5-5-high",
			InputTokens:  2000,
			CacheRead:    0,
			OutputTokens: 1000,
		},
		{
			Timestamp:    time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC),
			Model:        "mystery-model-9",
			InputTokens:  500,
			CacheRead:    0,
			OutputTokens: 100,
		},
	}

	// Daily UTC
	daily := Build(recs, tbl, ModeDaily, Filter{Loc: time.UTC})
	if len(daily.Buckets) != 2 {
		t.Fatalf("expected 2 daily buckets, got %d", len(daily.Buckets))
	}
	if daily.Buckets[0].Key != "2026-12-20" || daily.Buckets[1].Key != "2026-12-22" {
		t.Fatalf("unexpected keys: %+v", daily.Buckets)
	}
	if daily.Total.Calls != 3 || daily.Total.UnpricedCalls != 1 {
		t.Fatalf("unexpected total: %+v", daily.Total)
	}
	if len(daily.UnpricedModels) != 1 || daily.UnpricedModels[0] != "mystery-model-9" {
		t.Fatalf("unexpected unpriced models: %v", daily.UnpricedModels)
	}

	// Weekly UTC splits W51 and W52
	weeklyUTC := Build(recs, tbl, ModeWeekly, Filter{Loc: time.UTC})
	if len(weeklyUTC.Buckets) != 2 {
		t.Fatalf("expected 2 weekly UTC buckets, got %d", len(weeklyUTC.Buckets))
	}
	if weeklyUTC.Buckets[0].Key != "2026-W51" || weeklyUTC.Buckets[1].Key != "2026-W52" {
		t.Fatalf("unexpected weekly keys: %s, %s", weeklyUTC.Buckets[0].Key, weeklyUTC.Buckets[1].Key)
	}

	// Weekly UTC+8 puts both into W52
	locSh := time.FixedZone("CST", 8*3600)
	weeklyCST := Build(recs, tbl, ModeWeekly, Filter{Loc: locSh})
	if len(weeklyCST.Buckets) != 1 || weeklyCST.Buckets[0].Key != "2026-W52" {
		t.Fatalf("expected 1 weekly CST bucket (2026-W52), got %+v", weeklyCST.Buckets)
	}

	// Monthly
	monthly := Build(recs, tbl, ModeMonthly, Filter{Loc: time.UTC})
	if len(monthly.Buckets) != 1 || monthly.Buckets[0].Key != "2026-12" {
		t.Fatalf("unexpected monthly: %+v", monthly.Buckets)
	}

	// Models sorted by cost desc
	models := Build(recs, tbl, ModeModels, Filter{Loc: time.UTC})
	if len(models.Buckets) != 3 {
		t.Fatalf("expected 3 models, got %d", len(models.Buckets))
	}
	if models.Buckets[0].Key != "claude-opus-5-5" {
		t.Fatalf("expected claude-opus-5-5 highest cost, got %s", models.Buckets[0].Key)
	}

	// Filter by model + date
	filtered := Build(recs, tbl, ModeDaily, Filter{
		Loc:         time.UTC,
		ModelSubstr: "NEON",
		Since:       time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC),
		Until:       time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC),
	})
	if filtered.Total.Calls != 1 {
		t.Fatalf("expected 1 filtered call, got %d", filtered.Total.Calls)
	}
	wantCost := (1000*3.0 + 2000*0.15 + 500*15.0) / 1e6
	if math.Abs(filtered.Total.APICost-wantCost) > 1e-12 {
		t.Fatalf("got cost %v want %v", filtered.Total.APICost, wantCost)
	}
}
