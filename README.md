# agy-usage

Local CLI tool for extracting Antigravity (`agy`) token usage by day, ISO week, month, or model and converting it to equivalent official Gemini / Anthropic API cost (USD).

## Install

Download a prebuilt archive from [GitHub Releases](https://github.com/jerrita/agy-usage/releases):

- macOS arm64 (`darwin_arm64.tar.gz`)
- Linux x64 (`linux_amd64.tar.gz`) / arm64 (`linux_arm64.tar.gz`)
- Windows x64 (`windows_amd64.zip`)

Or install from source:

```bash
go install github.com/jerrita/agy-usage/cmd/agy-usage@latest
# or from a local clone:
make install   # installs static binary to ~/.local/bin/agy-usage
```

## Usage

```bash
agy-usage                 # daily summary with per-model breakdown (default)
agy-usage daily --days 7  # last 7 days by model
agy-usage daily -s        # period totals only (hide per-model rows)
agy-usage weekly          # ISO weeks (Mon-Sun) with per-model breakdown
agy-usage monthly         # monthly summary with per-model breakdown
agy-usage models          # totals by canonical model
agy-usage pricing         # active pricing table (USD / 1M tokens)
```

Flags:

- `--since YYYY-MM-DD`, `--until YYYY-MM-DD`, `--days N`: date filters (in `--tz`)
- `--model <substr>`: case-insensitive substring filter
- `-b, --breakdown`: per-model rows under each time bucket (default: true)
- `-s, --summary`, `--no-breakdown`: hide per-model rows (show period totals only)
- `--exact`: comma-separated exact token counts instead of `K`/`M`/`B`
- `--json`, `--csv`: structured output
- `--tz <IANA>`: bucketing timezone (default `Local`)
- `--data-dir <path>`: override data roots (repeatable or comma-separated; env `AGY_USAGE_DATA_DIRS`)
- `--pricing <path>`: custom TOML pricing override file
- `--no-color`: disable ANSI colors

## Data Sources

Reads existing local directories in order:

- `~/.gemini/antigravity`
- `~/.gemini/antigravity-cli`
- `~/.gemini/antigravity-ide`

Extracts usage from `conversations/*.db` (read-only with live WAL visibility) and supplements overwritten/missing turns from `brain/*/.system_generated/logs/transcript.jsonl`. Calls are deduplicated globally by `request_id` (falling back to `(conversation_id, step_index, timestamp, input, cache_read, output)`).

## Pricing Overrides

Built-in rates follow official Gemini API and Anthropic API pricing (including 2027-01-01 cutover for `gemini-3.8-flash`/`gemini-3.6-flash` and context-length tiers for `gemini-3.1-pro` >200K and `claude-haiku-5-5` >100K).

To override or add rates, create `~/.config/agy-usage/pricing.toml` (or pass `--pricing`):

```toml
[models.gemini-4-neon]
input = 3.00
cache_read = 0.15
output = 15.00
```

## License

Licensed under [MITNC-1.0](LICENSE) (`LicenseRef-MITNC-1.0`).
