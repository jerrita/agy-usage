package render

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/MisakiNet/agy-usage/internal/agg"
	"github.com/MisakiNet/agy-usage/internal/pricing"
)

// Options controls output formatting.
type Options struct {
	Breakdown bool
	Exact     bool
	Color     bool
}

// IsTTY reports whether f is connected to a terminal character device.
func IsTTY(f *os.File) bool {
	if f == nil {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

// Table prints an aligned report table to w.
func Table(w io.Writer, report agg.Report, opts Options) {
	if len(report.Buckets) == 0 {
		fmt.Fprintln(w, "No usage records matched.")
		return
	}

	firstHeader := "Period"
	if report.Mode == agg.ModeModels {
		firstHeader = "Model"
	}

	type row struct {
		label string
		t     agg.Totals
		sub   bool
	}
	rows := make([]row, 0, len(report.Buckets)*2)
	maxLabel := len(firstHeader)
	if len("Total") > maxLabel {
		maxLabel = len("Total")
	}
	for _, b := range report.Buckets {
		rows = append(rows, row{label: b.Label, t: b.Totals})
		if len(b.Label) > maxLabel {
			maxLabel = len(b.Label)
		}
		if opts.Breakdown && report.Mode != agg.ModeModels {
			for _, m := range b.Models {
				lbl := "  └ " + m.Model
				rows = append(rows, row{label: lbl, t: m.Totals, sub: true})
				if len(lbl) > maxLabel {
					maxLabel = len(lbl)
				}
			}
		}
	}

	// Calculate rune width for accurate alignment with box-drawing characters.
	wLabel := maxLabel
	for _, r := range rows {
		if rw := runeLen(r.label); rw > wLabel {
			wLabel = rw
		}
	}

	cBold := ""
	cDim := ""
	cCyan := ""
	cGreen := ""
	cYellow := ""
	cReset := ""
	if opts.Color {
		cBold = "\033[1m"
		cDim = "\033[2m"
		cCyan = "\033[36m"
		cGreen = "\033[32m"
		cYellow = "\033[33m"
		cReset = "\033[0m"
	}

	fmtNum := func(n int64) string {
		if opts.Exact {
			return formatComma(n)
		}
		return formatCompact(n)
	}

	wCalls := 6
	wTok := 10
	if opts.Exact {
		wTok = 14
	}
	wCache := 7
	wCost := 10

	lineLen := wLabel + 2 + wCalls + 2 + wTok*4 + 8 + wCache + 2 + wCost
	sep := strings.Repeat("─", lineLen)

	fmt.Fprintf(w, "%s%s  %s  %s  %s  %s  %s  %s  %s%s\n",
		cBold,
		padRight(firstHeader, wLabel),
		padLeft("Calls", wCalls),
		padLeft("Input", wTok),
		padLeft("Cache Read", wTok),
		padLeft("Output", wTok),
		padLeft("Total", wTok),
		padLeft("Cache%", wCache),
		padLeft("API Cost", wCost),
		cReset,
	)
	fmt.Fprintln(w, cDim+sep+cReset)

	for _, r := range rows {
		costStr := formatUSD(r.t.APICost)
		if r.t.UnpricedCalls > 0 {
			costStr += "*"
		}
		line := fmt.Sprintf("%s  %s  %s  %s  %s  %s  %s  %s",
			padRight(r.label, wLabel),
			padLeft(formatComma(r.t.Calls), wCalls),
			padLeft(fmtNum(r.t.InputTokens), wTok),
			padLeft(fmtNum(r.t.CacheRead), wTok),
			padLeft(fmtNum(r.t.OutputTokens), wTok),
			padLeft(fmtNum(r.t.TotalTokens), wTok),
			padLeft(fmt.Sprintf("%.1f%%", r.t.CacheHitRate()), wCache),
			padLeft(costStr, wCost),
		)
		if r.sub {
			fmt.Fprintln(w, cDim+line+cReset)
		} else {
			fmt.Fprintf(w, "%s%s%s  %s  %s  %s  %s  %s  %s  %s%s%s\n",
				cCyan, padRight(r.label, wLabel), cReset,
				padLeft(formatComma(r.t.Calls), wCalls),
				padLeft(fmtNum(r.t.InputTokens), wTok),
				padLeft(fmtNum(r.t.CacheRead), wTok),
				padLeft(fmtNum(r.t.OutputTokens), wTok),
				padLeft(fmtNum(r.t.TotalTokens), wTok),
				padLeft(fmt.Sprintf("%.1f%%", r.t.CacheHitRate()), wCache),
				cGreen, padLeft(costStr, wCost), cReset,
			)
		}
	}

	fmt.Fprintln(w, cDim+sep+cReset)
	totCost := formatUSD(report.Total.APICost)
	if report.Total.UnpricedCalls > 0 {
		totCost += "*"
	}
	fmt.Fprintf(w, "%s%s  %s  %s  %s  %s  %s  %s  %s%s\n",
		cBold,
		padRight("Total", wLabel),
		padLeft(formatComma(report.Total.Calls), wCalls),
		padLeft(fmtNum(report.Total.InputTokens), wTok),
		padLeft(fmtNum(report.Total.CacheRead), wTok),
		padLeft(fmtNum(report.Total.OutputTokens), wTok),
		padLeft(fmtNum(report.Total.TotalTokens), wTok),
		padLeft(fmt.Sprintf("%.1f%%", report.Total.CacheHitRate()), wCache),
		padLeft(totCost, wCost),
		cReset,
	)

	fmt.Fprintf(w, "\n%sTZ:%s %s  |  %sEst. cache savings:%s %s\n",
		cDim, cReset, report.Timezone,
		cDim, cReset, formatUSD(report.Total.CacheSavings),
	)
	if report.Total.UnpricedCalls > 0 {
		fmt.Fprintf(w, "%s* Unpriced calls:%s %d (%s)\n",
			cYellow, cReset,
			report.Total.UnpricedCalls,
			strings.Join(report.UnpricedModels, ", "),
		)
	}
}

// JSON writes the report formatted as indented JSON.
func JSON(w io.Writer, report agg.Report) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(report)
}

// CSV writes the report as CSV rows. With breakdown enabled, per-model rows are emitted.
func CSV(w io.Writer, report agg.Report, breakdown bool) error {
	cw := csv.NewWriter(w)
	if breakdown && report.Mode != agg.ModeModels {
		if err := cw.Write([]string{
			"period", "label", "model", "calls",
			"input_tokens", "cache_read_tokens", "output_tokens", "total_tokens",
			"cache_hit_pct", "api_cost_usd", "cache_savings_usd", "unpriced_calls",
		}); err != nil {
			return err
		}
		for _, b := range report.Buckets {
			for _, m := range b.Models {
				if err := cw.Write([]string{
					b.Key, b.Label, m.Model,
					strconv.FormatInt(m.Calls, 10),
					strconv.FormatInt(m.InputTokens, 10),
					strconv.FormatInt(m.CacheRead, 10),
					strconv.FormatInt(m.OutputTokens, 10),
					strconv.FormatInt(m.TotalTokens, 10),
					fmt.Sprintf("%.2f", m.CacheHitRate()),
					fmt.Sprintf("%.6f", m.APICost),
					fmt.Sprintf("%.6f", m.CacheSavings),
					strconv.FormatInt(m.UnpricedCalls, 10),
				}); err != nil {
					return err
				}
			}
		}
	} else {
		if err := cw.Write([]string{
			"period", "label", "calls",
			"input_tokens", "cache_read_tokens", "output_tokens", "total_tokens",
			"cache_hit_pct", "api_cost_usd", "cache_savings_usd", "unpriced_calls",
		}); err != nil {
			return err
		}
		for _, b := range report.Buckets {
			if err := cw.Write([]string{
				b.Key, b.Label,
				strconv.FormatInt(b.Calls, 10),
				strconv.FormatInt(b.InputTokens, 10),
				strconv.FormatInt(b.CacheRead, 10),
				strconv.FormatInt(b.OutputTokens, 10),
				strconv.FormatInt(b.TotalTokens, 10),
				fmt.Sprintf("%.2f", b.CacheHitRate()),
				fmt.Sprintf("%.6f", b.APICost),
				fmt.Sprintf("%.6f", b.CacheSavings),
				strconv.FormatInt(b.UnpricedCalls, 10),
			}); err != nil {
				return err
			}
		}
	}
	cw.Flush()
	return cw.Error()
}

// PricingTable renders active per-1M-token rates.
func PricingTable(w io.Writer, tbl *pricing.Table, at time.Time, opts Options) {
	entries := tbl.Entries(at)
	cBold, cDim, cReset := "", "", ""
	if opts.Color {
		cBold = "\033[1m"
		cDim = "\033[2m"
		cReset = "\033[0m"
	}
	fmt.Fprintf(w, "%s%-24s  %-9s  %9s  %10s  %9s  %s%s\n",
		cBold, "Model", "Provider", "Input/1M", "Cache/1M", "Output/1M", "Notes", cReset)
	fmt.Fprintln(w, cDim+strings.Repeat("─", 88)+cReset)
	for _, e := range entries {
		fmt.Fprintf(w, "%-24s  %-9s  %9s  %10s  %9s  %s\n",
			e.Model, e.Provider,
			formatRate(e.Input), formatRate(e.CacheRead), formatRate(e.Output),
			e.Notes,
		)
	}
	fmt.Fprintf(w, "\n%sRates in USD per 1M tokens as of %s (override via ~/.config/agy-usage/pricing.toml or --pricing).%s\n",
		cDim, at.Format("2006-01-02"), cReset)
}

func formatRate(v float64) string {
	if v < 0.1 {
		return fmt.Sprintf("$%.3f", v)
	}
	return fmt.Sprintf("$%.2f", v)
}

func formatUSD(v float64) string {
	return "$" + formatFloatComma(v, 2)
}

func formatFloatComma(v float64, decimals int) string {
	neg := v < 0
	if neg {
		v = -v
	}
	s := strconv.FormatFloat(v, 'f', decimals, 64)
	intPart, fracPart, hasDot := strings.Cut(s, ".")
	intPart = insertCommas(intPart)
	res := intPart
	if hasDot {
		res += "." + fracPart
	}
	if neg {
		return "-" + res
	}
	return res
}

func formatComma(n int64) string {
	if n < 0 {
		return "-" + insertCommas(strconv.FormatInt(-n, 10))
	}
	return insertCommas(strconv.FormatInt(n, 10))
}

func insertCommas(s string) string {
	n := len(s)
	if n <= 3 {
		return s
	}
	var b strings.Builder
	b.Grow(n + (n-1)/3)
	rem := n % 3
	if rem > 0 {
		b.WriteString(s[:rem])
		b.WriteByte(',')
	}
	for i := rem; i < n; i += 3 {
		if i > rem {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func formatCompact(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	var out string
	switch {
	case n >= 1_000_000_000:
		out = fmt.Sprintf("%.2fB", float64(n)/1e9)
	case n >= 1_000_000:
		out = fmt.Sprintf("%.2fM", float64(n)/1e6)
	case n >= 1_000:
		out = fmt.Sprintf("%.1fK", float64(n)/1e3)
	default:
		out = strconv.FormatInt(n, 10)
	}
	if neg {
		return "-" + out
	}
	return out
}

func runeLen(s string) int {
	return len([]rune(s))
}

func padRight(s string, width int) string {
	pad := width - runeLen(s)
	if pad <= 0 {
		return s
	}
	return s + strings.Repeat(" ", pad)
}

func padLeft(s string, width int) string {
	pad := width - runeLen(s)
	if pad <= 0 {
		return s
	}
	return strings.Repeat(" ", pad) + s
}
