package agg

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/MisakiNet/agy-usage/internal/pricing"
	"github.com/MisakiNet/agy-usage/internal/source"
)

// Mode selects the aggregation granularity.
type Mode string

const (
	ModeDaily   Mode = "daily"
	ModeWeekly  Mode = "weekly"
	ModeMonthly Mode = "monthly"
	ModeModels  Mode = "models"
)

// Filter restricts which records are aggregated.
type Filter struct {
	Since       time.Time // inclusive lower bound in Loc (zero = none)
	Until       time.Time // exclusive upper bound in Loc (zero = none)
	ModelSubstr string    // case-insensitive substring match against raw or canonical model
	Loc         *time.Location
}

// Totals accumulates token counts and costs.
type Totals struct {
	Calls          int64            `json:"calls"`
	InputTokens    int64            `json:"input_tokens"`
	CacheRead      int64            `json:"cache_read_tokens"`
	OutputTokens   int64            `json:"output_tokens"`
	TotalTokens    int64            `json:"total_tokens"`
	APICost        float64          `json:"api_cost_usd"`
	CacheSavings   float64          `json:"cache_savings_usd"`
	UnpricedCalls  int64            `json:"unpriced_calls,omitempty"`
	UnpricedModels map[string]int64 `json:"-"`
}

// Add merges another record's metrics into t.
func (t *Totals) Add(input, cacheRead, output int64, cost, savings float64, priced bool, canonModel string) {
	t.Calls++
	t.InputTokens += input
	t.CacheRead += cacheRead
	t.OutputTokens += output
	t.TotalTokens += input + cacheRead + output
	t.APICost += cost
	t.CacheSavings += savings
	if !priced {
		t.UnpricedCalls++
		if t.UnpricedModels == nil {
			t.UnpricedModels = make(map[string]int64)
		}
		t.UnpricedModels[canonModel]++
	}
}

// CacheHitRate returns cache_read / (input + cache_read) * 100.
func (t Totals) CacheHitRate() float64 {
	denom := t.InputTokens + t.CacheRead
	if denom == 0 {
		return 0
	}
	return float64(t.CacheRead) * 100.0 / float64(denom)
}

// ModelRow holds aggregated metrics for a single canonical model inside a bucket.
type ModelRow struct {
	Model string `json:"model"`
	Totals
}

// Bucket represents one aggregated period or model row.
type Bucket struct {
	Key    string `json:"period"`
	Label  string `json:"label"`
	Totals `json:",inline"`
	Models []ModelRow `json:"models,omitempty"`
}

// Report is the complete result of aggregating records.
type Report struct {
	Mode           Mode     `json:"mode"`
	Timezone       string   `json:"timezone"`
	Buckets        []Bucket `json:"buckets"`
	Total          Totals   `json:"total"`
	UnpricedModels []string `json:"unpriced_models,omitempty"`
}

// Build aggregates records according to mode, filter, and pricing table.
func Build(records []source.Record, table *pricing.Table, mode Mode, filter Filter) Report {
	loc := filter.Loc
	if loc == nil {
		loc = time.Local
	}
	needle := strings.ToLower(strings.TrimSpace(filter.ModelSubstr))

	type bucketAcc struct {
		key    string
		label  string
		totals Totals
		models map[string]*Totals
	}
	buckets := make(map[string]*bucketAcc)
	var grand Totals

	for _, r := range records {
		canon := pricing.CanonicalModel(r.Model)
		if needle != "" &&
			!strings.Contains(strings.ToLower(r.Model), needle) &&
			!strings.Contains(canon, needle) {
			continue
		}

		var localTS time.Time
		if !r.Timestamp.IsZero() {
			localTS = r.Timestamp.In(loc)
		}
		if !filter.Since.IsZero() && (localTS.IsZero() || localTS.Before(filter.Since)) {
			continue
		}
		if !filter.Until.IsZero() && (localTS.IsZero() || !localTS.Before(filter.Until)) {
			continue
		}

		cost, savings, priced := table.Cost(r.Model, r.Timestamp, r.InputTokens, r.CacheRead, r.OutputTokens)
		grand.Add(r.InputTokens, r.CacheRead, r.OutputTokens, cost, savings, priced, canon)

		key, label := bucketKey(mode, localTS, canon)
		acc, ok := buckets[key]
		if !ok {
			acc = &bucketAcc{
				key:    key,
				label:  label,
				models: make(map[string]*Totals),
			}
			buckets[key] = acc
		}
		acc.totals.Add(r.InputTokens, r.CacheRead, r.OutputTokens, cost, savings, priced, canon)

		if mode != ModeModels {
			mt, ok := acc.models[canon]
			if !ok {
				mt = &Totals{}
				acc.models[canon] = mt
			}
			mt.Add(r.InputTokens, r.CacheRead, r.OutputTokens, cost, savings, priced, canon)
		}
	}

	out := make([]Bucket, 0, len(buckets))
	for _, acc := range buckets {
		b := Bucket{
			Key:    acc.key,
			Label:  acc.label,
			Totals: acc.totals,
		}
		if mode != ModeModels && len(acc.models) > 0 {
			mrows := make([]ModelRow, 0, len(acc.models))
			for m, mt := range acc.models {
				mrows = append(mrows, ModelRow{Model: m, Totals: *mt})
			}
			sort.Slice(mrows, func(i, j int) bool {
				if mrows[i].APICost != mrows[j].APICost {
					return mrows[i].APICost > mrows[j].APICost
				}
				if mrows[i].TotalTokens != mrows[j].TotalTokens {
					return mrows[i].TotalTokens > mrows[j].TotalTokens
				}
				return mrows[i].Model < mrows[j].Model
			})
			b.Models = mrows
		}
		out = append(out, b)
	}

	if mode == ModeModels {
		sort.Slice(out, func(i, j int) bool {
			if out[i].APICost != out[j].APICost {
				return out[i].APICost > out[j].APICost
			}
			if out[i].TotalTokens != out[j].TotalTokens {
				return out[i].TotalTokens > out[j].TotalTokens
			}
			return out[i].Key < out[j].Key
		})
	} else {
		sort.Slice(out, func(i, j int) bool {
			return out[i].Key < out[j].Key
		})
	}

	var unpriced []string
	if len(grand.UnpricedModels) > 0 {
		unpriced = make([]string, 0, len(grand.UnpricedModels))
		for m := range grand.UnpricedModels {
			unpriced = append(unpriced, m)
		}
		sort.Strings(unpriced)
	}

	return Report{
		Mode:           mode,
		Timezone:       loc.String(),
		Buckets:        out,
		Total:          grand,
		UnpricedModels: unpriced,
	}
}

func bucketKey(mode Mode, ts time.Time, canonModel string) (key, label string) {
	if mode == ModeModels {
		return canonModel, canonModel
	}
	if ts.IsZero() {
		return "unknown", "unknown"
	}
	switch mode {
	case ModeDaily:
		s := ts.Format("2006-01-02")
		return s, s
	case ModeWeekly:
		year, week := ts.ISOWeek()
		key = fmt.Sprintf("%04d-W%02d", year, week)
		// Compute ISO week Monday..Sunday boundaries
		offset := (int(ts.Weekday()) + 6) % 7 // Mon=0 .. Sun=6
		mon := time.Date(ts.Year(), ts.Month(), ts.Day()-offset, 0, 0, 0, 0, ts.Location())
		sun := mon.AddDate(0, 0, 6)
		label = fmt.Sprintf("%s (%s-%s)", key, mon.Format("01/02"), sun.Format("01/02"))
		return key, label
	case ModeMonthly:
		s := ts.Format("2006-01")
		return s, s
	default:
		s := ts.Format("2006-01-02")
		return s, s
	}
}
