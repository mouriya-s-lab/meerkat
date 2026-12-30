package mcptools

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/mouriya-s-lab/meerkat/packages/agentrpc"

	"github.com/mouriya-s-lab/meerkat/services/council/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/github"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/markers"
)

type ruleCase struct {
	name    string
	kind    config.SessionKind
	mod     func(*Context)
	args    any
	wantErr string
}

func runRules(t *testing.T, tool string, cases []ruleCase) {
	t.Helper()
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			c := testContext(tt.kind)
			if tt.mod != nil {
				tt.mod(&c)
			}
			ts := newToolset(t, c, testDeps())
			got, err := callTool(t, ts, tool, tt.args)
			if tt.wantErr == "" {
				if err != nil || got != "recorded" {
					t.Fatalf("got %q, %v; want recorded", got, err)
				}
				return
			}
			if err == nil || err.Error() != tt.wantErr {
				t.Fatalf("got %q, %v; want error %q", got, err, tt.wantErr)
			}
		})
	}
}

func row(over map[string]any) map[string]any {
	r := map[string]any{"id": "D7-01", "what": "w", "where": "w", "how": "h", "tradeoff": "t", "category": "需求", "missingDesign": false}
	for k, v := range over {
		r[k] = v
	}
	return r
}

func deliver(over map[string]any) map[string]any {
	d := map[string]any{"repo": "Org/Code", "title": "T", "body": "B"}
	for k, v := range over {
		d[k] = v
	}
	return d
}

func draftInput(rows []any, over map[string]any) map[string]any {
	d := map[string]any{"rows": rows, "supersedes": []string{}}
	for k, v := range over {
		d[k] = v
	}
	return d
}

func TestDraftRules(t *testing.T) {
	withEscalation := func(c *Context) { c.Escalation = &markers.Escalation{Issue: "Org/Agenda#2", Question: 5} }
	one := []any{row(nil)}
	const deliverBlank = "must be non-blank; omit deliver entirely (no key) for a row with no implementation issue"
	runRules(t, "meerkat_draft", []ruleCase{
		{name: "a plain row is recorded", kind: config.KindDraft, args: draftInput(one, nil)},
		{name: "a draft session may not withdraw", kind: config.KindDraft, args: draftInput(one, map[string]any{"withdrawn": "x"}),
			wantErr: "withdrawn must be null: only a revise session may withdraw the agenda"},
		{name: "a null withdrawn is no withdrawal", kind: config.KindDraft, args: draftInput(one, map[string]any{"withdrawn": nil})},
		{name: "no rows and no withdrawal", kind: config.KindDraft, args: draftInput([]any{}, nil), wantErr: "rows is empty and withdrawn is null"},
		{name: "a blank withdrawal reason", kind: config.KindRevise, args: draftInput([]any{}, map[string]any{"withdrawn": "  "}),
			wantErr: "withdrawn is an empty reason; give the reason or null"},
		{name: "a byte order mark and no-break space are blank", kind: config.KindRevise, args: draftInput([]any{}, map[string]any{"withdrawn": "\uFEFF\u00a0"}),
			wantErr: "withdrawn is an empty reason; give the reason or null"},
		{name: "a next-line character is not blank", kind: config.KindRevise, args: draftInput([]any{}, map[string]any{"withdrawn": "\u0085"})},
		{name: "a revise session withdraws with a reason", kind: config.KindRevise, args: draftInput([]any{}, map[string]any{"withdrawn": "gone"})},
		{name: "a revise session with rows", kind: config.KindRevise, args: draftInput(one, map[string]any{"supersedes": []string{"Org/Agenda#1"}})},
		{name: "a blank row id", kind: config.KindDraft, args: draftInput([]any{row(map[string]any{"id": " "})}, nil), wantErr: "rows[0].id is empty"},
		{name: "a byte order mark row id", kind: config.KindDraft, args: draftInput([]any{row(map[string]any{"id": "\uFEFF"})}, nil), wantErr: "rows[0].id is empty"},
		{name: "a next-line row id", kind: config.KindDraft, args: draftInput([]any{row(map[string]any{"id": "\u0085"})}, nil)},
		{name: "a repeated row id", kind: config.KindDraft, args: draftInput([]any{row(nil), row(map[string]any{"what": "again"})}, nil),
			wantErr: "rows[1].id D7-01 is used twice"},
		{name: "an unknown category", kind: config.KindDraft, args: draftInput([]any{row(nil), row(map[string]any{"id": "D7-02", "category": "nope"})}, nil),
			wantErr: "rows[1] (D7-02): category nope is not one of: 需求, 技术"},
		{name: "a deliver with a blank title", kind: config.KindDraft, args: draftInput([]any{row(map[string]any{"deliver": deliver(map[string]any{"title": " "})})}, nil),
			wantErr: "rows[0] (D7-01): deliver.title " + deliverBlank},
		{name: "a deliver with a blank repo and body", kind: config.KindDraft, args: draftInput([]any{row(map[string]any{"deliver": deliver(map[string]any{"repo": "", "body": "\n"})})}, nil),
			wantErr: "rows[0] (D7-01): deliver.repo, deliver.body " + deliverBlank},
		{name: "a deliver with every field blank", kind: config.KindDraft, args: draftInput([]any{row(map[string]any{"deliver": deliver(map[string]any{"repo": "", "title": "", "body": ""})})}, nil),
			wantErr: "rows[0] (D7-01): deliver.repo, deliver.title, deliver.body " + deliverBlank},
		{name: "a deliver to a design repository", kind: config.KindDraft, args: draftInput([]any{row(map[string]any{"deliver": deliver(map[string]any{"repo": "Org/Design"})})}, nil),
			wantErr: "rows (D7-01): deliver.repo Org/Design is not a code repository: [Org/Code, Org/Tools]"},
		{name: "a deliver repo in another case", kind: config.KindDraft, args: draftInput([]any{row(map[string]any{"deliver": deliver(map[string]any{"repo": "org/code"})})}, nil)},
		{name: "a deliver repo with padding", kind: config.KindDraft, args: draftInput([]any{row(map[string]any{"deliver": deliver(map[string]any{"repo": " ORG/TOOLS "})})}, nil)},
		{name: "a null deliver is no implementation issue", kind: config.KindDraft, args: draftInput([]any{row(map[string]any{"deliver": nil})}, nil)},
		{name: "an escalated issue needs a resolve", kind: config.KindDraft, mod: withEscalation, args: draftInput(one, nil), wantErr: "resolve required: Org/Agenda#2 question 5"},
		{name: "a null resolve does not resolve", kind: config.KindDraft, mod: withEscalation, args: draftInput(one, map[string]any{"resolve": nil}), wantErr: "resolve required: Org/Agenda#2 question 5"},
		{name: "a resolve resolves", kind: config.KindDraft, mod: withEscalation, args: draftInput(one, map[string]any{"resolve": map[string]any{"kind": "reply", "text": "t"}})},
	})
}

func vote(r string, choice string, counterexample, citation any) map[string]any {
	return map[string]any{"row": r, "choice": choice, "counterexample": counterexample, "citation": citation, "classification": nil}
}

func votes(rows ...map[string]any) map[string]any {
	xs := make([]any, len(rows))
	for i, r := range rows {
		xs[i] = r
	}
	return map[string]any{"rows": xs}
}

func TestVoteRules(t *testing.T) {
	approve := vote("D7-02", "approve", nil, nil)
	runRules(t, "meerkat_vote", []ruleCase{
		{name: "approving every row", kind: config.KindVote, args: votes(vote("D7-01", "approve", nil, nil), approve)},
		{name: "a missing row", kind: config.KindVote, args: votes(vote("D7-01", "approve", nil, nil)), wantErr: "rows missing for draft v2: [D7-02]"},
		{name: "no rows", kind: config.KindVote, args: votes(), wantErr: "rows missing for draft v2: [D7-01, D7-02]"},
		{name: "a row outside the draft", kind: config.KindVote, args: votes(vote("D7-09", "approve", nil, nil)), wantErr: "rows[0].row D7-09 is not a row of draft v2: [D7-01, D7-02]"},
		{name: "a row voted twice", kind: config.KindVote, args: votes(vote("D7-01", "approve", nil, nil), vote("D7-01", "approve", nil, nil)), wantErr: "rows[1].row D7-01 is voted twice"},
		{name: "oppose without a counterexample", kind: config.KindVote, args: votes(vote("D7-01", "oppose", nil, nil), approve), wantErr: "rows[0] (D7-01): oppose needs a non-empty counterexample"},
		{name: "oppose with a blank counterexample", kind: config.KindVote, args: votes(vote("D7-01", "oppose", "  ", nil), approve), wantErr: "rows[0] (D7-01): oppose needs a non-empty counterexample"},
		{name: "oppose with a byte order mark counterexample", kind: config.KindVote, args: votes(vote("D7-01", "oppose", "\uFEFF", nil), approve), wantErr: "rows[0] (D7-01): oppose needs a non-empty counterexample"},
		{name: "oppose with a next-line counterexample", kind: config.KindVote, args: votes(vote("D7-01", "oppose", "\u0085", nil), approve)},
		{name: "oppose with a counterexample", kind: config.KindVote, args: votes(vote("D7-01", "oppose", "x", nil), approve)},
		{name: "a veto citing a user issue", kind: config.KindVote, args: votes(vote("D7-01", "veto", nil, "Org/Agenda#3"), approve)},
		{name: "a veto citing a user issue in another case", kind: config.KindVote, args: votes(vote("D7-01", "veto", nil, " org/agenda#3 "), approve)},
		{name: "a veto citing another issue", kind: config.KindVote, args: votes(vote("D7-01", "veto", nil, "Org/Agenda#9"), approve), wantErr: "rows[0] (D7-01): veto must cite a user issue: [Org/Agenda#3]"},
		{name: "a veto without a citation", kind: config.KindVote, args: votes(vote("D7-01", "veto", nil, nil), approve), wantErr: "rows[0] (D7-01): veto must cite a user issue: [Org/Agenda#3]"},
		{name: "a veto with an empty citation", kind: config.KindVote, args: votes(vote("D7-01", "veto", nil, ""), approve), wantErr: "rows[0] (D7-01): veto must cite a user issue: [Org/Agenda#3]"},
		{name: "a veto without the right", kind: config.KindVote, mod: func(c *Context) { c.Rights = []config.Right{config.RightVote} },
			args: votes(vote("D7-01", "veto", nil, "Org/Agenda#3"), approve), wantErr: "rows[0] (D7-01): seat Judge has no veto right"},
		{name: "no draft to vote on", kind: config.KindVote, mod: func(c *Context) { c.Draft = nil }, args: votes(), wantErr: "no draft to vote on"},
	})
}

func rulings(rows ...[2]string) map[string]any {
	xs := make([]any, len(rows))
	for i, r := range rows {
		xs[i] = map[string]any{"row": r[0], "category": r[1]}
	}
	return map[string]any{"rows": xs}
}

func TestRulingRules(t *testing.T) {
	two := func(c *Context) { c.Disputed = []string{"D7-01", "D7-02"} }
	runRules(t, "meerkat_ruling", []ruleCase{
		{name: "ruling the disputed row", kind: config.KindArbitrate, args: rulings([2]string{"D7-01", "技术"})},
		{name: "a row that is not disputed", kind: config.KindArbitrate, args: rulings([2]string{"D7-02", "技术"}), wantErr: "rows[0].row D7-02 is not disputed: [D7-01]"},
		{name: "a row ruled twice", kind: config.KindArbitrate, args: rulings([2]string{"D7-01", "技术"}, [2]string{"D7-01", "需求"}), wantErr: "rows[1].row D7-01 is ruled twice"},
		{name: "an unknown category", kind: config.KindArbitrate, args: rulings([2]string{"D7-01", "bogus"}), wantErr: "rows[0] (D7-01): category bogus is not one of: 需求, 技术"},
		{name: "no rows", kind: config.KindArbitrate, args: rulings(), wantErr: "disputed rows not ruled: [D7-01]"},
		{name: "one of two disputed rows", kind: config.KindArbitrate, mod: two, args: rulings([2]string{"D7-02", "需求"}), wantErr: "disputed rows not ruled: [D7-01]"},
		{name: "both disputed rows", kind: config.KindArbitrate, mod: two, args: rulings([2]string{"D7-02", "需求"}, [2]string{"D7-01", "技术"})},
	})
}

func TestReadIssueRendersTheThread(t *testing.T) {
	issues := &fakeIssues{thread: github.Thread{
		Title: "Plan <1> & more", State: "open", Author: new("alice"),
		Comments: []github.ThreadComment{
			{ID: 11, Author: new("bob"), CreatedAt: "2026-11-07T12:00:01Z", Body: new("c1\nline")},
			{ID: 12, CreatedAt: "2026-11-07T12:00:02Z"},
			{ID: 13, Author: new(""), CreatedAt: "2026-11-07T12:00:03Z", Body: new("")},
		},
	}}
	ts := newToolset(t, testContext(config.KindVote), Deps{Issues: issues, QAURL: "http://q"})
	want := "# Plan <1> & more\n\nOrg/Agenda#7 · open · by alice\n\n" +
		"\n\n---\n## comment 11 by bob at 2026-11-07T12:00:01Z\n\nc1\nline" +
		"\n\n---\n## comment 12 by ? at 2026-11-07T12:00:02Z\n\n" +
		"\n\n---\n## comment 13 by  at 2026-11-07T12:00:03Z\n\n"
	for _, ref := range []string{"Org/Agenda#7", " org/agenda#7 ", "\u00a0Org/Agenda#7\n", "\uFEFFOrg/Agenda#7"} {
		got, err := callTool(t, ts, "meerkat_read_issue", map[string]any{"ref": ref})
		if err != nil || got != want {
			t.Fatalf("ref %q: got %q, %v; want %q", ref, got, err, want)
		}
	}
	for i, repo := range issues.repos {
		if repo != "Org/Agenda" || issues.nums[i] != 7 {
			t.Fatalf("call %d read %s#%d, want the configured Org/Agenda#7", i, repo, issues.nums[i])
		}
	}
	if len(issues.repos) != 4 {
		t.Fatalf("reader calls = %d, want 4", len(issues.repos))
	}
}

func TestReadIssueHeadWithoutAuthorOrBody(t *testing.T) {
	issues := &fakeIssues{thread: github.Thread{Title: "T", State: "closed"}}
	ts := newToolset(t, testContext(config.KindVote), Deps{Issues: issues, QAURL: "http://q"})
	got, err := callTool(t, ts, "meerkat_read_issue", map[string]any{"ref": "Org/Agenda#7"})
	if want := "# T\n\nOrg/Agenda#7 · closed · by ?\n\n"; err != nil || got != want {
		t.Fatalf("got %q, %v; want %q", got, err, want)
	}
}

func TestReadIssueRefusesOtherRefsWithoutReading(t *testing.T) {
	issues := &fakeIssues{}
	ts := newToolset(t, testContext(config.KindVote), Deps{Issues: issues, QAURL: "http://q"})
	for _, ref := range []string{"Org/Agenda#0", "Other/Repo#7", "Org/Agenda#07", "Org/Agenda#", "Org/Agenda#7x", "Org/Agenda", "\u0085Org/Agenda#7", "Org/Agenda#7\u0085", "Org/Agenda#99999999999999999999"} {
		_, err := callTool(t, ts, "meerkat_read_issue", map[string]any{"ref": ref})
		if want := "ref must be Org/Agenda#<number>; got " + ref; err == nil || err.Error() != want {
			t.Errorf("ref %q: err = %v, want %q", ref, err, want)
		}
	}
	if len(issues.repos) != 0 {
		t.Fatalf("reader called %d times for refused refs", len(issues.repos))
	}
}

func TestReadIssuePassesTheReaderErrorThrough(t *testing.T) {
	boom := errors.New("boom")
	ts := newToolset(t, testContext(config.KindVote), Deps{Issues: &fakeIssues{err: boom}, QAURL: "http://q"})
	_, err := callTool(t, ts, "meerkat_read_issue", map[string]any{"ref": "Org/Agenda#7"})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
}

type qaStub struct {
	mu      sync.Mutex
	status  int
	reply   string
	method  string
	path    string
	ctype   string
	body    string
	started chan struct{}
	hold    bool
}

func (g *qaStub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	g.mu.Lock()
	g.method, g.path, g.ctype, g.body = r.Method, r.URL.Path, r.Header.Get("Content-Type"), string(b)
	g.mu.Unlock()
	if g.started != nil {
		close(g.started)
	}
	if g.hold {
		<-r.Context().Done()
		return
	}
	w.WriteHeader(g.status)
	io.WriteString(w, g.reply)
}

func (g *qaStub) seen() (method, path, ctype, body string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.method, g.path, g.ctype, g.body
}

func lookupToolset(t *testing.T, q *qaStub, mod func(*Context)) agentrpc.Toolset {
	t.Helper()
	srv := httptest.NewServer(q)
	t.Cleanup(srv.Close)
	c := testContext(config.KindVote)
	if mod != nil {
		mod(&c)
	}
	return newToolset(t, c, Deps{Issues: &fakeIssues{}, QAURL: srv.URL + "///"})
}

func TestLookupRepoPostsTheConfiguredRepository(t *testing.T) {
	q := &qaStub{status: http.StatusOK, reply: `{"session":"s","facts":"F\nline <b>"}`}
	ts := lookupToolset(t, q, nil)
	got, err := callTool(t, ts, "meerkat_lookup_repo", map[string]any{"repo": " org/code ", "question": "what <is> & \"this\""})
	if err != nil || got != "F\nline <b>" {
		t.Fatalf("got %q, %v", got, err)
	}
	method, path, ctype, body := q.seen()
	if method != http.MethodPost || path != "/v1/lookups" || ctype != "application/json" {
		t.Fatalf("request = %s %s %s", method, path, ctype)
	}
	want := `{"seat":"Judge","model":"m/a","repo":"Org/Code","question":"what <is> & \"this\"","agenda":"Org/Agenda#7"}`
	if body != want {
		t.Fatalf("body = %s, want %s", body, want)
	}
}

func TestLookupRepoUsesTheRequestedModelAndOptionalAgent(t *testing.T) {
	q := &qaStub{status: http.StatusOK, reply: `{"session":"s","facts":"f"}`}
	ts := lookupToolset(t, q, nil)
	if _, err := callTool(t, ts, "meerkat_lookup_repo", map[string]any{"repo": "org/design", "question": "q", "model": "m/b", "agent": "design-qa"}); err != nil {
		t.Fatal(err)
	}
	want := `{"seat":"Judge","model":"m/b","repo":"Org/Design","question":"q","agenda":"Org/Agenda#7","agent":"design-qa"}`
	if _, _, _, body := q.seen(); body != want {
		t.Fatalf("body = %s, want %s", body, want)
	}
	if _, err := callTool(t, ts, "meerkat_lookup_repo", map[string]any{"repo": "org/design", "question": "q", "model": "m/b", "agent": ""}); err != nil {
		t.Fatal(err)
	}
	wantNoAgent := `{"seat":"Judge","model":"m/b","repo":"Org/Design","question":"q","agenda":"Org/Agenda#7"}`
	if _, _, _, body := q.seen(); body != wantNoAgent {
		t.Fatalf("body with empty agent = %s, want %s", body, wantNoAgent)
	}
}

func TestLookupRepoRefusalsNeverReachQA(t *testing.T) {
	const mapping = "(repo-access.yaml: default m/a, others [m/b])"
	tests := []struct {
		name string
		args map[string]any
		mod  func(*Context)
		want string
	}{
		{"model outside the mapping", map[string]any{"repo": "Org/Code", "question": "q", "model": "m/c"},
			nil, "model m/c is not in the repo-access mapping of seat Judge " + mapping},
		{"empty model", map[string]any{"repo": "Org/Code", "question": "q", "model": ""},
			nil, "model (none) is not in the repo-access mapping of seat Judge " + mapping},
		{"repository of a category the seat may not read", map[string]any{"repo": "Org/OMP", "question": "q"},
			nil, "repo Org/OMP is not readable by seat Judge: repo-access.yaml content [code, design] covers [Org/Code, Org/Tools, Org/Design]"},
		{"unknown repository", map[string]any{"repo": "Org/Nothing", "question": "q"},
			nil, "repo Org/Nothing is not readable by seat Judge: repo-access.yaml content [code, design] covers [Org/Code, Org/Tools, Org/Design]"},
		{"seat without a repo-access entry", map[string]any{"repo": "Org/Code", "question": "q"},
			func(c *Context) { c.RepoAccess = config.RepoAccess{} },
			"model (none) is not in the repo-access mapping of seat Judge (repo-access.yaml: default none, others [])"},
		{"seat without an entry naming a model", map[string]any{"repo": "Org/Code", "question": "q", "model": "m/a"},
			func(c *Context) { c.RepoAccess = config.RepoAccess{} },
			"model m/a is not in the repo-access mapping of seat Judge (repo-access.yaml: default none, others [])"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := &qaStub{status: http.StatusOK, reply: `{"session":"s","facts":"f"}`}
			ts := lookupToolset(t, q, tt.mod)
			_, err := callTool(t, ts, "meerkat_lookup_repo", tt.args)
			if err == nil || err.Error() != tt.want {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
			if method, _, _, _ := q.seen(); method != "" {
				t.Fatal("qa was called")
			}
		})
	}
}

func TestLookupRepoReportsQAFailures(t *testing.T) {
	tests := []struct {
		name   string
		status int
		reply  string
		want   string
	}{
		{"server error", http.StatusInternalServerError, "boom <x>", "meerkat-qa 500: boom <x>"},
		{"not found without a body", http.StatusNotFound, "", "meerkat-qa 404: "},
		{"success other than 200", http.StatusCreated, `{"session":"s","facts":"f"}`, `meerkat-qa 201: {"session":"s","facts":"f"}`},
		{"no facts", http.StatusOK, `{"session":"s"}`, "meerkat-qa: the response has no facts"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts := lookupToolset(t, &qaStub{status: tt.status, reply: tt.reply}, nil)
			_, err := callTool(t, ts, "meerkat_lookup_repo", map[string]any{"repo": "Org/Code", "question": "q"})
			if err == nil || err.Error() != tt.want {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
	t.Run("malformed body", func(t *testing.T) {
		ts := lookupToolset(t, &qaStub{status: http.StatusOK, reply: "not json"}, nil)
		_, err := callTool(t, ts, "meerkat_lookup_repo", map[string]any{"repo": "Org/Code", "question": "q"})
		if err == nil || !strings.HasPrefix(err.Error(), "meerkat-qa: invalid response: ") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("unreachable qa", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		url := srv.URL
		srv.Close()
		ts := newToolset(t, testContext(config.KindVote), Deps{Issues: &fakeIssues{}, QAURL: url})
		_, err := callTool(t, ts, "meerkat_lookup_repo", map[string]any{"repo": "Org/Code", "question": "q"})
		if err == nil || !strings.HasPrefix(err.Error(), "meerkat-qa: ") {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestLookupRepoEndsWithTheCallContext(t *testing.T) {
	q := &qaStub{hold: true, started: make(chan struct{})}
	ts := lookupToolset(t, q, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := ts.Handle(ctx, "meerkat_lookup_repo", []byte(`{"repo":"Org/Code","question":"q"}`))
		done <- err
	}()
	<-q.started
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want the call's cancellation", err)
	}
}
