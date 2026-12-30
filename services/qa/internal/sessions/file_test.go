package sessions

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config"
)

func TestParsePrewarmFile(t *testing.T) {
	f, err := ParseFile("testdata/prewarm.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if f.ID != "01a1b2c3-ebac-7278-9d2c-cc847f67771e" || f.ParentSession != "" {
		t.Fatalf("header = %q parent %q", f.ID, f.ParentSession)
	}
	if want := time.Date(2026, 11, 6, 21, 29, 6, 732e6, time.UTC); !f.StartedAt.Equal(want) {
		t.Fatalf("startedAt = %v", f.StartedAt)
	}
	ready, ok := f.ToolOK["meerkat_prewarm_ready"]
	if !ok || ready.Before(f.StartedAt) || f.LastAt.Before(ready) {
		t.Fatalf("meerkat_prewarm_ready = %v %v (last %v)", ready, ok, f.LastAt)
	}
	m := f.Meta
	if m == nil || m.Kind != KindPrewarm || m.Fingerprint == nil || m.Fingerprint.Commit == "" ||
		m.Fingerprint.Tools != "read,grep,glob,find,meerkat_prewarm_ready,meerkat_return_facts" || len(m.Fingerprint.PromptSha256) != 64 {
		t.Fatalf("meta = %+v", m)
	}
}

func TestParseForkFile(t *testing.T) {
	f, err := ParseFile("testdata/lookup.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if f.ParentSession != "01a1b2c3-ebdd-7074-8ab9-ed037cac3607" {
		t.Fatalf("parent = %q", f.ParentSession)
	}
	if f.Meta == nil || f.Meta.Kind != KindLookup || f.Meta.Seat != "ClaudeHigh" || f.Meta.Ref == "" {
		t.Fatalf("meta = %+v", f.Meta)
	}
	if _, ok := f.ToolOK["meerkat_return_facts"]; !ok {
		t.Fatal("meerkat_return_facts result missing")
	}
	if _, ok := f.ToolOK["meerkat_prewarm_ready"]; ok {
		t.Fatal("copied meerkat_prewarm_ready result counted")
	}
}

func TestListDerivesState(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("testdata")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(FailurePath(filepath.Join(dir, "prewarm.jsonl")), []byte(`{"reason":"omp exited"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	timedOut := filepath.Join(dir, "timedout.jsonl")
	if err := os.WriteFile(timedOut, []byte(
		`{"type":"session","version":3,"id":"t-1","timestamp":"2026-11-06T20:00:00.000Z","cwd":"/c"}`+"\n"+
			`{"type":"custom","customType":"meerkat-meta","data":{"kind":"lookup","ref":"o/a#1","prewarm":"p","model":"m"},"id":"x","timestamp":"2026-11-06T20:00:01.000Z"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	killedAt := time.Date(2026, 11, 6, 20, 0, 20, 5e6, time.UTC)
	if err := writeFailure(timedOut, failureRecord{Reason: "session timeout after 20s", At: killedAt}); err != nil {
		t.Fatal(err)
	}
	completions := map[Kind][]string{KindPrewarm: {"meerkat_prewarm_ready"}, KindLookup: {"meerkat_return_facts"}}
	list, err := NewRegistry(config.LaunchLink{}, Runners{}).List(dir, completions, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 {
		t.Fatalf("list = %+v", list)
	}
	lastAt := func(name string) time.Time {
		f, err := ParseFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return f.LastAt
	}
	lookup, prewarm, failed := list[0], list[1], list[2]
	if lookup.Kind != KindLookup || lookup.State != "done" || lookup.Ref == nil || lookup.Label != "lookup "+*lookup.Ref ||
		lookup.EndedAt == nil || !lookup.EndedAt.Equal(lastAt("lookup.jsonl")) {
		t.Fatalf("lookup = %+v", lookup)
	}
	if prewarm.Kind != KindPrewarm || prewarm.State != "done" || prewarm.Ref != nil || prewarm.Error != nil ||
		prewarm.EndedAt == nil || !prewarm.EndedAt.Equal(lastAt("prewarm.jsonl")) {
		t.Fatalf("prewarm = %+v", prewarm)
	}
	if failed.Kind != KindLookup || failed.State != "failed" || failed.Error == nil || *failed.Error != "session timeout after 20s" ||
		failed.EndedAt == nil || !failed.EndedAt.Equal(killedAt) {
		t.Fatalf("timed-out lookup = %+v", failed)
	}
	if b, err := os.ReadFile(FailurePath(timedOut)); err != nil || string(b) != `{"reason":"session timeout after 20s","at":"2026-11-06T20:00:20.005Z"}` {
		t.Fatalf("failure record = %s, %v", b, err)
	}

	limited, err := NewRegistry(config.LaunchLink{}, Runners{}).List(dir, completions, 1)
	if err != nil || len(limited) != 1 || limited[0].ID != lookup.ID {
		t.Fatalf("limited = %+v %v", limited, err)
	}

	path, ok, err := FindFile(dir, lookup.ID)
	if err != nil || !ok || filepath.Base(path) != "lookup.jsonl" {
		t.Fatalf("FindFile = %q %v %v", path, ok, err)
	}
}

func TestListParent(t *testing.T) {
	dir, err := filepath.Abs("fixtures/parent")
	if err != nil {
		t.Fatal(err)
	}
	list, err := NewRegistry(config.LaunchLink{}, Runners{}).List(dir, map[Kind][]string{KindPrewarm: {"meerkat_prewarm_ready"}, KindLookup: {"meerkat_return_facts"}}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("list = %+v", list)
	}
	fork, prewarm := list[0], list[1]
	if prewarm.Kind != KindPrewarm || prewarm.Parent != nil {
		t.Fatalf("prewarm = %+v", prewarm)
	}
	if fork.Kind != KindLookup || fork.Parent == nil || *fork.Parent != prewarm.ID {
		t.Fatalf("fork = %+v, want parent %q", fork, prewarm.ID)
	}
}

func TestListOrphanFailure(t *testing.T) {
	dir := t.TempDir()
	killedAt := time.Date(2026, 11, 7, 14, 0, 20, 0, time.UTC)
	launchedAt := time.Date(2026, 11, 7, 14, 0, 0, 0, time.UTC)
	sessionFile := filepath.Join(dir, "prewarms", "a", "r", "s.jsonl")
	if err := os.MkdirAll(filepath.Dir(sessionFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeFailure(sessionFile, failureRecord{
		Reason: "session timeout after 20s", At: killedAt,
		ID: "orphan-1", Kind: KindPrewarm, Prewarm: "a/r", Model: "m", StartedAt: launchedAt,
	}); err != nil {
		t.Fatal(err)
	}
	completions := map[Kind][]string{KindPrewarm: {"meerkat_prewarm_ready"}}
	list, err := NewRegistry(config.LaunchLink{}, Runners{}).List(dir, completions, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("list = %+v", list)
	}
	row := list[0]
	if row.ID != "orphan-1" || row.Kind != KindPrewarm || row.Model != "m" || row.Label != "prewarm a/r" ||
		row.State != "failed" || row.Parent != nil || row.Ref != nil {
		t.Fatalf("orphan = %+v", row)
	}
	if row.Error == nil || *row.Error != "session timeout after 20s" {
		t.Fatalf("orphan error = %+v", row.Error)
	}
	if row.StartedAt.IsZero() || !row.StartedAt.Equal(launchedAt) ||
		row.EndedAt == nil || !row.EndedAt.Equal(killedAt) || !row.EndedAt.After(row.StartedAt) {
		t.Fatalf("orphan times = %+v", row)
	}
	if _, ok, err := FindFile(dir, "orphan-1"); err != nil || ok {
		t.Fatalf("FindFile orphan = %v %v", ok, err)
	}
}

func TestListOrphanSupersededByFile(t *testing.T) {
	dir := t.TempDir()
	killedAt := time.Date(2026, 11, 7, 14, 0, 20, 0, time.UTC)
	launchedAt := time.Date(2026, 11, 7, 14, 0, 0, 0, time.UTC)
	sessionFile := filepath.Join(dir, "timedout.jsonl")
	if err := os.WriteFile(sessionFile, []byte(
		`{"type":"session","version":3,"id":"t-1","timestamp":"2026-11-06T20:00:00.000Z","cwd":"/c"}`+"\n"+
			`{"type":"custom","customType":"meerkat-meta","data":{"kind":"lookup","ref":"o/a#1","prewarm":"p","model":"m"},"id":"x","timestamp":"2026-11-06T20:00:01.000Z"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeFailure(sessionFile, failureRecord{
		Reason: "session timeout after 20s", At: killedAt,
		ID: "t-1", Kind: KindLookup, Prewarm: "p", Ref: "o/a#1", Model: "m", StartedAt: launchedAt,
	}); err != nil {
		t.Fatal(err)
	}
	completions := map[Kind][]string{KindLookup: {"meerkat_return_facts"}}
	cands, err := Newest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 1 {
		t.Fatalf("candidates = %+v", cands)
	}
	list, err := NewRegistry(config.LaunchLink{}, Runners{}).List(dir, completions, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != "t-1" || list[0].State != "failed" {
		t.Fatalf("list = %+v", list)
	}
	if list[0].StartedAt.IsZero() || !list[0].StartedAt.Equal(time.Date(2026, 11, 6, 20, 0, 0, 0, time.UTC)) {
		t.Fatalf("file start wins = %+v", list[0])
	}
	if list[0].EndedAt == nil || !list[0].EndedAt.Equal(killedAt) {
		t.Fatalf("failure end wins = %+v", list[0])
	}
	path, ok, err := FindFile(dir, "t-1")
	if err != nil || !ok || path != sessionFile {
		t.Fatalf("FindFile = %q %v %v", path, ok, err)
	}
}

func TestParseFileBackfillsMetaFromTheRecord(t *testing.T) {
	dir := t.TempDir()
	sessionFile := filepath.Join(dir, "s.jsonl")
	if err := os.WriteFile(sessionFile, []byte(
		`{"type":"session","version":3,"id":"s-1","timestamp":"2026-11-07T14:00:00.000Z","cwd":"/c"}`+"\n"+
			`{"type":"message","id":"a","timestamp":"2026-11-07T14:00:05.000Z","message":{"role":"assistant","errorMessage":"overloaded"}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeFailure(sessionFile, failureRecord{
		Reason: "omp exited", At: time.Date(2026, 11, 7, 14, 0, 9, 0, time.UTC),
		ID: "s-1", Kind: KindQuestion, Prewarm: "a/r", Ref: "o/c#4", Question: 901, Tier: config.TierSimple, Model: "m",
		StartedAt: time.Date(2026, 11, 7, 13, 59, 59, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	f, err := ParseFile(sessionFile)
	if err != nil {
		t.Fatal(err)
	}
	if m := f.Meta; m == nil || m.Kind != KindQuestion || m.Prewarm != "a/r" || m.Ref != "o/c#4" || m.Question != 901 || m.Model != "m" {
		t.Fatalf("meta = %+v, want the record's", f.Meta)
	}
	if want := time.Date(2026, 11, 7, 14, 0, 0, 0, time.UTC); !f.StartedAt.Equal(want) {
		t.Fatalf("startedAt = %v, want the header's %v", f.StartedAt, want)
	}
	files, err := Matching(dir, func(m *Meta) bool { return m.Kind == KindQuestion && m.Question == 901 })
	if err != nil || len(files) != 1 {
		t.Fatalf("Matching(question 901) = %+v, %v", files, err)
	}
	list, err := NewRegistry(config.LaunchLink{}, Runners{}).List(dir, map[Kind][]string{KindQuestion: {"meerkat_reply"}}, 10)
	if err != nil || len(list) != 1 || list[0].Kind != KindQuestion || list[0].Label != "question o/c#4" || list[0].State != "failed" {
		t.Fatalf("list = %+v, %v", list, err)
	}
}

func TestListReportsErrorsOnlyForFailedSessions(t *testing.T) {
	dir := t.TempDir()
	write := func(name, id string, done bool) string {
		body := fmt.Sprintf(`{"type":"session","version":3,"id":%q,"timestamp":"2026-11-07T14:00:00.000Z","cwd":"/c"}`, id) + "\n" +
			`{"type":"custom","customType":"meerkat-meta","data":{"kind":"lookup","ref":"o/a#1","prewarm":"p","model":"m"},"id":"x","timestamp":"2026-11-07T14:00:01.000Z"}` + "\n" +
			`{"type":"message","id":"a","timestamp":"2026-11-07T14:00:05.000Z","message":{"role":"assistant","errorMessage":"rate limited, retrying"}}` + "\n"
		if done {
			body += `{"type":"message","id":"g","timestamp":"2026-11-07T14:00:30.000Z","message":{"role":"toolResult","toolName":"meerkat_return_facts","isError":false}}` + "\n"
		}
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	done := write("done.jsonl", "done-1", true)
	if err := writeFailure(done, failureRecord{Reason: "omp exited after completion", At: time.Date(2026, 11, 7, 15, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatal(err)
	}
	write("running.jsonl", "running-1", false)
	write("failed.jsonl", "failed-1", false)
	reg := NewRegistry(config.LaunchLink{}, Runners{})
	reg.live["running-1"] = true
	list, err := reg.List(dir, map[Kind][]string{KindLookup: {"meerkat_return_facts"}}, 10)
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]Summary{}
	for _, s := range list {
		rows[s.ID] = s
	}
	if s := rows["done-1"]; s.State != "done" || s.Error != nil || s.EndedAt == nil || !s.EndedAt.Equal(time.Date(2026, 11, 7, 14, 0, 30, 0, time.UTC)) {
		t.Fatalf("done = %+v, want no error and its last entry as end", s)
	}
	if s := rows["running-1"]; s.State != "running" || s.Error != nil || s.EndedAt != nil {
		t.Fatalf("running = %+v, want no error and no end", s)
	}
	if s := rows["failed-1"]; s.State != "failed" || s.Error == nil || *s.Error != "rate limited, retrying" {
		t.Fatalf("failed = %+v, want its last assistant error", s)
	}
}

func TestListOldFormatRecord(t *testing.T) {
	dir := t.TempDir()
	sessionFile := filepath.Join(dir, "missing.jsonl")
	parent := filepath.Dir(sessionFile)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(FailurePath(sessionFile), []byte(`{"reason":"omp exited","at":"2026-11-06T21:30:00Z"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cands, err := Newest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 0 {
		t.Fatalf("old-format record without a file must not list, got %+v", cands)
	}
	list, err := NewRegistry(config.LaunchLink{}, Runners{}).List(dir, map[Kind][]string{KindPrewarm: {"meerkat_prewarm_ready"}}, 10)
	if err != nil || len(list) != 0 {
		t.Fatalf("list = %+v %v", list, err)
	}
	if _, ok, err := FindFile(dir, "missing"); err != nil || ok {
		t.Fatalf("FindFile old-format = %v %v", ok, err)
	}
}

func TestParseFileReadsDeltaMeta(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fork.jsonl")
	body := `{"type":"session","version":3,"id":"f1","timestamp":"2026-11-07T14:00:00.000Z","cwd":"/c"}` + "\n" +
		`{"type":"custom","customType":"meerkat-meta","data":{"kind":"lookup","ref":"o/a#1","prewarm":"p","model":"m","summaryFallback":true,"headCommit":"abcdef1234567890","commitsBehind":3,"changedFileCount":7},"id":"x","timestamp":"2026-11-07T14:00:01.000Z"}` + "\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := ParseFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if f.Meta == nil || !f.Meta.SummaryFallback || f.Meta.HeadCommit != "abcdef1234567890" || f.Meta.CommitsBehind != 3 || f.Meta.ChangedFileCount != 7 {
		t.Fatalf("delta meta = %+v", f.Meta)
	}
}
