package questions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mouriya-s-lab/meerkat/packages/agentrpc"
	"github.com/mouriya-s-lab/meerkat/packages/omprpc/fakeomp"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/checkout"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/checkout/origintest"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config/configtest"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/github"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/prewarms"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/sessions"
)

func TestMain(m *testing.M) {
	if os.Getenv("FAKE_OMP_PLAN") != "" {
		os.Exit(fakeomp.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

const header = `{"type":"session","version":3,"id":"%s","timestamp":"2026-11-07T01:00:00.000Z","cwd":"/c"}`

func writeSession(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	var b []byte
	for _, l := range lines {
		b = append(b, l+"\n"...)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func toolResult(name string) string {
	return `{"type":"message","id":"m","timestamp":"2026-11-07T01:00:05.000Z","message":{"role":"toolResult","toolName":"` + name + `","isError":false}}`
}

func fixture(t *testing.T) *Runner {
	t.Helper()
	dir := t.TempDir()
	ready := config.PrewarmID("a", "o/code", "m1")
	cfg := &config.Config{
		Runtime: config.Runtime{SessionsDir: dir, MaxConcurrentQuestions: 1},
		Agents:  []config.Agent{{ID: "a", Prompt: "/p", Tools: []string{"read"}}},
		Prewarms: []config.Prewarm{
			{ID: ready, Agent: "a", Repo: "o/code", Model: "m1"},
			{ID: config.PrewarmID("a", "o/code", "m2"), Agent: "a", Repo: "o/code", Model: "m2"},
		},
		Routes: []config.Route{{Repo: "o/code", Agent: "a", Tiers: config.Tiers{Simple: "m1", Complex: "m2"}}},
		Goals: config.Goals{
			Prewarm:  config.Goal{CompletionTools: []string{"meerkat_prewarm_ready"}},
			Question: config.Goal{CompletionTools: []string{"meerkat_reply", "meerkat_replace", "meerkat_escalate"}},
		},
		Repos: config.Repos{Code: []config.CodeRepo{{Repo: "o/code", Cwd: "/w/code"}, {Repo: "o/unrouted", Cwd: "/w/u"}}},
	}
	writeSession(t, filepath.Join(dir, "prewarms", ready, "p.jsonl"),
		fmt.Sprintf(header, "prewarm-1"), toolResult("meerkat_prewarm_ready"))
	meta := func(q string) string {
		return `{"type":"custom","customType":"meerkat-meta","data":{"kind":"question","ref":"o/code#1","question":` + q + `,"prewarm":"` + ready + `","model":"m1","tier":"simple"},"id":"x","timestamp":"2026-11-07T01:00:01.000Z"}`
	}
	writeSession(t, filepath.Join(dir, "question", ready, "q77.jsonl"), fmt.Sprintf(header, "q-77"), meta("77"), toolResult("meerkat_replace"))
	writeSession(t, filepath.Join(dir, "question", ready, "q79.jsonl"), fmt.Sprintf(header, "q-79"), meta("79"), toolResult("read"))
	reg := sessions.NewRegistry(cfg.LaunchLink, sessions.Runners{OMP: sessions.OMPRunner(cfg.Runtime.OMP)})
	ctx := context.Background()
	r, err := New(ctx, cfg, reg, prewarms.New(ctx, cfg, reg, checkout.New(filepath.Join(dir, "checkouts"))), nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestSubmitValidation(t *testing.T) {
	r := fixture(t)
	valid := Request{Issue: "o/code#1", Comment: 77, Question: "Q?", Tier: "simple"}
	with := func(f func(*Request)) Request {
		req := valid
		f(&req)
		return req
	}
	cases := []struct {
		name   string
		req    Request
		reason Rejection
		reject bool
		out    Outcome
	}{
		{"missing issue", with(func(q *Request) { q.Issue = "" }), Invalid, true, 0},
		{"issue without number", with(func(q *Request) { q.Issue = "o/code" }), Invalid, true, 0},
		{"issue number zero", with(func(q *Request) { q.Issue = "o/code#0" }), Invalid, true, 0},
		{"missing comment", with(func(q *Request) { q.Comment = 0 }), Invalid, true, 0},
		{"missing question", with(func(q *Request) { q.Question = " " }), Invalid, true, 0},
		{"missing tier", with(func(q *Request) { q.Tier = "" }), Invalid, true, 0},
		{"unknown tier", with(func(q *Request) { q.Tier = "urgent" }), Invalid, true, 0},
		{"repo not in repos.yaml", with(func(q *Request) { q.Issue = "mouriya-s-lab/nope#1" }), UnknownRepo, true, 0},
		{"code repo without route", with(func(q *Request) { q.Issue = "o/unrouted#1" }), UnknownRepo, true, 0},
		{"tier model without ready prewarm", with(func(q *Request) { q.Tier = "complex" }), PrewarmNotReady, true, 0},
		{"done session for comment", valid, 0, false, Exists},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, err := r.Submit(context.Background(), c.req)
			var rejected *RejectedError
			switch {
			case c.reject:
				if !errors.As(err, &rejected) || rejected.Reason != c.reason {
					t.Fatalf("want rejection %d, got %v", c.reason, err)
				}
			case err != nil:
				t.Fatal(err)
			case out != c.out:
				t.Fatalf("outcome = %d, want %d", out, c.out)
			}
		})
	}
}

func TestSubmitResolvesTheConfiguredRepoName(t *testing.T) {
	r := fixture(t)
	out, err := r.Submit(context.Background(), Request{Issue: "O/Code#1", Comment: 77, Question: "Q?", Tier: "simple"})
	if err != nil || out != Exists {
		t.Fatalf("Submit(O/Code#1) = %d, %v; want the done session of o/code#1 found", out, err)
	}
	q, err := parse(Request{Issue: "O/CODE#1", Comment: 80, Question: "Q?", Tier: "simple"})
	if err != nil {
		t.Fatal(err)
	}
	if q, err = r.canonical(q); err != nil || q.Repo != "o/code" || q.Ref != "o/code#1" {
		t.Fatalf("canonical = %+v, %v; want repo o/code and ref o/code#1", q, err)
	}
}

func TestClaim(t *testing.T) {
	r := fixture(t)
	if ok, err := r.claim(79); err != nil || !ok {
		t.Fatalf("claim(79) = %v, %v", ok, err)
	}
	if ok, err := r.claim(79); err != nil || ok {
		t.Fatalf("second claim(79) = %v, %v", ok, err)
	}
	r.release(79)
	if ok, err := r.claim(79); err != nil || !ok {
		t.Fatalf("claim(79) after release = %v, %v", ok, err)
	}
	if ok, err := r.claim(77); err != nil || ok {
		t.Fatalf("claim(77) on a done session = %v, %v", ok, err)
	}
}

type issueReader struct{ issue github.Issue }

func (g issueReader) Issue(context.Context, string, int) (github.Issue, error) { return g.issue, nil }

func (g issueReader) OpenIssues(context.Context, string) ([]github.Issue, error) {
	return []github.Issue{g.issue}, nil
}

func (g issueReader) Comments(context.Context, string, int) ([]github.Comment, error) {
	return nil, nil
}

func TestCancelEndsRunningQuestionSessions(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_OMP_PLAN", "stall")
	cfg := configtest.Example(t, exe)
	route := cfg.Routes[0]
	prewarm, ok := cfg.Prewarm(config.PrewarmID(route.Agent, route.Repo, route.Tiers.Simple))
	if !ok {
		t.Fatalf("no simple-tier prewarm for %s", route.Repo)
	}
	o := origintest.New(t, origintest.Redirect(t), prewarm.Repo)
	commit := o.Commit(t, prewarm.Branch, "README.md", "v1")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reg := sessions.NewRegistry(cfg.LaunchLink, sessions.Runners{OMP: sessions.OMPRunner(cfg.Runtime.OMP)})
	pm := prewarms.New(ctx, cfg, reg, checkout.New(cfg.Runtime.CheckoutsDir))
	writeSession(t, filepath.Join(pm.Dir(prewarm.ID), "p.jsonl"),
		fmt.Sprintf(header, "prewarm-1"),
		`{"type":"custom","customType":"meerkat-meta","data":{"kind":"prewarm","prewarm":"`+prewarm.ID+`","model":"`+prewarm.Model+`","fingerprint":{"commit":"`+commit+`"}},"id":"x","timestamp":"2026-11-07T01:00:01.000Z"}`,
		toolResult("meerkat_prewarm_ready"))
	r, err := New(ctx, cfg, reg, pm, issueReader{github.Issue{Number: 3, Title: "t", Body: "b"}})
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.Submit(context.Background(), Request{Issue: fmt.Sprintf("%s#3", route.Repo), Comment: 501, Question: "Q?", Tier: "simple"})
	if err != nil || out != Started {
		t.Fatalf("Submit = %d, %v; want started", out, err)
	}
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		files, _ := filepath.Glob(filepath.Join(r.Dir(), prewarm.ID, "*.jsonl"))
		if len(files) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the question session never started")
		}
	}
	cancel()
	done := make(chan struct{})
	go func() {
		r.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("question session still running 10s after cancel")
	}
	if ok, err := r.claim(502); ok || !errors.Is(err, context.Canceled) {
		t.Fatalf("claim after cancel = %v, %v; want context.Canceled", ok, err)
	}
}

type questionSnapshot struct {
	questions    map[int64]bool
	prewarms     map[string]bool
	livePrewarms map[string]bool
	live         int
}

type questionRig struct {
	cancel  context.CancelFunc
	r       *Runner
	cfg     *config.Config
	reg     *sessions.Registry
	gh      GitHub
	repo    string
	model   string
	maxLive int
}

func newQuestionRig(t *testing.T, limit, sessionSeconds int) *questionRig {
	t.Helper()
	return newQuestionRigWith(t, limit, sessionSeconds, configtest.Example, func(string) GitHub {
		return issueReader{github.Issue{Number: 3, Title: "t", Body: "b"}}
	})
}

func newQuestionRigWith(t *testing.T, limit, sessionSeconds int, build func(testing.TB, string) *config.Config, gh func(repo string) GitHub) *questionRig {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_OMP_PLAN", "stall")
	cfg := build(t, exe)
	cfg.Runtime.MaxConcurrentQuestions = limit
	cfg.Runtime.SessionTimeoutSeconds = sessionSeconds
	route := cfg.Routes[0]
	prewarm, ok := cfg.Prewarm(config.PrewarmID(route.Agent, route.Repo, route.Tiers.Simple))
	if !ok {
		t.Fatalf("no simple-tier prewarm for %s", route.Repo)
	}
	o := origintest.New(t, origintest.Redirect(t), prewarm.Repo)
	commit := o.Commit(t, prewarm.Branch, "README.md", "v1")
	ctx, cancel := context.WithCancel(context.Background())
	reg := sessions.NewRegistry(cfg.LaunchLink, sessions.Runners{OMP: sessions.OMPRunner(cfg.Runtime.OMP)})
	pm := prewarms.New(ctx, cfg, reg, checkout.New(cfg.Runtime.CheckoutsDir))
	for _, p := range cfg.Prewarms {
		if p.Repo != route.Repo {
			continue
		}
		writeSession(t, filepath.Join(pm.Dir(p.ID), "p.jsonl"),
			fmt.Sprintf(header, "prewarm-"+p.ID),
			`{"type":"custom","customType":"meerkat-meta","data":{"kind":"prewarm","prewarm":"`+p.ID+`","model":"`+p.Model+`","fingerprint":{"commit":"`+commit+`"}},"id":"x","timestamp":"2026-11-07T01:00:01.000Z"}`,
			toolResult("meerkat_prewarm_ready"))
	}
	source := gh(route.Repo)
	r, err := New(ctx, cfg, reg, pm, source)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		r.Wait()
	})
	return &questionRig{cancel: cancel, r: r, cfg: cfg, reg: reg, gh: source, repo: route.Repo, model: route.Tiers.Simple}
}

func (g *questionRig) restart(t *testing.T) *questionRig {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	reg := sessions.NewRegistry(g.cfg.LaunchLink, sessions.Runners{OMP: sessions.OMPRunner(g.cfg.Runtime.OMP)})
	r, err := New(ctx, g.cfg, reg, prewarms.New(ctx, g.cfg, reg, checkout.New(g.cfg.Runtime.CheckoutsDir)), g.gh)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		r.Wait()
	})
	return &questionRig{cancel: cancel, r: r, cfg: g.cfg, reg: reg, gh: g.gh, repo: g.repo, model: g.model}
}

func (g *questionRig) submit(t *testing.T, comment int64) Outcome {
	t.Helper()
	return g.submitTo(t, comment, "")
}

func (g *questionRig) submitTo(t *testing.T, comment int64, agent string) Outcome {
	t.Helper()
	type result struct {
		out Outcome
		err error
	}
	ch := make(chan result, 1)
	go func() {
		out, err := g.r.Submit(context.Background(), Request{Issue: fmt.Sprintf("%s#3", g.repo), Comment: comment, Question: "Q?", Tier: "simple", Agent: agent})
		ch <- result{out, err}
	}()
	select {
	case res := <-ch:
		if res.err != nil {
			t.Fatalf("Submit(%d): %v", comment, res.err)
		}
		return res.out
	case <-time.After(30 * time.Second):
		t.Fatalf("Submit(%d) did not return", comment)
		return 0
	}
}

func (g *questionRig) snapshot() (questionSnapshot, bool) {
	files, err := sessions.Matching(g.r.Dir(), func(*sessions.Meta) bool { return true })
	if err != nil {
		return questionSnapshot{}, false
	}
	s := questionSnapshot{questions: map[int64]bool{}, prewarms: map[string]bool{}, livePrewarms: map[string]bool{}}
	for _, f := range files {
		if f.Meta != nil {
			s.questions[f.Meta.Question] = true
			s.prewarms[f.Meta.Prewarm] = true
		}
		if g.reg.Live(f.ID) {
			s.live++
			if f.Meta != nil {
				s.livePrewarms[f.Meta.Prewarm] = true
			}
		}
	}
	g.maxLive = max(g.maxLive, s.live)
	return s, true
}

func (g *questionRig) waitFor(t *testing.T, what string, cond func(questionSnapshot) bool) questionSnapshot {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if s, ok := g.snapshot(); ok && cond(s) {
			return s
		}
		if time.Now().After(deadline) {
			s, _ := g.snapshot()
			t.Fatalf("never saw %s; last seen questions %v, live %d", what, s.questions, s.live)
		}
	}
}

func (g *questionRig) holds(t *testing.T, what string, cond func(questionSnapshot) bool) {
	t.Helper()
	for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if s, ok := g.snapshot(); ok && !cond(s) {
			t.Fatalf("%s violated; questions %v, live %d", what, s.questions, s.live)
		}
	}
}

func TestQuestionWaitingForASlotStartsNothingAndEndsWithShutdown(t *testing.T) {
	g := newQuestionRig(t, 1, 60)
	if out := g.submit(t, 501); out != Started {
		t.Fatalf("Submit(501) = %d, want started", out)
	}
	g.waitFor(t, "the first question's session live", func(s questionSnapshot) bool { return s.questions[501] && s.live == 1 })
	if out := g.submit(t, 502); out != Started {
		t.Fatalf("Submit(502) with every slot taken = %d, want started", out)
	}
	if out := g.submit(t, 502); out != Exists {
		t.Fatalf("second Submit(502) while it waits = %d, want exists", out)
	}
	g.holds(t, "only question 501 has a session while question 502 waits", func(s questionSnapshot) bool {
		return len(s.questions) == 1 && s.questions[501] && s.live == 1
	})
	g.cancel()
	done := make(chan struct{})
	go func() {
		g.r.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("waiting question still held the runner 10s after cancel")
	}
	s, ok := g.snapshot()
	if !ok || len(s.questions) != 1 || !s.questions[501] {
		t.Fatalf("sessions after shutdown = %v (read ok %v), want only question 501's", s.questions, ok)
	}
}

func TestQuestionSessionsInFlightNeverExceedMaxConcurrentQuestions(t *testing.T) {
	g := newQuestionRig(t, 2, 2)
	for _, comment := range []int64{601, 602, 603} {
		if out := g.submit(t, comment); out != Started {
			t.Fatalf("Submit(%d) = %d, want started", comment, out)
		}
	}
	g.waitFor(t, "all three questions' sessions to start", func(s questionSnapshot) bool { return len(s.questions) == 3 })
	if g.maxLive != 2 {
		t.Fatalf("most question sessions live at once = %d, want the limit 2", g.maxLive)
	}
}

func headerAt(id, timestamp string) string {
	return fmt.Sprintf(`{"type":"session","version":3,"id":"%s","timestamp":"%s","cwd":"/c"}`, id, timestamp)
}

func questionMeta(question int64, prewarm, model string) string {
	return fmt.Sprintf(`{"type":"custom","customType":"meerkat-meta","data":{"kind":"question","ref":"o/code#1","question":%d,"prewarm":"%s","model":"%s","tier":"simple"},"id":"x","timestamp":"2026-11-07T01:00:01.000Z"}`, question, prewarm, model)
}

type pendingReader struct {
	repo     string
	issue    github.Issue
	question github.Comment
}

func (g pendingReader) Issue(context.Context, string, int) (github.Issue, error) { return g.issue, nil }

func (g pendingReader) OpenIssues(_ context.Context, repo string) ([]github.Issue, error) {
	if repo != g.repo {
		return nil, nil
	}
	return []github.Issue{g.issue}, nil
}

func (g pendingReader) Comments(_ context.Context, repo string, n int) ([]github.Comment, error) {
	if repo != g.repo || n != g.issue.Number {
		return nil, nil
	}
	return []github.Comment{g.question}, nil
}

func multiAgentRunner(t *testing.T) (*Runner, string) {
	t.Helper()
	dir := t.TempDir()
	tiers := func(simple, hard string) config.Tiers { return config.Tiers{Simple: simple, Complex: hard} }
	prewarm := func(agent, repo, model string) config.Prewarm {
		return config.Prewarm{ID: config.PrewarmID(agent, repo, model), Agent: agent, Repo: repo, Model: model}
	}
	cfg := &config.Config{
		Runtime: config.Runtime{SessionsDir: dir, MaxConcurrentQuestions: 1},
		Agents: []config.Agent{
			{ID: "product-opus", Prompt: "/p", Tools: []string{"read"}},
			{ID: "product-gpt", Prompt: "/p", Tools: []string{"read"}},
		},
		Prewarms: []config.Prewarm{
			prewarm("product-opus", "o/code", "m1"),
			prewarm("product-gpt", "o/code", "m1"),
			prewarm("product-gpt", "o/code", "m2"),
			prewarm("product-opus", "o/solo", "m1"),
		},
		Routes: []config.Route{
			{Repo: "o/code", Agent: "product-opus", Tiers: tiers("m1", "m3")},
			{Repo: "o/code", Agent: "product-gpt", Tiers: tiers("m1", "m2")},
			{Repo: "o/solo", Agent: "product-opus", Tiers: tiers("m1", "m1")},
			{Repo: "o/nomatch", Agent: "product-opus", Tiers: tiers("m8", "m8")},
			{Repo: "o/nomatch", Agent: "product-gpt", Tiers: tiers("m9", "m9")},
		},
		Goals: config.Goals{
			Prewarm:  config.Goal{CompletionTools: []string{"meerkat_prewarm_ready"}},
			Question: config.Goal{CompletionTools: []string{"meerkat_reply", "meerkat_replace", "meerkat_escalate"}},
		},
		Repos: config.Repos{Code: []config.CodeRepo{{Repo: "o/code", Cwd: "/w"}, {Repo: "o/solo", Cwd: "/s"}, {Repo: "o/nomatch", Cwd: "/n"}}},
	}
	reg := sessions.NewRegistry(cfg.LaunchLink, sessions.Runners{OMP: sessions.OMPRunner(cfg.Runtime.OMP)})
	ctx := context.Background()
	r, err := New(ctx, cfg, reg, prewarms.New(ctx, cfg, reg, checkout.New(filepath.Join(dir, "checkouts"))), nil)
	if err != nil {
		t.Fatal(err)
	}
	return r, dir
}

func TestSubmitChoosesTheAgentFromTheRoutes(t *testing.T) {
	r, _ := multiAgentRunner(t)
	notReady := func(agent, repo, model string) string {
		return "prewarm " + config.PrewarmID(agent, repo, model) + " is not ready"
	}
	cases := []struct {
		name      string
		repo      string
		tier      string
		agent     string
		reason    Rejection
		wantError string
	}{
		{"explicit second agent, simple tier", "o/code", "simple", "product-gpt", PrewarmNotReady, notReady("product-gpt", "o/code", "m1")},
		{"explicit second agent, complex tier uses its own model", "o/code", "complex", "product-gpt", PrewarmNotReady, notReady("product-gpt", "o/code", "m2")},
		{"explicit first agent, complex tier uses its own model", "o/code", "complex", "product-opus", PrewarmNotReady, "agent product-opus has no prewarm for o/code with model m3"},
		{"explicit agent that does not route the repo", "o/solo", "simple", "product-gpt", UnknownRepo, "routing.yaml does not route o/solo to agent product-gpt"},
		{"explicit unknown agent", "o/code", "simple", "ghost", UnknownRepo, "routing.yaml does not route o/code to agent ghost"},
		{"explicit agent for a repo no route names", "o/other", "simple", "product-opus", UnknownRepo, "o/other is not a code repository in shared/repos.yaml"},
		{"model match picks the first agent with a prewarm", "o/code", "simple", "", PrewarmNotReady, notReady("product-opus", "o/code", "m1")},
		{"model match skips an agent without a prewarm for the tier model", "o/code", "complex", "", PrewarmNotReady, notReady("product-gpt", "o/code", "m2")},
		{"no model match falls back to the first agent", "o/nomatch", "complex", "", PrewarmNotReady, "agent product-opus has no prewarm for o/nomatch with model m8"},
		{"a single routed agent", "o/solo", "simple", "", PrewarmNotReady, notReady("product-opus", "o/solo", "m1")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := r.Submit(context.Background(), Request{Issue: c.repo + "#1", Comment: 900, Question: "Q?", Tier: c.tier, Agent: c.agent})
			var rejected *RejectedError
			if !errors.As(err, &rejected) || rejected.Reason != c.reason || rejected.Message != c.wantError {
				t.Fatalf("err = %v, want rejection %d %q", err, c.reason, c.wantError)
			}
		})
	}
}

func TestSubmitResumesOnTheAgentOfAnEarlierSession(t *testing.T) {
	r, dir := multiAgentRunner(t)
	first := config.PrewarmID("product-opus", "o/code", "m1")
	second := config.PrewarmID("product-gpt", "o/code", "m1")
	writeSession(t, filepath.Join(dir, "question", second, "q801.jsonl"), headerAt("q-801", "2026-11-07T01:00:00.000Z"), questionMeta(801, second, "m1"), toolResult("read"))
	writeSession(t, filepath.Join(dir, "question", "gone.o__code.m1", "q803.jsonl"), headerAt("q-803", "2026-11-07T01:00:00.000Z"), questionMeta(803, "gone.o__code.m1", "m1"), toolResult("read"))
	writeSession(t, filepath.Join(dir, "question", second, "a.jsonl"), headerAt("q-804b", "2026-11-07T02:00:00.000Z"), questionMeta(804, second, "m1"), toolResult("read"))
	writeSession(t, filepath.Join(dir, "question", first, "z.jsonl"), headerAt("q-804a", "2026-11-07T01:00:00.000Z"), questionMeta(804, first, "m1"), toolResult("read"))
	writeSession(t, filepath.Join(dir, "question", second, "z.jsonl"), headerAt("q-805a", "2026-11-07T01:00:00.000Z"), questionMeta(805, second, "m1"), toolResult("read"))
	writeSession(t, filepath.Join(dir, "question", first, "a.jsonl"), headerAt("q-805b", "2026-11-07T02:00:00.000Z"), questionMeta(805, first, "m1"), toolResult("read"))
	cases := []struct {
		name    string
		comment int64
		agent   string
		want    string
	}{
		{"the agent of the question's earlier session", 801, "", second},
		{"an explicit agent overrides the earlier session", 801, "product-opus", first},
		{"no earlier session: the first agent with a prewarm for the model", 802, "", first},
		{"an earlier session whose prewarm is no longer configured", 803, "", first},
		{"the newest of several earlier sessions, on the second agent", 804, "", second},
		{"the newest of several earlier sessions, on the first agent", 805, "", first},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := r.Submit(context.Background(), Request{Issue: "o/code#1", Comment: c.comment, Question: "Q?", Tier: "simple", Agent: c.agent})
			var rejected *RejectedError
			if want := "prewarm " + c.want + " is not ready"; !errors.As(err, &rejected) || rejected.Reason != PrewarmNotReady || rejected.Message != want {
				t.Fatalf("err = %v, want rejection %q", err, want)
			}
		})
	}
}

func TestSubmitWithAnExplicitAgentStartsItsPrewarm(t *testing.T) {
	g := newQuestionRigWith(t, 4, 60, configtest.TwoAgents, func(string) GitHub {
		return issueReader{github.Issue{Number: 3, Title: "t", Body: "b"}}
	})
	first := config.PrewarmID(configtest.FirstAgent, g.repo, g.model)
	second := config.PrewarmID(configtest.SecondAgent, g.repo, g.model)
	if out := g.submitTo(t, 711, configtest.SecondAgent); out != Started {
		t.Fatalf("Submit to %s = %d, want started", configtest.SecondAgent, out)
	}
	s := g.waitFor(t, "the explicit agent's question session live", func(s questionSnapshot) bool { return s.live >= 1 })
	if !s.livePrewarms[second] || s.prewarms[first] {
		t.Fatalf("live prewarms %v, started prewarms %v; want only %s", s.livePrewarms, s.prewarms, second)
	}
	if out := g.submit(t, 712); out != Started {
		t.Fatalf("Submit without an agent = %d, want started", out)
	}
	g.waitFor(t, "the first agent's question session for a question naming no agent", func(s questionSnapshot) bool { return s.livePrewarms[first] })
}

func TestRecoveredQuestionResumesOnTheAgentItWasSubmittedTo(t *testing.T) {
	const comment = 701
	g := newQuestionRigWith(t, 4, 60, configtest.TwoAgents, func(repo string) GitHub {
		return pendingReader{
			repo:     repo,
			issue:    github.Issue{Number: 3, Title: "t", Body: "b"},
			question: github.Comment{ID: comment, Body: "Which file is the entry point?\n\n<!-- meerkat:question {\"v\":1,\"tier\":\"simple\",\"session\":\"w\"} -->"},
		}
	})
	first := config.PrewarmID(configtest.FirstAgent, g.repo, g.model)
	second := config.PrewarmID(configtest.SecondAgent, g.repo, g.model)
	if out := g.submitTo(t, comment, configtest.SecondAgent); out != Started {
		t.Fatalf("Submit to %s = %d, want started", configtest.SecondAgent, out)
	}
	g.waitFor(t, "the question's session live", func(s questionSnapshot) bool { return s.livePrewarms[second] })
	g.cancel()
	g.r.Wait()

	restarted := g.restart(t)
	restarted.r.RecoverRepo(context.Background(), restarted.repo)
	s := restarted.waitFor(t, "the recovered question's session live", func(s questionSnapshot) bool { return s.live >= 1 })
	if !s.livePrewarms[second] || s.prewarms[first] {
		t.Fatalf("recovered question: live prewarms %v, started prewarms %v; want it resumed on %s only", s.livePrewarms, s.prewarms, second)
	}
}

func TestQuestionInjectsDeltaPromptAndMeta(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_OMP_PLAN", "complete")
	cfg := configtest.Example(t, exe)
	route := cfg.Routes[0]
	prewarm, ok := cfg.Prewarm(config.PrewarmID(route.Agent, route.Repo, route.Tiers.Simple))
	if !ok {
		t.Fatalf("no simple-tier prewarm for %s", route.Repo)
	}
	o := origintest.New(t, origintest.Redirect(t), prewarm.Repo)
	o.Commit(t, prewarm.Branch, "old.txt", "drop")
	cPrewarm := o.Commit(t, prewarm.Branch, "README.md", "v1")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reg := sessions.NewRegistry(cfg.LaunchLink, sessions.Runners{OMP: sessions.OMPRunner(cfg.Runtime.OMP)})
	pm := prewarms.New(ctx, cfg, reg, checkout.New(cfg.Runtime.CheckoutsDir))
	defer pm.Wait()

	if err := pm.Rewarm(prewarm.ID); err != nil {
		t.Fatal(err)
	}
	pm.Wait()
	r, err := New(ctx, cfg, reg, pm, issueReader{github.Issue{Number: 9, Title: "t", Body: "b"}})
	if err != nil {
		t.Fatal(err)
	}

	readQuestionSession := func(comment int64) (*sessions.File, string) {
		t.Helper()
		files, err := sessions.Matching(r.Dir(), func(m *sessions.Meta) bool { return m.Kind == sessions.KindQuestion && m.Question == comment })
		if err != nil || len(files) != 1 {
			t.Fatalf("question %d files = %+v, %v", comment, files, err)
		}
		info, err := agentrpc.ReadSession(files[0].Path)
		if err != nil {
			t.Fatal(err)
		}
		var args struct {
			Facts string `json:"facts"`
		}
		if err := json.Unmarshal(info.ToolArgs["meerkat_reply"], &args); err != nil {
			t.Fatalf("decode meerkat_reply args %s: %v", info.ToolArgs["meerkat_reply"], err)
		}
		return files[0], args.Facts
	}

	if out, err := r.Submit(ctx, Request{Issue: fmt.Sprintf("%s#9", route.Repo), Comment: 910, Question: "Q clean", Tier: "simple"}); err != nil || out != Started {
		t.Fatalf("clean Submit = %d, %v", out, err)
	}
	r.Wait()
	cleanFile, cleanOpening := readQuestionSession(910)
	if strings.Contains(cleanOpening, "仓库增量提示") || cleanFile.Meta.CommitsBehind != 0 {
		t.Fatalf("clean question got delta notice or behind count: meta=%+v opening=%s", cleanFile.Meta, cleanOpening)
	}

	o.Commit(t, prewarm.Branch, "README.md", "v2")
	o.Commit(t, prewarm.Branch, "extra.go", "package p\n")
	cHead := o.Delete(t, prewarm.Branch, "old.txt")
	if out, err := r.Submit(ctx, Request{Issue: fmt.Sprintf("%s#9", route.Repo), Comment: 911, Question: "Q behind", Tier: "simple"}); err != nil || out != Started {
		t.Fatalf("behind Submit = %d, %v", out, err)
	}
	r.Wait()
	behindFile, behindOpening := readQuestionSession(911)
	for _, want := range []string{cPrewarm[:7], cHead[:7], "滞后 3 个提交", "- M README.md", "- A extra.go", "- D old.txt", "read", "已删除"} {
		if !strings.Contains(behindOpening, want) {
			t.Fatalf("behind question opening missing %q:\n%s", want, behindOpening)
		}
	}
	if behindFile.Meta == nil || behindFile.Meta.HeadCommit != cHead || behindFile.Meta.CommitsBehind != 3 || behindFile.Meta.ChangedFileCount != 3 {
		t.Fatalf("behind question meta = %+v, want head %s behind 3 changed 3", behindFile.Meta, cHead)
	}
}
