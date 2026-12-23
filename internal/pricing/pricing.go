package pricing

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Rate stores USD prices per 1,000,000 tokens.
type Rate struct {
	Input     float64 `toml:"input" json:"input"`
	CacheRead float64 `toml:"cache_read" json:"cache_read"`
	Output    float64 `toml:"output" json:"output"`
}

// Schedule describes a built-in canonical model and its pricing tiers.
type Schedule struct {
	Canonical string
	Provider  string
	Default   Rate
	Notes     string
	resolve   func(ts time.Time, promptTokens int64) Rate
}

// EffectiveRate returns the active rate for a given timestamp and total prompt size.
func (s Schedule) EffectiveRate(ts time.Time, promptTokens int64) Rate {
	if s.resolve != nil {
		return s.resolve(ts, promptTokens)
	}
	return s.Default
}

// Table holds built-in schedules plus optional TOML overrides.
type Table struct {
	overrides map[string]Rate
}

var flashRateCutover = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

func flash38Resolve(ts time.Time, _ int64) Rate {
	if !ts.IsZero() && !ts.Before(flashRateCutover) {
		return Rate{Input: 1.50, CacheRead: 0.15, Output: 7.50}
	}
	return Rate{Input: 0.75, CacheRead: 0.075, Output: 3.75}
}

func gemini31ProResolve(_ time.Time, promptTokens int64) Rate {
	if promptTokens > 200_000 {
		return Rate{Input: 4.00, CacheRead: 0.40, Output: 18.00}
	}
	return Rate{Input: 2.00, CacheRead: 0.20, Output: 12.00}
}

func claudeHaiku55Resolve(_ time.Time, promptTokens int64) Rate {
	if promptTokens > 100_000 {
		return Rate{Input: 0.50, CacheRead: 0.05, Output: 2.50}
	}
	return Rate{Input: 0.10, CacheRead: 0.01, Output: 0.50}
}

var builtins = []Schedule{
	{
		Canonical: "gemini-4-carbon",
		Provider:  "Google",
		Default:   Rate{Input: 4.00, CacheRead: 0.20, Output: 20.00},
	},
	{
		Canonical: "gemini-4-neon",
		Provider:  "Google",
		Default:   Rate{Input: 3.00, CacheRead: 0.15, Output: 15.00},
	},
	{
		Canonical: "gemini-4-hydrogen",
		Provider:  "Google",
		Default:   Rate{Input: 1.50, CacheRead: 0.075, Output: 7.50},
	},
	{
		Canonical: "gemini-helium",
		Provider:  "Google",
		Default:   Rate{Input: 1.50, CacheRead: 0.075, Output: 7.50},
	},
	{
		Canonical: "gemini-3.8-flash",
		Provider:  "Google",
		Default:   Rate{Input: 0.75, CacheRead: 0.075, Output: 3.75},
		Notes:     "$1.50/$0.15/$7.50 from 2027-01-01",
		resolve:   flash38Resolve,
	},
	{
		Canonical: "gemini-3.6-flash",
		Provider:  "Google",
		Default:   Rate{Input: 0.75, CacheRead: 0.075, Output: 3.75},
		Notes:     "$1.50/$0.15/$7.50 from 2027-01-01",
		resolve:   flash38Resolve,
	},
	{
		Canonical: "gemini-3.5-flash-lite",
		Provider:  "Google",
		Default:   Rate{Input: 0.30, CacheRead: 0.03, Output: 2.50},
	},
	{
		Canonical: "gemini-3.5-flash",
		Provider:  "Google",
		Default:   Rate{Input: 1.50, CacheRead: 0.15, Output: 9.00},
	},
	{
		Canonical: "gemini-3.1-pro",
		Provider:  "Google",
		Default:   Rate{Input: 2.00, CacheRead: 0.20, Output: 12.00},
		Notes:     "$4.00/$0.40/$18.00 when prompt > 200K",
		resolve:   gemini31ProResolve,
	},
	{
		Canonical: "gemini-3.1-flash-lite",
		Provider:  "Google",
		Default:   Rate{Input: 0.25, CacheRead: 0.025, Output: 1.50},
	},
	{
		Canonical: "gemini-3-flash",
		Provider:  "Google",
		Default:   Rate{Input: 0.50, CacheRead: 0.05, Output: 3.00},
	},
	{
		Canonical: "gemini-2.5-flash-lite",
		Provider:  "Google",
		Default:   Rate{Input: 0.10, CacheRead: 0.01, Output: 0.40},
	},
	{
		Canonical: "claude-opus-5-5",
		Provider:  "Anthropic",
		Default:   Rate{Input: 4.00, CacheRead: 0.20, Output: 20.00},
	},
	{
		Canonical: "claude-opus-5",
		Provider:  "Anthropic",
		Default:   Rate{Input: 5.00, CacheRead: 0.50, Output: 25.00},
	},
	{
		Canonical: "claude-opus-4-6",
		Provider:  "Anthropic",
		Default:   Rate{Input: 5.00, CacheRead: 0.50, Output: 25.00},
	},
	{
		Canonical: "claude-sonnet-5-5",
		Provider:  "Anthropic",
		Default:   Rate{Input: 2.00, CacheRead: 0.10, Output: 10.00},
	},
	{
		Canonical: "claude-sonnet-5",
		Provider:  "Anthropic",
		Default:   Rate{Input: 2.00, CacheRead: 0.20, Output: 10.00},
	},
	{
		Canonical: "claude-sonnet-4-6",
		Provider:  "Anthropic",
		Default:   Rate{Input: 3.00, CacheRead: 0.30, Output: 15.00},
	},
	{
		Canonical: "claude-haiku-5-5",
		Provider:  "Anthropic",
		Default:   Rate{Input: 0.10, CacheRead: 0.01, Output: 0.50},
		Notes:     "$0.50/$0.05/$2.50 when prompt > 100K",
		resolve:   claudeHaiku55Resolve,
	},
	{
		Canonical: "claude-haiku-4-5",
		Provider:  "Anthropic",
		Default:   Rate{Input: 1.00, CacheRead: 0.10, Output: 5.00},
	},
}

var builtinByName = func() map[string]Schedule {
	m := make(map[string]Schedule, len(builtins))
	for _, s := range builtins {
		m[s.Canonical] = s
	}
	return m
}()

type overrideFile struct {
	Models map[string]Rate `toml:"models"`
}

// DefaultConfigPath returns ~/.config/agy-usage/pricing.toml if resolvable.
func DefaultConfigPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "agy-usage", "pricing.toml")
}

// Load returns a Table with built-in rates and optional overrides from path.
// If explicit is false and path does not exist, built-in rates are returned without error.
func Load(path string, explicit bool) (*Table, error) {
	t := &Table{overrides: make(map[string]Rate)}
	if path == "" {
		return t, nil
	}
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) && !explicit {
			return t, nil
		}
		return nil, fmt.Errorf("read pricing config %s: %w", path, err)
	}
	var cfg overrideFile
	if _, err := toml.DecodeFile(path, &cfg); err != nil {
		return nil, fmt.Errorf("parse pricing config %s: %w", path, err)
	}
	for k, v := range cfg.Models {
		key := strings.ToLower(strings.TrimSpace(k))
		t.overrides[key] = v
	}
	return t, nil
}

// CanonicalModel maps a raw Antigravity model ID or variant to its canonical pricing key.
func CanonicalModel(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "unknown"
	}
	switch {
	case strings.HasPrefix(s, "gemini-4-carbon"), s == "orchestrator-carbon":
		return "gemini-4-carbon"
	case strings.HasPrefix(s, "gemini-4-neon"), s == "gemini-pro-orchestrator-neon":
		return "gemini-4-neon"
	case strings.HasPrefix(s, "gemini-4-hydrogen"):
		return "gemini-4-hydrogen"
	case strings.HasPrefix(s, "gemini-helium"), strings.HasPrefix(s, "gemini-4-helium"), s == "gemini-flash-worker-agy":
		return "gemini-helium"
	case strings.HasPrefix(s, "gemini-3.8-flash"):
		return "gemini-3.8-flash"
	case strings.HasPrefix(s, "gemini-3.6-flash"), strings.HasPrefix(s, "gemini-3.7-flash"):
		return "gemini-3.6-flash"
	case strings.HasPrefix(s, "gemini-3.5-flash-lite"):
		return "gemini-3.5-flash-lite"
	case strings.HasPrefix(s, "gemini-3.5-flash"), s == "gemini-3-flash-b":
		return "gemini-3.5-flash"
	case strings.HasPrefix(s, "gemini-3.1-pro"), s == "gemini-pro-default", s == "gemini-pro-agent":
		return "gemini-3.1-pro"
	case strings.HasPrefix(s, "gemini-3.1-flash-lite"):
		return "gemini-3.1-flash-lite"
	case strings.HasPrefix(s, "gemini-3-flash"):
		return "gemini-3-flash"
	case strings.HasPrefix(s, "gemini-2.5-flash-lite"):
		return "gemini-2.5-flash-lite"
	case strings.HasPrefix(s, "claude-opus-5-5"), strings.HasPrefix(s, "claude-opus-5-6"):
		return "claude-opus-5-5"
	case s == "claude-opus-5":
		return "claude-opus-5"
	case strings.HasPrefix(s, "claude-opus-4-5"), strings.HasPrefix(s, "claude-opus-4-6"),
		strings.HasPrefix(s, "claude-opus-4-7"), strings.HasPrefix(s, "claude-opus-4-8"):
		return "claude-opus-4-6"
	case strings.HasPrefix(s, "claude-sonnet-5-5"), strings.HasPrefix(s, "claude-sonnet-5-6"):
		return "claude-sonnet-5-5"
	case s == "claude-sonnet-5":
		return "claude-sonnet-5"
	case strings.HasPrefix(s, "claude-sonnet-4-6"), strings.HasPrefix(s, "claude-sonnet-4-5"):
		return "claude-sonnet-4-6"
	case strings.HasPrefix(s, "claude-haiku-5-5"):
		return "claude-haiku-5-5"
	case strings.HasPrefix(s, "claude-haiku-4-5"):
		return "claude-haiku-4-5"
	default:
		return s
	}
}

// Cost calculates the equivalent API cost and cache read savings in USD.
func (t *Table) Cost(model string, ts time.Time, input, cacheRead, output int64) (cost float64, cacheSavings float64, ok bool) {
	rate, ok := t.Lookup(model, ts, input+cacheRead)
	if !ok {
		return 0, 0, false
	}
	const perMillion = 1_000_000.0
	cost = (float64(input)*rate.Input + float64(cacheRead)*rate.CacheRead + float64(output)*rate.Output) / perMillion
	cacheSavings = float64(cacheRead) * (rate.Input - rate.CacheRead) / perMillion
	if cacheSavings < 0 {
		cacheSavings = 0
	}
	return cost, cacheSavings, true
}

// Lookup resolves the active rate for model at ts with promptTokens total input context.
func (t *Table) Lookup(model string, ts time.Time, promptTokens int64) (Rate, bool) {
	rawKey := strings.ToLower(strings.TrimSpace(model))
	canon := CanonicalModel(model)
	if r, exists := t.overrides[rawKey]; exists {
		return r, true
	}
	if r, exists := t.overrides[canon]; exists {
		return r, true
	}
	if s, exists := builtinByName[canon]; exists {
		return s.EffectiveRate(ts, promptTokens), true
	}
	return Rate{}, false
}

// Entry is a single active row returned by Entries for display or JSON export.
type Entry struct {
	Model    string `json:"model"`
	Provider string `json:"provider"`
	Rate
	Override bool   `json:"override,omitempty"`
	Notes    string `json:"notes,omitempty"`
}

// Entries returns all built-in schedules (with overrides applied) plus any custom overrides.
func (t *Table) Entries(at time.Time) []Entry {
	out := make([]Entry, 0, len(builtins)+len(t.overrides))
	seen := make(map[string]bool, len(builtins))
	for _, s := range builtins {
		seen[s.Canonical] = true
		e := Entry{
			Model:    s.Canonical,
			Provider: s.Provider,
			Rate:     s.EffectiveRate(at, 0),
			Notes:    s.Notes,
		}
		if r, ok := t.overrides[s.Canonical]; ok {
			e.Rate = r
			e.Override = true
			e.Notes = "custom override"
		}
		out = append(out, e)
	}
	for k, r := range t.overrides {
		if seen[k] {
			continue
		}
		out = append(out, Entry{
			Model:    k,
			Provider: "Custom",
			Rate:     r,
			Override: true,
			Notes:    "custom override",
		})
	}
	return out
}
