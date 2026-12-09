package sessions

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/mouriya-s-lab/meerkat/services/council/internal/config"
)

func header(id, at string) string {
	return fmt.Sprintf(`{"type":"session","version":3,"id":%q,"timestamp":%q,"cwd":"/x"}`+"\n", id, at)
}

func assistantUsage(at string, input, output, cacheRead, cacheWrite int) string {
	return fmt.Sprintf(`{"type":"message","id":"m","timestamp":%q,"message":{"role":"assistant","content":[],"usage":{"input":%d,"output":%d,"cacheRead":%d,"cacheWrite":%d,"totalTokens":%d,"cost":{"total":0.001}}}}`+"\n",
		at, input, output, cacheRead, cacheWrite, input+output+cacheRead+cacheWrite)
}

func listRows(t *testing.T, files map[string]string) map[string]Summary {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	list, err := NewRegistry(Runners{}).List(dir, config.Goals{}, 100)
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]Summary{}
	for _, s := range list {
		rows[s.ID] = s
	}
	return rows
}

func TestUsageSumsAssistantMessages(t *testing.T) {
	body := header("s-sum", "2026-11-08T10:00:00.000Z") +
		assistantUsage("2026-11-08T10:00:03.000Z", 4, 279, 0, 3809) +
		`{"type":"message","id":"t","timestamp":"2026-11-08T10:00:04.000Z","message":{"role":"toolResult","toolName":"read","isError":false}}` + "\n" +
		assistantUsage("2026-11-08T10:00:05.000Z", 2, 284, 3809, 509) +
		assistantUsage("2026-11-08T10:00:09.000Z", 2, 563, 4318, 916)

	u := listRows(t, map[string]string{"s-sum.jsonl": body})["s-sum"].Usage
	want := Usage{InputTokens: 8, CacheReadTokens: 8127, CacheWriteTokens: 5234, CacheHitRatio: 8127.0 / 13369.0}
	if u == nil || *u != want {
		t.Fatalf("usage = %+v, want %+v", u, want)
	}
}

func TestUsageExcludesForkCopiedHistory(t *testing.T) {
	body := header("s-fork-usage", "2026-11-08T11:00:00.000Z") +
		assistantUsage("2026-11-08T10:00:01.000Z", 500, 90, 100000, 70000) +
		assistantUsage("2026-11-08T10:59:59.999Z", 400, 80, 200000, 60000) +
		assistantUsage("2026-11-08T11:00:00.000Z", 1, 10, 6, 1) +
		assistantUsage("2026-11-08T11:00:02.000Z", 2, 20, 9, 3)
	forkOnlyCopied := header("s-copied-only", "2026-11-08T12:00:00.000Z") +
		assistantUsage("2026-11-08T10:00:01.000Z", 500, 90, 100000, 70000)

	rows := listRows(t, map[string]string{"fork.jsonl": body, "copied.jsonl": forkOnlyCopied})
	want := Usage{InputTokens: 3, CacheReadTokens: 15, CacheWriteTokens: 4, CacheHitRatio: 15.0 / 22.0}
	if u := rows["s-fork-usage"].Usage; u == nil || *u != want {
		t.Errorf("fork usage = %+v, want %+v", u, want)
	}
	if u := rows["s-copied-only"].Usage; u != nil {
		t.Errorf("fork with only copied history has usage %+v", u)
	}
}

func TestUsageOmittedWithoutInputOrCacheTokens(t *testing.T) {
	rows := listRows(t, map[string]string{
		"none.jsonl":    header("s-none", "2026-11-08T10:00:00.000Z"),
		"nousage.jsonl": header("s-nousage", "2026-11-08T10:01:00.000Z") + `{"type":"message","id":"m","timestamp":"2026-11-08T10:01:01.000Z","message":{"role":"assistant","content":[],"errorMessage":"429 rate limited"}}` + "\n",
		"zero.jsonl":    header("s-zero", "2026-11-08T10:02:00.000Z") + assistantUsage("2026-11-08T10:02:01.000Z", 0, 0, 0, 0),
		"outonly.jsonl": header("s-outonly", "2026-11-08T10:03:00.000Z") + assistantUsage("2026-11-08T10:03:01.000Z", 0, 812, 0, 0),
		"partial.jsonl": header("s-partial", "2026-11-08T10:04:00.000Z") + `{"type":"message","id":"m","timestamp":"2026-11-08T10:04:01.000Z","message":{"role":"assistant","content":[],"usage":{"output":7}}}` + "\n",
	})
	for _, id := range []string{"s-none", "s-nousage", "s-zero", "s-outonly", "s-partial"} {
		row, ok := rows[id]
		if !ok {
			t.Fatalf("no row for %s: %v", id, slices.Sorted(maps.Keys(rows)))
		}
		if row.Usage != nil {
			t.Errorf("%s usage = %+v, want omitted", id, row.Usage)
		}
	}
}

func TestUsageCacheHitRatio(t *testing.T) {
	cases := []struct {
		name               string
		input, read, write int
		wantRatio          float64
	}{
		{"three quarters", 1, 3, 0, 0.75},
		{"all from cache", 0, 40, 0, 1},
		{"no cache read", 5, 0, 5, 0},
		{"write only", 0, 0, 12, 0},
		{"all three", 10, 60, 30, 0.6},
	}
	files := map[string]string{}
	for i, c := range cases {
		files[fmt.Sprintf("%d.jsonl", i)] = header(fmt.Sprintf("s-ratio-%d", i), "2026-11-08T10:00:00.000Z") +
			assistantUsage("2026-11-08T10:00:01.000Z", c.input, 1, c.read, c.write)
	}
	rows := listRows(t, files)
	for i, c := range cases {
		u := rows[fmt.Sprintf("s-ratio-%d", i)].Usage
		if u == nil {
			t.Errorf("%s: usage omitted", c.name)
			continue
		}
		want := Usage{InputTokens: int64(c.input), CacheReadTokens: int64(c.read), CacheWriteTokens: int64(c.write), CacheHitRatio: c.wantRatio}
		if *u != want {
			t.Errorf("%s: usage = %+v, want %+v", c.name, *u, want)
		}
	}
}

func TestSummaryJSONShapeWithAndWithoutUsage(t *testing.T) {
	rows := listRows(t, map[string]string{
		"with.jsonl":    header("s-with", "2026-11-08T10:00:00.000Z") + assistantUsage("2026-11-08T10:00:01.000Z", 2, 5, 6, 2),
		"without.jsonl": header("s-without", "2026-11-08T10:05:00.000Z") + assistantUsage("2026-11-08T10:05:01.000Z", 0, 5, 0, 0),
	})
	decode := func(id string) map[string]json.RawMessage {
		t.Helper()
		b, err := json.Marshal(rows[id])
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}

	with := decode("s-with")
	raw, ok := with["usage"]
	if !ok {
		t.Fatalf("row with usage has no usage key: %v", slices.Sorted(maps.Keys(with)))
	}
	if string(raw) != `{"inputTokens":2,"cacheReadTokens":6,"cacheWriteTokens":2,"cacheHitRatio":0.6}` {
		t.Errorf("usage = %s", raw)
	}
	for _, k := range []string{"id", "kind", "label", "model", "startedAt", "endedAt", "state", "error", "ref", "parent"} {
		if _, ok := with[k]; !ok {
			t.Errorf("row with usage lost key %q", k)
		}
	}

	without := decode("s-without")
	if _, ok := without["usage"]; ok {
		t.Errorf("row without usage has usage key: %s", without["usage"])
	}
	wantKeys := []string{"endedAt", "error", "id", "kind", "label", "model", "parent", "ref", "startedAt", "state"}
	if got := slices.Sorted(maps.Keys(without)); !slices.Equal(got, wantKeys) {
		t.Errorf("row without usage keys = %v, want %v", got, wantKeys)
	}
}

func TestUsageOfOrphanFailureRecordIsOmitted(t *testing.T) {
	dir := t.TempDir()
	started := time.Date(2026, 11, 8, 10, 0, 0, 0, time.UTC)
	if err := RecordFailure(filepath.Join(dir, "3", "voted.jsonl"), failureRecord{
		Reason: "context canceled", At: started.Add(time.Second), ID: "s-orphan-usage", Kind: config.KindVote, StartedAt: started,
	}); err != nil {
		t.Fatal(err)
	}
	list, err := NewRegistry(Runners{}).List(dir, config.Goals{}, 10)
	if err != nil || len(list) != 1 || list[0].ID != "s-orphan-usage" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if list[0].Usage != nil {
		t.Errorf("orphan usage = %+v, want omitted", list[0].Usage)
	}
}
