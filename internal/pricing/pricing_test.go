package pricing

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func almostEqual(a, b float64) bool {
	return math.Abs(a-b) < 1e-9
}

func TestCanonicalModel(t *testing.T) {
	cases := map[string]string{
		"gemini-4-neon-high":           "gemini-4-neon",
		"gemini-pro-orchestrator-neon": "gemini-4-neon",
		"gemini-4-carbon-high":         "gemini-4-carbon",
		"orchestrator-carbon":          "gemini-4-carbon",
		"gemini-4-hydrogen-medium":     "gemini-4-hydrogen",
		"gemini-helium-high":           "gemini-helium",
		"gemini-4-helium":              "gemini-helium",
		"gemini-flash-worker-agy":      "gemini-helium",
		"gemini-3-flash-b":             "gemini-3.5-flash",
		"gemini-3.5-flash-lite-001":    "gemini-3.5-flash-lite",
		"gemini-3-flash-preview":       "gemini-3-flash",
		"gemini-pro-default":           "gemini-3.1-pro",
		"gemini-pro-agent":             "gemini-3.1-pro",
		"claude-opus-5-5-high":         "claude-opus-5-5",
		"claude-opus-5-6":              "claude-opus-5-5",
		"claude-opus-5":                "claude-opus-5",
		"claude-opus-4-6":              "claude-opus-4-6",
		"claude-sonnet-5-5-medium":     "claude-sonnet-5-5",
		"claude-sonnet-5":              "claude-sonnet-5",
		"claude-sonnet-4-6":            "claude-sonnet-4-6",
		"claude-haiku-5-5":             "claude-haiku-5-5",
		"unknown-model-xyz":            "unknown-model-xyz",
	}
	for raw, want := range cases {
		if got := CanonicalModel(raw); got != want {
			t.Errorf("CanonicalModel(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestCostAndTiers(t *testing.T) {
	tbl, err := Load("", false)
	if err != nil {
		t.Fatal(err)
	}
	ts2026 := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	ts2027 := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

	// Gemini 4 Neon: $3 in / $0.15 cache / $15 out
	cost, save, ok := tbl.Cost("gemini-4-neon-high", ts2026, 1_000_000, 1_000_000, 1_000_000)
	if !ok || !almostEqual(cost, 18.15) || !almostEqual(save, 2.85) {
		t.Fatalf("neon: got cost=%v save=%v ok=%v", cost, save, ok)
	}

	// Gemini 3.8 Flash date cutover
	c26, _, ok := tbl.Cost("gemini-3.8-flash", ts2026, 1_000_000, 0, 1_000_000)
	if !ok || !almostEqual(c26, 4.50) {
		t.Fatalf("3.8-flash 2026: got %v ok=%v", c26, ok)
	}
	c27, _, ok := tbl.Cost("gemini-3.8-flash", ts2027, 1_000_000, 0, 1_000_000)
	if !ok || !almostEqual(c27, 9.00) {
		t.Fatalf("3.8-flash 2027: got %v ok=%v", c27, ok)
	}

	// Gemini 3.1 Pro context tier (<=200k vs >200k)
	pLow, _, _ := tbl.Cost("gemini-3.1-pro", ts2026, 100_000, 100_000, 0)
	if !almostEqual(pLow, (100_000*2.0+100_000*0.20)/1e6) {
		t.Fatalf("3.1-pro <=200k: got %v", pLow)
	}
	pHigh, _, _ := tbl.Cost("gemini-3.1-pro", ts2026, 150_000, 100_000, 0)
	if !almostEqual(pHigh, (150_000*4.0+100_000*0.40)/1e6) {
		t.Fatalf("3.1-pro >200k: got %v", pHigh)
	}

	// Claude Haiku 5.5 context tier (<=100k vs >100k)
	hLow, _, _ := tbl.Cost("claude-haiku-5-5", ts2026, 100_000, 0, 0)
	if !almostEqual(hLow, 0.01) {
		t.Fatalf("haiku-5-5 <=100k: got %v", hLow)
	}
	hHigh, _, _ := tbl.Cost("claude-haiku-5-5", ts2026, 100_001, 0, 0)
	if !almostEqual(hHigh, 100_001*0.50/1e6) {
		t.Fatalf("haiku-5-5 >100k: got %v", hHigh)
	}

	// Unknown model
	if _, _, ok := tbl.Cost("nonexistent-model", ts2026, 1000, 0, 100); ok {
		t.Fatalf("expected ok=false for unknown model")
	}
}

func TestOverrideConfig(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "pricing.toml")
	content := `
[models.gemini-4-neon]
input = 10.0
cache_read = 1.0
output = 20.0

[models.custom-model]
input = 2.0
cache_read = 0.2
output = 8.0
`
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	tbl, err := Load(cfgPath, true)
	if err != nil {
		t.Fatal(err)
	}
	cost, _, ok := tbl.Cost("gemini-4-neon-high", time.Now(), 1_000_000, 0, 0)
	if !ok || !almostEqual(cost, 10.0) {
		t.Fatalf("override neon: got %v ok=%v", cost, ok)
	}
	cost, _, ok = tbl.Cost("custom-model", time.Now(), 0, 0, 1_000_000)
	if !ok || !almostEqual(cost, 8.0) {
		t.Fatalf("custom model: got %v ok=%v", cost, ok)
	}

	// Missing implicit config should succeed
	if _, err := Load(filepath.Join(dir, "missing.toml"), false); err != nil {
		t.Fatalf("expected nil error for missing implicit config, got %v", err)
	}
	// Missing explicit config should fail
	if _, err := Load(filepath.Join(dir, "missing.toml"), true); err == nil {
		t.Fatalf("expected error for missing explicit config")
	}
}
