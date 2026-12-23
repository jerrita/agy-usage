package source

import (
	"bufio"
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"github.com/jerrita/agy-usage/internal/proto"
)

// Record represents a single deduplicated LLM API call extracted from Antigravity logs.
type Record struct {
	Timestamp      time.Time
	ConversationID string
	StepIndex      int64
	Model          string
	InputTokens    int64
	CacheRead      int64
	OutputTokens   int64
	ThinkingTokens int64
	ResponseTokens int64
	RequestID      string
	Source         string // "db" or "transcript"
}

// Stats summarizes loading and deduplication results.
type Stats struct {
	Roots        []string
	DBFiles      int
	Transcripts  int
	RawRecords   int
	Deduplicated int
	FromDB       int
	FromTrans    int
	Warnings     []string
}

var enumToModel = map[uint64]string{
	1016: "gemini-3.1-pro",
	1020: "gemini-3.5-flash",
	1035: "claude-sonnet-4-6",
	1050: "gemini-2.5-flash-lite",
	1318: "gemini-3.8-flash",
	1401: "claude-opus-5-5-medium",
	1402: "claude-opus-5-5-high",
	1404: "claude-sonnet-5-5-medium",
	1427: "gemini-4-carbon-high",
	1462: "gemini-4-hydrogen-medium",
	1525: "gemini-4-hydrogen-high",
	1526: "gemini-4-hydrogen-medium",
	1532: "gemini-4-neon-high",
	1533: "gemini-4-neon-medium",
	1537: "gemini-pro-orchestrator-neon",
	1556: "gemini-helium-high",
	1557: "gemini-helium-medium",
	1669: "gemini-flash-worker-agy",
}

// DefaultRoots returns existing Antigravity data directories under the user's home.
func DefaultRoots() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	candidates := []string{
		filepath.Join(home, ".gemini", "antigravity"),
		filepath.Join(home, ".gemini", "antigravity-cli"),
		filepath.Join(home, ".gemini", "antigravity-ide"),
	}
	var out []string
	for _, dir := range candidates {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			out = append(out, dir)
		}
	}
	return out
}

// ResolveRoots picks explicit CLI roots, AGY_USAGE_DATA_DIRS, or DefaultRoots.
func ResolveRoots(explicit []string) []string {
	if len(explicit) > 0 {
		return splitRoots(explicit)
	}
	if env := strings.TrimSpace(os.Getenv("AGY_USAGE_DATA_DIRS")); env != "" {
		return splitRoots([]string{env})
	}
	return DefaultRoots()
}

func splitRoots(inputs []string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, item := range inputs {
		for _, part := range strings.Split(item, ",") {
			p := strings.TrimSpace(part)
			if p == "" {
				continue
			}
			abs, err := filepath.Abs(p)
			if err == nil {
				p = abs
			}
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	return out
}

type fileJob struct {
	root   string
	path   string
	convID string
}

type fileResult struct {
	idx     int
	records []Record
	warning string
}

type modelHint struct {
	variant string // f3.28
	id      string // f1.19
	display string // f1.21
}

func (h modelHint) best() string {
	switch {
	case h.variant != "":
		return h.variant
	case h.id != "":
		return h.id
	case h.display != "":
		return h.display
	default:
		return ""
	}
}

type fallbackKey struct {
	convID    string
	stepIdx   int64
	tsSec     int64
	input     int64
	cacheRead int64
	output    int64
}

type dbStepKey struct {
	convID    string
	stepIdx   int64
	input     int64
	cacheRead int64
	output    int64
}

// Load discovers and parses all SQLite DBs and supplementary transcripts under roots.
func Load(roots []string) ([]Record, Stats, error) {
	stats := Stats{Roots: roots}

	var dbJobs []fileJob
	var trJobs []fileJob
	for _, root := range roots {
		convDir := filepath.Join(root, "conversations")
		if matches, err := filepath.Glob(filepath.Join(convDir, "*.db")); err == nil {
			sort.Strings(matches)
			for _, p := range matches {
				base := filepath.Base(p)
				dbJobs = append(dbJobs, fileJob{
					root:   root,
					path:   p,
					convID: strings.TrimSuffix(base, ".db"),
				})
			}
		}
		brainDir := filepath.Join(root, "brain")
		if matches, err := filepath.Glob(filepath.Join(brainDir, "*", ".system_generated", "logs", "transcript.jsonl")); err == nil {
			sort.Strings(matches)
			for _, p := range matches {
				// .../<cid>/.system_generated/logs/transcript.jsonl
				convDir := filepath.Dir(filepath.Dir(filepath.Dir(p)))
				trJobs = append(trJobs, fileJob{
					root:   root,
					path:   p,
					convID: filepath.Base(convDir),
				})
			}
		}
	}

	stats.DBFiles = len(dbJobs)
	stats.Transcripts = len(trJobs)

	dbResults := runPool(dbJobs, loadDB)
	trResults := runPool(trJobs, loadTranscript)

	seenReq := make(map[string]struct{}, 16384)
	seenFallback := make(map[fallbackKey]struct{}, 16384)
	dbSteps := make(map[dbStepKey]struct{}, 16384)

	records := make([]Record, 0, 16384)

	for _, res := range dbResults {
		if res.warning != "" {
			stats.Warnings = append(stats.Warnings, res.warning)
		}
		for _, r := range res.records {
			stats.RawRecords++
			dbSteps[dbStepKey{
				convID:    r.ConversationID,
				stepIdx:   r.StepIndex,
				input:     r.InputTokens,
				cacheRead: r.CacheRead,
				output:    r.OutputTokens,
			}] = struct{}{}

			if r.RequestID != "" {
				if _, dup := seenReq[r.RequestID]; dup {
					stats.Deduplicated++
					continue
				}
				seenReq[r.RequestID] = struct{}{}
			} else {
				fk := fallbackKey{
					convID:    r.ConversationID,
					stepIdx:   r.StepIndex,
					tsSec:     r.Timestamp.Unix(),
					input:     r.InputTokens,
					cacheRead: r.CacheRead,
					output:    r.OutputTokens,
				}
				if _, dup := seenFallback[fk]; dup {
					stats.Deduplicated++
					continue
				}
				seenFallback[fk] = struct{}{}
			}
			records = append(records, r)
			stats.FromDB++
		}
	}

	for _, res := range trResults {
		if res.warning != "" {
			stats.Warnings = append(stats.Warnings, res.warning)
		}
		for _, r := range res.records {
			stats.RawRecords++
			sk := dbStepKey{
				convID:    r.ConversationID,
				stepIdx:   r.StepIndex,
				input:     r.InputTokens,
				cacheRead: r.CacheRead,
				output:    r.OutputTokens,
			}
			if _, exists := dbSteps[sk]; exists {
				stats.Deduplicated++
				continue
			}
			fk := fallbackKey{
				convID:    r.ConversationID,
				stepIdx:   r.StepIndex,
				tsSec:     r.Timestamp.Unix(),
				input:     r.InputTokens,
				cacheRead: r.CacheRead,
				output:    r.OutputTokens,
			}
			if _, dup := seenFallback[fk]; dup {
				stats.Deduplicated++
				continue
			}
			seenFallback[fk] = struct{}{}
			records = append(records, r)
			stats.FromTrans++
		}
	}

	return records, stats, nil
}

func runPool(jobs []fileJob, fn func(fileJob) ([]Record, error)) []fileResult {
	results := make([]fileResult, len(jobs))
	if len(jobs) == 0 {
		return results
	}
	workers := runtime.NumCPU()
	if workers < 1 {
		workers = 1
	}
	if workers > len(jobs) {
		workers = len(jobs)
	}

	ch := make(chan int, len(jobs))
	for i := range jobs {
		ch <- i
	}
	close(ch)

	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for idx := range ch {
				recs, err := fn(jobs[idx])
				fr := fileResult{idx: idx, records: recs}
				if err != nil {
					fr.warning = fmt.Sprintf("%s: %v", jobs[idx].path, err)
				}
				results[idx] = fr
			}
		}()
	}
	wg.Wait()
	return results
}

func sqliteReadOnlyDSN(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return formatSQLiteURI(abs), nil
}

func formatSQLiteURI(absPath string) string {
	p := strings.ReplaceAll(filepath.ToSlash(absPath), "\\", "/")
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := url.URL{
		Scheme:   "file",
		Path:     p,
		RawQuery: "mode=ro&_pragma=busy_timeout(2000)&_pragma=query_only(1)",
	}
	return u.String()
}

func loadDB(job fileJob) ([]Record, error) {
	dsn, err := sqliteReadOnlyDSN(job.path)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	hints := loadGenHints(db)

	rows, err := db.Query("SELECT idx, metadata FROM steps WHERE metadata IS NOT NULL ORDER BY idx")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var recs []Record
	for rows.Next() {
		var stepIdx int64
		var md []byte
		if err := rows.Scan(&stepIdx, &md); err != nil {
			continue
		}
		rec, ok := parseStepMetadata(md, job.convID, stepIdx, hints[stepIdx])
		if ok {
			recs = append(recs, rec)
		}
	}
	if err := rows.Err(); err != nil {
		return recs, err
	}
	return recs, nil
}

func loadGenHints(db *sql.DB) map[int64]modelHint {
	rows, err := db.Query("SELECT data FROM gen_metadata WHERE data IS NOT NULL")
	if err != nil {
		return nil
	}
	defer rows.Close()

	hints := make(map[int64]modelHint)
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			continue
		}
		var stepIdxs []int64
		var h modelHint
		_ = proto.Walk(data, func(f proto.Field) bool {
			if f.Wire != proto.WireBytes {
				return true
			}
			switch f.Num {
			case 2:
				_ = proto.WalkPackedVarints(f.Bytes, func(v uint64) bool {
					stepIdxs = append(stepIdxs, int64(v))
					return true
				})
			case 1:
				_ = proto.Walk(f.Bytes, func(sf proto.Field) bool {
					if sf.Wire != proto.WireBytes {
						return true
					}
					switch sf.Num {
					case 19:
						h.id = string(sf.Bytes)
					case 21:
						h.display = string(sf.Bytes)
					}
					return true
				})
			case 3:
				_ = proto.Walk(f.Bytes, func(sf proto.Field) bool {
					if sf.Wire == proto.WireBytes && sf.Num == 28 {
						h.variant = string(sf.Bytes)
					}
					return true
				})
			}
			return true
		})
		if h.best() != "" {
			for _, idx := range stepIdxs {
				hints[idx] = h
			}
		}
	}
	return hints
}

func parseStepMetadata(md []byte, convID string, stepIdx int64, hint modelHint) (Record, bool) {
	var (
		tsSec        int64
		hasUsage     bool
		modelEnum    uint64
		fallbackEnum uint64
		inputTok     int64
		cacheRead    int64
		outputTok    int64
		thinkingTok  int64
		responseTok  int64
		requestID    string
	)

	if err := proto.Walk(md, func(f proto.Field) bool {
		switch f.Num {
		case 1:
			if f.Wire == proto.WireBytes {
				_ = proto.Walk(f.Bytes, func(tf proto.Field) bool {
					if tf.Num == 1 && tf.Wire == proto.WireVarint {
						tsSec = int64(tf.Varint)
						return false
					}
					return true
				})
			}
		case 9:
			if f.Wire == proto.WireBytes {
				hasUsage = true
				_ = proto.Walk(f.Bytes, func(uf proto.Field) bool {
					switch uf.Num {
					case 1:
						if uf.Wire == proto.WireVarint {
							modelEnum = uf.Varint
						}
					case 2:
						if uf.Wire == proto.WireVarint {
							inputTok = int64(uf.Varint)
						}
					case 3:
						if uf.Wire == proto.WireVarint {
							outputTok = int64(uf.Varint)
						}
					case 5:
						if uf.Wire == proto.WireVarint {
							cacheRead = int64(uf.Varint)
						}
					case 9:
						if uf.Wire == proto.WireVarint {
							thinkingTok = int64(uf.Varint)
						}
					case 10:
						if uf.Wire == proto.WireVarint {
							responseTok = int64(uf.Varint)
						}
					case 11:
						if uf.Wire == proto.WireBytes {
							requestID = string(uf.Bytes)
						}
					}
					return true
				})
			}
		case 11:
			if f.Wire == proto.WireVarint {
				fallbackEnum = f.Varint
			}
		}
		return true
	}); err != nil {
		return Record{}, false
	}

	if !hasUsage {
		return Record{}, false
	}
	if modelEnum == 0 {
		modelEnum = fallbackEnum
	}
	model := resolveModelName(modelEnum, hint)

	var ts time.Time
	if tsSec > 0 {
		ts = time.Unix(tsSec, 0).UTC()
	}

	return Record{
		Timestamp:      ts,
		ConversationID: convID,
		StepIndex:      stepIdx,
		Model:          model,
		InputTokens:    inputTok,
		CacheRead:      cacheRead,
		OutputTokens:   outputTok,
		ThinkingTokens: thinkingTok,
		ResponseTokens: responseTok,
		RequestID:      requestID,
		Source:         "db",
	}, true
}

func resolveModelName(enum uint64, hint modelHint) string {
	if name, ok := enumToModel[enum]; ok {
		return name
	}
	if best := hint.best(); best != "" {
		return best
	}
	return fmt.Sprintf("unknown-enum-%d", enum)
}

type transcriptLine struct {
	StepIndex       int64  `json:"step_index"`
	CreatedAt       string `json:"created_at"`
	Model           string `json:"model"`
	InputTokens     *int64 `json:"input_tokens"`
	CacheReadTokens int64  `json:"cache_read_tokens"`
	OutputTokens    int64  `json:"output_tokens"`
}

var inputTokensMarker = []byte(`"input_tokens"`)

func loadTranscript(job fileJob) ([]Record, error) {
	f, err := os.Open(job.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	reader := bufio.NewReaderSize(f, 256*1024)
	var recs []Record

	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 && bytes.Contains(line, inputTokensMarker) {
			var tl transcriptLine
			if json.Unmarshal(bytes.TrimSpace(line), &tl) == nil && tl.InputTokens != nil {
				var ts time.Time
				if tl.CreatedAt != "" {
					if parsed, perr := time.Parse(time.RFC3339Nano, tl.CreatedAt); perr == nil {
						ts = parsed.UTC()
					}
				}
				model := strings.TrimSpace(tl.Model)
				if model == "" {
					model = "unknown"
				}
				recs = append(recs, Record{
					Timestamp:      ts,
					ConversationID: job.convID,
					StepIndex:      tl.StepIndex,
					Model:          model,
					InputTokens:    *tl.InputTokens,
					CacheRead:      tl.CacheReadTokens,
					OutputTokens:   tl.OutputTokens,
					Source:         "transcript",
				})
			}
		}
		if err != nil {
			if err == io.EOF {
				break
			}
			return recs, err
		}
	}
	return recs, nil
}
