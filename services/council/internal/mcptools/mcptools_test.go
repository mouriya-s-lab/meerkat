package mcptools

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/mouriya-s-lab/meerkat/packages/agentrpc"

	"github.com/mouriya-s-lab/meerkat/services/council/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/github"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/markers"
)

type fakeIssues struct {
	thread github.Thread
	err    error
	repos  []string
	nums   []int
}

func (f *fakeIssues) ReadThread(_ context.Context, repo string, number int) (github.Thread, error) {
	f.repos = append(f.repos, repo)
	f.nums = append(f.nums, number)
	return f.thread, f.err
}

func testContext(kind config.SessionKind) Context {
	return Context{
		Kind:       kind,
		Ref:        "Org/Agenda#7",
		Seat:       "Judge",
		Rights:     []config.Right{config.RightDraft, config.RightVote, config.RightVeto},
		AgendaRepo: "Org/Agenda",
		Repos:      Repos{Code: []string{"Org/Code", "Org/Tools"}, Design: []string{"Org/Design"}, OMP: []string{"Org/OMP"}},
		RepoAccess: config.RepoAccess{
			Seat: "Judge", Default: "m/a", Others: []string{"m/b"},
			Content: []config.Content{config.ContentCode, config.ContentDesign},
		},
		UserIssues: []UserIssue{{Ref: "Org/Agenda#3", Decided: true}},
		Draft:      &markers.Draft{Version: 2, Rows: []markers.Row{{ID: "D7-01"}, {ID: "D7-02"}}},
		Categories: []string{"需求", "技术"},
		Disputed:   []string{"D7-01"},
	}
}

func testDeps() Deps {
	return Deps{Issues: &fakeIssues{}, QAURL: "http://qa.invalid/"}
}

func newToolset(t *testing.T, c Context, d Deps) agentrpc.Toolset {
	t.Helper()
	ts, err := New(c, d)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return ts
}

func callTool(t *testing.T, ts agentrpc.Toolset, name string, args any) (string, error) {
	t.Helper()
	raw, ok := args.(json.RawMessage)
	if !ok {
		b, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		raw = b
	}
	return ts.Handle(context.Background(), name, raw)
}

func compactTools(t *testing.T, tools []agentrpc.MCPTool) string {
	t.Helper()
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(tools); err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func TestNewRejectsAnUnusableKindOrQAURL(t *testing.T) {
	tests := []struct {
		name string
		kind config.SessionKind
		url  string
		want string
	}{
		{"no kind", "", "http://q", "meerkat-council plugin: MEERKAT_KIND is not set"},
		{"unknown kind", "bogus", "http://q", "meerkat-council plugin: MEERKAT_KIND bogus is not draft, vote, revise or arbitrate"},
		{"no qa url", config.KindVote, "", "meerkat-council plugin: MEERKAT_QA_URL is not set"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := New(testContext(tt.kind), Deps{Issues: &fakeIssues{}, QAURL: tt.url})
			if err == nil || err.Error() != tt.want {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestEachKindGetsItsOwnTools(t *testing.T) {
	want := map[config.SessionKind][]string{
		config.KindDraft:     {"meerkat_read_issue", "meerkat_lookup_repo", "meerkat_draft"},
		config.KindRevise:    {"meerkat_read_issue", "meerkat_lookup_repo", "meerkat_draft"},
		config.KindVote:      {"meerkat_read_issue", "meerkat_lookup_repo", "meerkat_vote"},
		config.KindArbitrate: {"meerkat_read_issue", "meerkat_lookup_repo", "meerkat_ruling"},
	}
	for kind, names := range want {
		ts := newToolset(t, testContext(kind), testDeps())
		if got := ts.Names(); !slices.Equal(got, names) {
			t.Errorf("%s tools = %v, want %v", kind, got, names)
		}
		for _, other := range []string{"meerkat_draft", "meerkat_vote", "meerkat_ruling"} {
			if !slices.Contains(names, other) {
				if _, err := callTool(t, ts, other, map[string]any{}); err == nil || err.Error() != "unknown tool "+other {
					t.Errorf("%s: calling %s: err = %v, want unknown tool", kind, other, err)
				}
			}
		}
	}
}

func TestToolListsOfARepresentativeContext(t *testing.T) {
	tests := []struct {
		kind   config.SessionKind
		golden string
	}{
		{config.KindDraft, goldenDraft},
		{config.KindVote, goldenVote},
		{config.KindArbitrate, goldenArbitrate},
	}
	for _, tt := range tests {
		t.Run(string(tt.kind), func(t *testing.T) {
			ts := newToolset(t, testContext(tt.kind), testDeps())
			if got := compactTools(t, ts.Tools); got != tt.golden {
				t.Fatalf("tools =\n%s\nwant\n%s", got, tt.golden)
			}
		})
	}
}

func TestReviseDiffersFromDraftOnlyInTheWithdrawnDescription(t *testing.T) {
	draft := compactTools(t, newToolset(t, testContext(config.KindDraft), testDeps()).Tools)
	revise := compactTools(t, newToolset(t, testContext(config.KindRevise), testDeps()).Tools)
	const draftText = `"description":"null: only a revise session may withdraw the agenda"`
	const reviseText = `"description":"Reason the agenda is withdrawn, or null"`
	if strings.Count(draft, draftText) != 1 {
		t.Fatalf("draft tools lack the withdrawn description: %s", draft)
	}
	if want := strings.Replace(draft, draftText, reviseText, 1); revise != want {
		t.Fatalf("revise tools =\n%s\nwant\n%s", revise, want)
	}
}

func TestEmptyContextSaysNoneWhereTheContextHasNothing(t *testing.T) {
	ts := newToolset(t, Context{Kind: config.KindDraft, AgendaRepo: "O/A"}, testDeps())
	lookup := ts.Tools[1]
	wantDesc := "Ask repository QA to look up a code, design or omp repository for you and return facts with sources. " +
		"Repositories you may query: none. Models: none (default none)."
	if lookup.Description != wantDesc {
		t.Fatalf("lookup description = %q, want %q", lookup.Description, wantDesc)
	}
	for _, frag := range []string{`"description":"Repository owner/name, one of: none"`, `"description":"Lookup model; default none"`} {
		if !strings.Contains(string(lookup.InputSchema), frag) {
			t.Errorf("lookup schema lacks %s: %s", frag, lookup.InputSchema)
		}
	}
	if frag := `in one of no repository; omit this field`; !strings.Contains(string(ts.Tools[2].InputSchema), frag) {
		t.Errorf("draft schema lacks %q: %s", frag, ts.Tools[2].InputSchema)
	}
	_, err := callTool(t, ts, "meerkat_lookup_repo", map[string]any{"repo": "O/C", "question": "q"})
	want := "model (none) is not in the repo-access mapping of seat  (repo-access.yaml: default none, others [])"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

func TestContextDecodesTheSessionContextFile(t *testing.T) {
	raw := `{"ref":"Org/Agenda#7","seat":"Judge","rights":["vote"],"agendaRepo":"Org/Agenda",
	"repos":{"code":["Org/Code"],"design":[],"omp":[]},
	"repoAccess":{"seat":"Judge","default":"","others":null,"content":null,"note":""},
	"userIssues":[{"ref":"Org/Agenda#3","decided":false}],
	"draft":{"version":3,"rows":[{"id":"D7-01","what":"w","where":"w","how":"h","tradeoff":"t","category":"需求","missingDesign":false,"deliver":null}],
	"supersedes":[],"resolve":null,"withdrawn":null},
	"escalation":{"issue":"Org/Agenda#2","question":5},"categories":["需求"],"disputed":[],"kind":"draft"}`
	var c Context
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		t.Fatal(err)
	}
	if c.Kind != "" {
		t.Fatalf("Kind = %q: the kind is set by the caller, not by the context file", c.Kind)
	}
	if c.Draft == nil || c.Draft.Version != 3 || len(c.Draft.Rows) != 1 || c.Escalation == nil || c.Escalation.Question != 5 {
		t.Fatalf("context = %+v", c)
	}
	c.Kind = config.KindVote
	ts := newToolset(t, c, testDeps())
	vote := map[string]any{"rows": []any{map[string]any{"row": "D7-01", "choice": "approve", "counterexample": nil, "citation": nil, "classification": nil}}}
	if got, err := callTool(t, ts, "meerkat_vote", vote); err != nil || got != "recorded" {
		t.Fatalf("vote = %q, %v", got, err)
	}
	_, err := callTool(t, ts, "meerkat_lookup_repo", map[string]any{"repo": "Org/Code", "question": "q"})
	if err == nil || !strings.Contains(err.Error(), "is not in the repo-access mapping") {
		t.Fatalf("lookup repo err = %v, want the arbitrate-only refusal", err)
	}
}

func TestArgumentsAreDecodedStrictly(t *testing.T) {
	row := func(over map[string]any) map[string]any {
		r := map[string]any{"id": "D7-01", "what": "w", "where": "w", "how": "h", "tradeoff": "t", "category": "需求", "missingDesign": false}
		for k, v := range over {
			r[k] = v
		}
		return r
	}
	draft := func(over map[string]any) map[string]any {
		d := map[string]any{"rows": []any{row(nil)}, "supersedes": []string{}}
		for k, v := range over {
			d[k] = v
		}
		return d
	}
	voteRowArgs := func(over map[string]any) map[string]any {
		r := map[string]any{"row": "D7-01", "choice": "approve", "counterexample": nil, "citation": nil, "classification": nil}
		for k, v := range over {
			r[k] = v
		}
		return r
	}
	tests := []struct {
		name string
		kind config.SessionKind
		tool string
		args any
		want string
	}{
		{"missing required field", config.KindVote, "meerkat_read_issue", map[string]any{}, "ref: is required"},
		{"unknown field", config.KindVote, "meerkat_read_issue", map[string]any{"ref": "x", "extra": 1}, `arguments: unknown field "extra"`},
		{"number for a string", config.KindVote, "meerkat_read_issue", map[string]any{"ref": 1}, "ref: must be a string, got a number"},
		{"null for a string", config.KindVote, "meerkat_read_issue", map[string]any{"ref": nil}, "ref: must be a string, got null"},
		{"null for an optional string", config.KindVote, "meerkat_lookup_repo", map[string]any{"repo": "r", "question": "q", "model": nil}, "model: must be a string, got null"},
		{"null for optional agent", config.KindVote, "meerkat_lookup_repo", map[string]any{"repo": "r", "question": "q", "agent": nil}, "agent: must be a string, got null"},
		{"rows not an array", config.KindVote, "meerkat_vote", map[string]any{"rows": map[string]any{}}, "rows: must be an array, got an object"},
		{"enum value", config.KindVote, "meerkat_vote", map[string]any{"rows": []any{voteRowArgs(map[string]any{"choice": "maybe"})}}, `rows[0].choice: must be one of approve, oppose, veto, got "maybe"`},
		{"nullable field omitted", config.KindVote, "meerkat_vote", map[string]any{"rows": []any{map[string]any{"row": "D7-01", "choice": "approve", "citation": nil, "classification": nil}}}, "rows[0].counterexample: is required"},
		{"unknown field in a row", config.KindDraft, "meerkat_draft", draft(map[string]any{"rows": []any{row(map[string]any{"extra": true})}}), `rows[0]: unknown field "extra"`},
		{"string for a boolean", config.KindDraft, "meerkat_draft", draft(map[string]any{"rows": []any{row(map[string]any{"missingDesign": "no"})}}), "rows[0].missingDesign: must be a boolean, got a string"},
		{"missing supersedes", config.KindDraft, "meerkat_draft", map[string]any{"rows": []any{row(nil)}}, "supersedes: is required"},
		{"resolve kind", config.KindDraft, "meerkat_draft", draft(map[string]any{"resolve": map[string]any{"kind": "x", "text": "t"}}), `resolve.kind: must be one of reply, replace, got "x"`},
		{"withdrawn number", config.KindRevise, "meerkat_draft", draft(map[string]any{"withdrawn": 3}), "withdrawn: must be a string, got a number"},
		{"deliver missing a field", config.KindDraft, "meerkat_draft", draft(map[string]any{"rows": []any{row(map[string]any{"deliver": map[string]any{"repo": "Org/Code", "title": "T"}})}}), "rows[0].deliver.body: is required"},
		{"empty arguments", config.KindVote, "meerkat_read_issue", json.RawMessage(``), "arguments: empty; must be an object"},
		{"array arguments", config.KindVote, "meerkat_read_issue", json.RawMessage(`[]`), "arguments: must be an object, got an array"},
		{"null arguments", config.KindVote, "meerkat_read_issue", json.RawMessage(`null`), "arguments: must be an object, got null"},
		{"trailing data", config.KindVote, "meerkat_read_issue", json.RawMessage(`{"ref":"a"} {}`), "arguments: trailing data after the JSON value"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts := newToolset(t, testContext(tt.kind), testDeps())
			got, err := callTool(t, ts, tt.tool, tt.args)
			if err == nil || err.Error() != tt.want {
				t.Fatalf("got %q, %v; want error %q", got, err, tt.want)
			}
		})
	}
	t.Run("truncated json", func(t *testing.T) {
		ts := newToolset(t, testContext(config.KindVote), testDeps())
		_, err := callTool(t, ts, "meerkat_read_issue", json.RawMessage(`{"ref":`))
		if err == nil || !strings.HasPrefix(err.Error(), "arguments: ") {
			t.Fatalf("err = %v", err)
		}
	})
}
