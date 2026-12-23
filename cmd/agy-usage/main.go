package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/MisakiNet/agy-usage/internal/agg"
	"github.com/MisakiNet/agy-usage/internal/pricing"
	"github.com/MisakiNet/agy-usage/internal/render"
	"github.com/MisakiNet/agy-usage/internal/source"
)

const version = "0.1.0"

type stringSlice []string

func (s *stringSlice) String() string { return strings.Join(*s, ",") }
func (s *stringSlice) Set(v string) error {
	*s = append(*s, v)
	return nil
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "agy-usage: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	cmd := "daily"
	rest := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd = strings.ToLower(args[0])
		rest = args[1:]
	}

	fs := flag.NewFlagSet("agy-usage", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = printUsage

	var (
		sinceStr    string
		untilStr    string
		days        int
		modelFilter string
		breakdown   bool
		summary     bool
		exact       bool
		asJSON      bool
		asCSV       bool
		tzName      string
		pricingPath string
		noColor     bool
		showVersion bool
		dataDirs    stringSlice
	)

	fs.StringVar(&sinceStr, "since", "", "include records on/after YYYY-MM-DD")
	fs.StringVar(&untilStr, "until", "", "include records on/before YYYY-MM-DD")
	fs.IntVar(&days, "days", 0, "include the last N days (inclusive of today)")
	fs.StringVar(&modelFilter, "model", "", "filter by model substring (case-insensitive)")
	fs.BoolVar(&breakdown, "breakdown", true, "show per-model breakdown under each period (default: true)")
	fs.BoolVar(&breakdown, "b", true, "shorthand for --breakdown")
	fs.BoolVar(&summary, "summary", false, "hide per-model breakdown (show period totals only)")
	fs.BoolVar(&summary, "s", false, "shorthand for --summary")
	fs.BoolVar(&summary, "no-breakdown", false, "hide per-model breakdown (alias for --summary)")
	fs.BoolVar(&exact, "exact", false, "display full comma-separated token counts")
	fs.BoolVar(&asJSON, "json", false, "output JSON")
	fs.BoolVar(&asCSV, "csv", false, "output CSV")
	fs.StringVar(&tzName, "tz", "Local", "IANA timezone for bucketing (e.g. UTC, Asia/Shanghai)")
	fs.Var(&dataDirs, "data-dir", "override Antigravity data directory (repeatable)")
	fs.StringVar(&pricingPath, "pricing", "", "path to TOML pricing override file")
	fs.BoolVar(&noColor, "no-color", false, "disable ANSI colors")
	fs.BoolVar(&showVersion, "version", false, "print version and exit")
	fs.BoolVar(&showVersion, "v", false, "shorthand for --version")

	if err := fs.Parse(rest); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if showVersion {
		fmt.Printf("agy-usage %s\n", version)
		return nil
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument: %s", fs.Arg(0))
	}
	if asJSON && asCSV {
		return fmt.Errorf("cannot combine --json and --csv")
	}

	loc, err := loadLocation(tzName)
	if err != nil {
		return err
	}

	explicitPricing := pricingPath != ""
	if !explicitPricing {
		pricingPath = pricing.DefaultConfigPath()
	}
	tbl, err := pricing.Load(pricingPath, explicitPricing)
	if err != nil {
		return err
	}

	if summary {
		breakdown = false
	}
	useColor := !noColor && os.Getenv("NO_COLOR") == "" && render.IsTTY(os.Stdout)
	renderOpts := render.Options{
		Breakdown: breakdown,
		Exact:     exact,
		Color:     useColor,
	}

	if cmd == "pricing" {
		now := time.Now().In(loc)
		if asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(tbl.Entries(now))
		}
		render.PricingTable(os.Stdout, tbl, now, renderOpts)
		return nil
	}

	mode, err := parseMode(cmd)
	if err != nil {
		return err
	}

	filter, err := buildFilter(sinceStr, untilStr, days, modelFilter, loc)
	if err != nil {
		return err
	}

	roots := source.ResolveRoots(dataDirs)
	if len(roots) == 0 {
		return fmt.Errorf("no Antigravity data directories found")
	}
	records, stats, err := source.Load(roots)
	if err != nil {
		return err
	}
	for _, w := range stats.Warnings {
		fmt.Fprintf(os.Stderr, "warning: %s\n", w)
	}

	report := agg.Build(records, tbl, mode, filter)

	switch {
	case asJSON:
		return render.JSON(os.Stdout, report)
	case asCSV:
		return render.CSV(os.Stdout, report, breakdown)
	default:
		render.Table(os.Stdout, report, renderOpts)
		return nil
	}
}

func parseMode(cmd string) (agg.Mode, error) {
	switch cmd {
	case "daily", "day", "d":
		return agg.ModeDaily, nil
	case "weekly", "week", "w":
		return agg.ModeWeekly, nil
	case "monthly", "month", "m":
		return agg.ModeMonthly, nil
	case "models", "model":
		return agg.ModeModels, nil
	default:
		return "", fmt.Errorf("unknown command %q (expected daily, weekly, monthly, models, or pricing)", cmd)
	}
}

func loadLocation(name string) (*time.Location, error) {
	if name == "" || strings.EqualFold(name, "local") {
		return time.Local, nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("invalid timezone %q: %w", name, err)
	}
	return loc, nil
}

func buildFilter(sinceStr, untilStr string, days int, model string, loc *time.Location) (agg.Filter, error) {
	f := agg.Filter{
		ModelSubstr: model,
		Loc:         loc,
	}
	if days < 0 {
		return f, fmt.Errorf("--days must be >= 0")
	}
	if days > 0 && sinceStr != "" {
		return f, fmt.Errorf("cannot combine --days and --since")
	}
	if days > 0 {
		now := time.Now().In(loc)
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
		f.Since = today.AddDate(0, 0, -(days - 1))
	}
	if sinceStr != "" {
		t, err := time.ParseInLocation("2006-01-02", sinceStr, loc)
		if err != nil {
			return f, fmt.Errorf("invalid --since %q (expected YYYY-MM-DD): %w", sinceStr, err)
		}
		f.Since = t
	}
	if untilStr != "" {
		t, err := time.ParseInLocation("2006-01-02", untilStr, loc)
		if err != nil {
			return f, fmt.Errorf("invalid --until %q (expected YYYY-MM-DD): %w", untilStr, err)
		}
		f.Until = t.AddDate(0, 0, 1) // inclusive of YYYY-MM-DD
	}
	if !f.Since.IsZero() && !f.Until.IsZero() && !f.Since.Before(f.Until) {
		return f, fmt.Errorf("--since must be on or before --until")
	}
	return f, nil
}

func printUsage() {
	fmt.Fprintf(os.Stderr, `agy-usage - local Antigravity token usage and API cost reporter

Usage:
  agy-usage [command] [flags]

Commands:
  daily, day, d        Group usage by day (default)
  weekly, week, w      Group usage by ISO week (Mon-Sun)
  monthly, month, m    Group usage by month
  models, model        Group usage by canonical model
  pricing              Show active API pricing table (USD / 1M tokens)

Flags:
  --since YYYY-MM-DD   Include records on or after date
  --until YYYY-MM-DD   Include records on or before date
  --days N             Include the last N days (inclusive of today)
  --model SUBSTR       Filter by model name substring (case-insensitive)
  -b, --breakdown      Show per-model rows under each period (default: true)
  -s, --summary        Hide per-model rows (period totals only)
  --no-breakdown       Alias for --summary
  --exact              Print full comma-separated token counts
  --json               Output JSON
  --csv                Output CSV
  --tz IANA            Timezone for bucketing (default: Local)
  --data-dir PATH      Override Antigravity data directory (repeatable)
  --pricing PATH       TOML pricing override file
  --no-color           Disable ANSI colors
  -v, --version        Print version
  -h, --help           Show help
`)
}
