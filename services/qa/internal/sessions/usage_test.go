package sessions

import (
	"encoding/json"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config"
)

func writeSessionDir(t *testing.T, lines ...string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "s.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func sessionHeader(ts string) string {
	return `{"type":"session","version":3,"id":"u1","timestamp":"` + ts + `"}`
}

func roleLine(role, ts, usage string) string {
	return `{"type":"message","id":"m","timestamp":"` + ts + `","message":{"role":"` + role + `","usage":` + usage + `}}`
}

func parseUsage(t *testing.T, lines ...string) *Usage {
	t.Helper()
	f, err := ParseFile(filepath.Join(writeSessionDir(t, lines...), "s.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return f.Usage
}

func wantUsage(t *testing.T, got *Usage, input, cacheRead, cacheWrite int64) {
	t.Helper()
	if got == nil {
		t.Fatalf("usage = nil, want %d/%d/%d", input, cacheRead, cacheWrite)
	}
	ratio := float64(cacheRead) / float64(input+cacheRead+cacheWrite)
	if got.InputTokens != input || got.CacheReadTokens != cacheRead || got.CacheWriteTokens != cacheWrite || math.Abs(got.CacheHitRatio-ratio) > 1e-12 {
		t.Fatalf("usage = %+v, want input %d cacheRead %d cacheWrite %d ratio %v", got, input, cacheRead, cacheWrite, ratio)
	}
}

func TestParseFileSumsUsageOfOwnAssistantMessages(t *testing.T) {
	for _, tc := range []struct {
		file                         string
		input, cacheRead, cacheWrite int64
	}{
		{"testdata/prewarm.jsonl", 8, 8127, 5234},
		{"fixtures/parent/prewarm.jsonl", 7080, 16403, 0},
		{"testdata/lookup.jsonl", 6, 15240, 1893},
		{"fixtures/parent/fork.jsonl", 418, 7208, 0},
	} {
		f, err := ParseFile(tc.file)
		if err != nil {
			t.Fatal(err)
		}
		t.Run(tc.file, func(t *testing.T) { wantUsage(t, f.Usage, tc.input, tc.cacheRead, tc.cacheWrite) })
	}
}

func TestParseFileUsageBoundaries(t *testing.T) {
	got := parseUsage(t,
		sessionHeader("2026-11-07T10:00:00.000Z"),
		roleLine("assistant", "2026-11-07T09:59:59.999Z", `{"input":1000,"output":1,"cacheRead":1000,"cacheWrite":1000}`),
		roleLine("assistant", "2026-11-07T10:00:00.000Z", `{"input":100,"output":9,"cacheRead":300,"cacheWrite":100,"totalTokens":509,"cost":{"input":0.1,"total":0.2}}`),
		roleLine("toolResult", "2026-11-07T10:00:01.000Z", `{"input":7777,"cacheRead":7777,"cacheWrite":7777}`),
		roleLine("user", "2026-11-07T10:00:02.000Z", `{"input":7777,"cacheRead":7777,"cacheWrite":7777}`),
		roleLine("assistant", "2026-11-07T10:00:03.000Z", `null`),
		`{"type":"message","id":"m","timestamp":"2026-11-07T10:00:04.000Z","message":{"role":"assistant"}}`,
		roleLine("assistant", "2026-11-07T10:00:05.000Z", `{"input":10,"cacheRead":20,"cacheWrite":30}`),
	)
	wantUsage(t, got, 110, 320, 130)
}

func TestParseFileUsageOmittedWhenAllCountsAreZero(t *testing.T) {
	got := parseUsage(t,
		sessionHeader("2026-11-07T10:00:00.000Z"),
		roleLine("assistant", "2026-11-07T10:00:01.000Z", `{"input":0,"output":50,"cacheRead":0,"cacheWrite":0}`),
		roleLine("assistant", "2026-11-07T10:00:02.000Z", `{"output":50}`),
		roleLine("assistant", "2026-11-07T09:00:00.000Z", `{"input":5,"cacheRead":5,"cacheWrite":5}`),
	)
	if got != nil {
		t.Fatalf("usage = %+v, want nil", got)
	}
}

func TestParseFileUsageRatio(t *testing.T) {
	for _, tc := range []struct {
		name, usage string
		ratio       float64
	}{
		{"mixed", `{"input":100,"cacheRead":300,"cacheWrite":100}`, 0.6},
		{"no cache read", `{"input":10,"cacheWrite":5}`, 0},
		{"all cached", `{"cacheRead":42}`, 1},
		{"negative counts count as zero", `{"input":-5,"cacheRead":5,"cacheWrite":-1}`, 1},
	} {
		got := parseUsage(t, sessionHeader("2026-11-07T10:00:00.000Z"), roleLine("assistant", "2026-11-07T10:00:01.000Z", tc.usage))
		if got == nil || math.Abs(got.CacheHitRatio-tc.ratio) > 1e-12 {
			t.Errorf("%s: usage = %+v, want ratio %v", tc.name, got, tc.ratio)
		}
	}
	if got := parseUsage(t, sessionHeader("2026-11-07T10:00:00.000Z"), roleLine("assistant", "2026-11-07T10:00:01.000Z", `{"input":-5,"cacheRead":-3}`)); got != nil {
		t.Errorf("only negative counts: usage = %+v, want nil", got)
	}
}

func TestSummaryUsageJSONShape(t *testing.T) {
	r := NewRegistry(config.LaunchLink{}, Runners{})
	dir, err := filepath.Abs("fixtures/parent")
	if err != nil {
		t.Fatal(err)
	}
	list, err := r.List(dir, nil, 10)
	if err != nil || len(list) != 2 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	fork, prewarm := list[0], list[1]
	if fork.Parent == nil || *fork.Parent != prewarm.ID {
		t.Fatalf("rows out of order: fork %+v prewarm %+v", fork, prewarm)
	}
	row := func(s Summary) map[string]json.RawMessage {
		b, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	var usage map[string]float64
	if err := json.Unmarshal(row(fork)["usage"], &usage); err != nil {
		t.Fatal(err)
	}
	if got, want := slices.Sorted(maps.Keys(usage)), []string{"cacheHitRatio", "cacheReadTokens", "cacheWriteTokens", "inputTokens"}; !slices.Equal(got, want) {
		t.Fatalf("usage keys = %v, want %v", got, want)
	}
	if usage["inputTokens"] != 418 || usage["cacheReadTokens"] != 7208 || usage["cacheWriteTokens"] != 0 || math.Abs(usage["cacheHitRatio"]-7208.0/7626.0) > 1e-12 {
		t.Fatalf("fork usage = %v", usage)
	}
	if err := json.Unmarshal(row(prewarm)["usage"], &usage); err != nil || usage["inputTokens"] != 7080 || usage["cacheReadTokens"] != 16403 {
		t.Fatalf("prewarm usage = %v, %v", usage, err)
	}

	dir = writeSessionDir(t,
		sessionHeader("2026-11-07T10:00:00.000Z"),
		roleLine("assistant", "2026-11-07T10:00:01.000Z", `{"input":100,"cacheRead":300,"cacheWrite":100}`),
	)
	list, err = r.List(dir, nil, 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	b, err := json.Marshal(list[0].Usage)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"inputTokens":100,"cacheReadTokens":300,"cacheWriteTokens":100,"cacheHitRatio":0.6}`; string(b) != want {
		t.Fatalf("usage JSON = %s, want %s", b, want)
	}
}

func TestSummaryOmitsUsageWithoutTokens(t *testing.T) {
	dir := writeSessionDir(t,
		sessionHeader("2026-11-07T10:00:00.000Z"),
		roleLine("assistant", "2026-11-07T10:00:01.000Z", `{"output":50}`),
	)
	list, err := NewRegistry(config.LaunchLink{}, Runners{}).List(dir, nil, 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	b, err := json.Marshal(list[0])
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["usage"]; ok {
		t.Fatalf("row carries usage: %s", b)
	}
}

func TestParseFileCountsReadBytesAndLastContextTokens(t *testing.T) {
	prewarm, err := ParseFile("testdata/prewarm.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if prewarm.ReadBytes <= 0 || prewarm.LastContextTokens != 5236 {
		t.Fatalf("testdata/prewarm.jsonl ReadBytes=%d LastContextTokens=%d, want >0 and 5236", prewarm.ReadBytes, prewarm.LastContextTokens)
	}
	lookup, err := ParseFile("testdata/lookup.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if lookup.ReadBytes <= 0 || lookup.LastContextTokens != 8925 {
		t.Fatalf("testdata/lookup.jsonl ReadBytes=%d LastContextTokens=%d, want >0 and 8925", lookup.ReadBytes, lookup.LastContextTokens)
	}

	dir := writeSessionDir(t,
		sessionHeader("2026-11-07T10:00:00.000Z"),
		`{"type":"message","id":"old","timestamp":"2026-11-07T09:59:59.000Z","message":{"role":"toolResult","toolName":"read","isError":false,"content":[{"type":"text","text":"inherited-from-prewarm"}]}}`,
		`{"type":"message","id":"r1","timestamp":"2026-11-07T10:00:01.000Z","message":{"role":"toolResult","toolName":"read","isError":false,"content":[{"type":"text","text":"12345"},{"type":"image","text":"ignored"}]}}`,
		`{"type":"message","id":"r2","timestamp":"2026-11-07T10:00:02.000Z","message":{"role":"toolResult","toolName":"read","isError":true,"content":[{"type":"text","text":"error-output-not-counted"}]}}`,
		`{"type":"message","id":"g1","timestamp":"2026-11-07T10:00:03.000Z","message":{"role":"toolResult","toolName":"grep","isError":false,"content":[{"type":"text","text":"grep-not-counted"}]}}`,
		`{"type":"message","id":"r3","timestamp":"2026-11-07T10:00:04.000Z","message":{"role":"toolResult","toolName":"read","isError":false,"content":[{"type":"text","text":"67890abc"}]}}`,
		roleLine("assistant", "2026-11-07T10:00:05.000Z", `{"input":100,"cacheRead":900,"cacheWrite":200}`),
		roleLine("assistant", "2026-11-07T10:00:06.000Z", `{"input":50,"cacheRead":1400,"cacheWrite":50}`),
	)
	got, err := ParseFile(filepath.Join(dir, "s.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if got.ReadBytes != int64(len("12345")+len("67890abc")) {
		t.Fatalf("ReadBytes = %d, want %d", got.ReadBytes, len("12345")+len("67890abc"))
	}
	if got.LastContextTokens != 1500 {
		t.Fatalf("LastContextTokens = %d, want 1500", got.LastContextTokens)
	}
}
