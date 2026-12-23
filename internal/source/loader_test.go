package source

import (
	"database/sql"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/jerrita/agy-usage/internal/proto"
)

func pbTag(dst []byte, num uint64, wire int) []byte {
	return binary.AppendUvarint(dst, (num<<3)|uint64(wire))
}

func pbVarint(dst []byte, num uint64, v uint64) []byte {
	dst = pbTag(dst, num, proto.WireVarint)
	return binary.AppendUvarint(dst, v)
}

func pbBytes(dst []byte, num uint64, b []byte) []byte {
	dst = pbTag(dst, num, proto.WireBytes)
	dst = binary.AppendUvarint(dst, uint64(len(b)))
	return append(dst, b...)
}

func buildStepMetadata(tsSec int64, enum uint64, inTok, cacheTok, outTok uint64, reqID string) []byte {
	tsMsg := pbVarint(nil, 1, uint64(tsSec))
	usage := pbVarint(nil, 1, enum)
	usage = pbVarint(usage, 2, inTok)
	usage = pbVarint(usage, 3, outTok)
	if cacheTok > 0 {
		usage = pbVarint(usage, 5, cacheTok)
	}
	if reqID != "" {
		usage = pbBytes(usage, 11, []byte(reqID))
	}
	md := pbBytes(nil, 1, tsMsg)
	md = pbBytes(md, 9, usage)
	return md
}

func buildGenMetadata(stepIdxs []uint64, id, display, variant string) []byte {
	var packed []byte
	for _, s := range stepIdxs {
		packed = binary.AppendUvarint(packed, s)
	}
	var f1 []byte
	if id != "" {
		f1 = pbBytes(f1, 19, []byte(id))
	}
	if display != "" {
		f1 = pbBytes(f1, 21, []byte(display))
	}
	var f3 []byte
	if variant != "" {
		f3 = pbBytes(f3, 28, []byte(variant))
	}
	var out []byte
	out = pbBytes(out, 2, packed)
	if len(f1) > 0 {
		out = pbBytes(out, 1, f1)
	}
	if len(f3) > 0 {
		out = pbBytes(out, 3, f3)
	}
	return out
}

func createTestDB(t *testing.T, path string, genRows [][]byte, stepRows []struct {
	idx int
	md  []byte
}) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if _, err := db.Exec(`
		CREATE TABLE steps (idx INTEGER PRIMARY KEY, step_type INTEGER, metadata BLOB);
		CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB);
	`); err != nil {
		t.Fatal(err)
	}
	for i, g := range genRows {
		if _, err := db.Exec("INSERT INTO gen_metadata (idx, data) VALUES (?, ?)", i, g); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range stepRows {
		if _, err := db.Exec("INSERT INTO steps (idx, step_type, metadata) VALUES (?, 15, ?)", s.idx, s.md); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLoadDedupAndLongTranscript(t *testing.T) {
	root1 := t.TempDir()
	root2 := t.TempDir()

	// DB in root1: known enum + unknown enum resolved via gen_metadata + duplicate request_id
	gen := buildGenMetadata([]uint64{2}, "gemini-future-x", "Gemini Future X", "gemini-future-x-high")
	createTestDB(t, filepath.Join(root1, "conversations", "conv-a.db"), [][]byte{gen}, []struct {
		idx int
		md  []byte
	}{
		{idx: 1, md: buildStepMetadata(1798014917, 1532, 1000, 500, 200, "req-1")},
		{idx: 2, md: buildStepMetadata(1798014920, 9999, 300, 0, 100, "req-2")},
	})

	// Forked DB in root2 repeating req-1
	createTestDB(t, filepath.Join(root2, "conversations", "conv-b.db"), nil, []struct {
		idx int
		md  []byte
	}{
		{idx: 1, md: buildStepMetadata(1798014917, 1532, 1000, 500, 200, "req-1")},
	})

	// Transcript for conv-a with:
	// 1) step 1 duplicate of DB (should be skipped)
	// 2) step 1 rewritten turn with a huge >128KB content field (must NOT be skipped!)
	trPath := filepath.Join(root1, "brain", "conv-a", ".system_generated", "logs", "transcript.jsonl")
	if err := os.MkdirAll(filepath.Dir(trPath), 0o755); err != nil {
		t.Fatal(err)
	}
	huge := strings.Repeat("x", 130*1024)
	trContent := strings.Join([]string{
		`{"step_index":1,"created_at":"2026-12-23T08:35:17Z","model":"gemini-4-neon-high","input_tokens":1000,"cache_read_tokens":500,"output_tokens":200}`,
		`{"step_index":1,"created_at":"2026-12-23T08:36:00Z","model":"gemini-4-neon-high","input_tokens":1234,"cache_read_tokens":0,"output_tokens":56,"content":"` + huge + `"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(trPath, []byte(trContent), 0o644); err != nil {
		t.Fatal(err)
	}

	recs, stats, err := Load([]string{root1, root2})
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if len(stats.Warnings) > 0 {
		t.Fatalf("unexpected warnings: %v", stats.Warnings)
	}
	if len(recs) != 3 {
		t.Fatalf("expected 3 deduplicated records, got %d (stats=%+v)", len(recs), stats)
	}
	if stats.FromDB != 2 || stats.FromTrans != 1 || stats.Deduplicated != 2 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	if recs[0].Model != "gemini-4-neon-high" || recs[1].Model != "gemini-future-x-high" {
		t.Fatalf("unexpected models: %q, %q", recs[0].Model, recs[1].Model)
	}
	if recs[2].InputTokens != 1234 || recs[2].Source != "transcript" {
		t.Fatalf("expected rewritten long transcript record, got %+v", recs[2])
	}
}

func TestFormatSQLiteURI(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{
			in:   "/home/user/a.db",
			want: "file:///home/user/a.db?mode=ro&_pragma=busy_timeout(2000)&_pragma=query_only(1)",
		},
		{
			in:   "/home/user/my dir/a.db",
			want: "file:///home/user/my%20dir/a.db?mode=ro&_pragma=busy_timeout(2000)&_pragma=query_only(1)",
		},
		{
			in:   `C:\Users\user\my dir\a.db`,
			want: "file:///C:/Users/user/my%20dir/a.db?mode=ro&_pragma=busy_timeout(2000)&_pragma=query_only(1)",
		},
	}
	for _, tc := range cases {
		if got := formatSQLiteURI(tc.in); got != tc.want {
			t.Errorf("formatSQLiteURI(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
