package lookups

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mouriya-s-lab/meerkat/packages/acprpc/fakeacp"
	"github.com/mouriya-s-lab/meerkat/packages/omprpc/fakeomp"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/checkout"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/checkout/origintest"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config/configtest"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/prewarms"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/sessions"
)

func TestMain(m *testing.M) {
	if os.Getenv("FAKE_ACP") == "1" {
		os.Exit(fakeacp.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	if os.Getenv("FAKE_OMP_PLAN") != "" {
		os.Exit(fakeomp.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

func TestReadResolvesTheConfiguredRepoName(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{
		Runtime:  config.Runtime{SessionsDir: dir, MaxConcurrentLookups: 1},
		Agents:   []config.Agent{{ID: "a", Prompt: "/p", Tools: []string{"read"}}},
		Prewarms: []config.Prewarm{{ID: config.PrewarmID("a", "o/code", "m1"), Agent: "a", Repo: "o/code", Model: "m1"}},
		Routes:   []config.Route{{Repo: "o/code", Agent: "a", Tiers: config.Tiers{Simple: "m1", Complex: "m1"}}},
		Goals:    config.Goals{Prewarm: config.Goal{CompletionTools: []string{"meerkat_prewarm_ready"}}},
		Repos:    config.Repos{Code: []config.CodeRepo{{Repo: "o/code", Cwd: "/w"}}},
	}
	reg := sessions.NewRegistry(cfg.LaunchLink, sessions.Runners{OMP: sessions.OMPRunner(cfg.Runtime.OMP)})
	r := New(cfg, reg, prewarms.New(context.Background(), cfg, reg, checkout.New(filepath.Join(dir, "checkouts"))))
	_, err := r.Read(context.Background(), Request{Seat: "s", Model: "m1", Repo: " O/Code ", Question: "q", Agenda: "o/a#1"})
	var rejected *RejectedError
	if !errors.As(err, &rejected) || rejected.Reason != PrewarmNotReady {
		t.Fatalf("err = %v, want the configured prewarm of o/code found and not ready", err)
	}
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

type readOutcome struct {
	res Result
	err error
}

type snapshot struct {
	seats    map[string]bool
	prewarms map[string]bool
	live     int
}

type rig struct {
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	r       *Runner
	cfg     *config.Config
	reg     *sessions.Registry
	dir     string
	req     Request
	maxLive int
}

func newRig(t *testing.T, limit int) *rig {
	t.Helper()
	return newRigFrom(t, limit, configtest.Example)
}

func newRigFrom(t *testing.T, limit int, build func(testing.TB, string) *config.Config) *rig {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_OMP_PLAN", "stall")
	cfg := build(t, exe)
	cfg.Runtime.MaxConcurrentLookups = limit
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
	g := &rig{
		ctx: ctx, cancel: cancel, r: New(cfg, reg, pm), cfg: cfg, reg: reg,
		dir: filepath.Join(cfg.Runtime.SessionsDir, "lookup"),
		req: Request{Model: prewarm.Model, Repo: route.Repo, Question: "q", Agenda: "o/a#1"},
	}
	t.Cleanup(func() {
		cancel()
		g.wg.Wait()
	})
	return g
}

func (g *rig) read(ctx context.Context, req Request) <-chan readOutcome {
	out := make(chan readOutcome, 1)
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		res, err := g.r.Read(ctx, req)
		out <- readOutcome{res, err}
	}()
	return out
}

func (g *rig) seat(seat string) Request {
	req := g.req
	req.Seat = seat
	return req
}

func (g *rig) snapshot() (snapshot, bool) {
	files, err := sessions.Matching(g.dir, func(*sessions.Meta) bool { return true })
	if err != nil {
		return snapshot{}, false
	}
	s := snapshot{seats: map[string]bool{}, prewarms: map[string]bool{}}
	for _, f := range files {
		if f.Meta != nil {
			s.seats[f.Meta.Seat] = true
			s.prewarms[f.Meta.Prewarm] = true
		}
		if g.reg.Live(f.ID) {
			s.live++
		}
	}
	g.maxLive = max(g.maxLive, s.live)
	return s, true
}

func (g *rig) waitFor(t *testing.T, what string, cond func(snapshot) bool) snapshot {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if s, ok := g.snapshot(); ok && cond(s) {
			return s
		}
		if time.Now().After(deadline) {
			s, _ := g.snapshot()
			t.Fatalf("never saw %s; last seen seats %v, live %d", what, s.seats, s.live)
		}
	}
}

func (g *rig) holds(t *testing.T, what string, cond func(snapshot) bool) {
	t.Helper()
	for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if s, ok := g.snapshot(); ok && !cond(s) {
			t.Fatalf("%s violated; seats %v, live %d", what, s.seats, s.live)
		}
	}
}

func outcome(t *testing.T, ch <-chan readOutcome) readOutcome {
	t.Helper()
	select {
	case o := <-ch:
		return o
	case <-time.After(30 * time.Second):
		t.Fatal("read did not return")
		return readOutcome{}
	}
}

func TestReadsInFlightNeverExceedMaxConcurrentLookups(t *testing.T) {
	g := newRig(t, 2)
	seats := []string{"s0", "s1", "s2"}
	stop := map[string]context.CancelFunc{}
	outs := map[string]<-chan readOutcome{}
	for _, seat := range seats {
		ctx, cancel := context.WithCancel(g.ctx)
		stop[seat] = cancel
		outs[seat] = g.read(ctx, g.seat(seat))
	}
	first := g.waitFor(t, "two lookup sessions live", func(s snapshot) bool { return s.live >= 2 })
	g.holds(t, "two sessions started and live while the third read waits", func(s snapshot) bool {
		return len(s.seats) == 2 && s.live == 2
	})
	var holder, waiter string
	for _, seat := range seats {
		if first.seats[seat] {
			holder = seat
		} else {
			waiter = seat
		}
	}
	stop[holder]()
	var failed *SessionFailed
	if o := outcome(t, outs[holder]); !errors.As(o.err, &failed) {
		t.Fatalf("cancelled holder returned %v, want a failed session", o.err)
	}
	after := g.waitFor(t, "the waiting read to start after a release", func(s snapshot) bool { return s.seats[waiter] })
	if len(after.seats) != 3 {
		t.Fatalf("started seats = %v, want all three", after.seats)
	}
	if g.maxLive > 2 {
		t.Fatalf("saw %d lookup sessions live at once, limit is 2", g.maxLive)
	}
}

func TestReadChoosesTheAgentFromTheRoutes(t *testing.T) {
	dir := t.TempDir()
	tiers := config.Tiers{Simple: "m1", Complex: "m1"}
	cfg := &config.Config{
		Runtime: config.Runtime{SessionsDir: dir, MaxConcurrentLookups: 1},
		Agents: []config.Agent{
			{ID: "product-opus", Prompt: "/p", Tools: []string{"read"}},
			{ID: "product-gpt", Prompt: "/p", Tools: []string{"read"}},
		},
		Prewarms: []config.Prewarm{
			{ID: config.PrewarmID("product-opus", "o/code", "m1"), Agent: "product-opus", Repo: "o/code", Model: "m1"},
			{ID: config.PrewarmID("product-gpt", "o/code", "m1"), Agent: "product-gpt", Repo: "o/code", Model: "m1"},
			{ID: config.PrewarmID("product-gpt", "o/code", "m2"), Agent: "product-gpt", Repo: "o/code", Model: "m2"},
			{ID: config.PrewarmID("product-opus", "o/solo", "m1"), Agent: "product-opus", Repo: "o/solo", Model: "m1"},
		},
		Routes: []config.Route{
			{Repo: "o/code", Agent: "product-opus", Tiers: tiers},
			{Repo: "o/code", Agent: "product-gpt", Tiers: tiers},
			{Repo: "o/solo", Agent: "product-opus", Tiers: tiers},
		},
		Goals: config.Goals{Prewarm: config.Goal{CompletionTools: []string{"meerkat_prewarm_ready"}}},
		Repos: config.Repos{Code: []config.CodeRepo{{Repo: "o/code", Cwd: "/w"}, {Repo: "o/solo", Cwd: "/s"}}},
	}
	reg := sessions.NewRegistry(cfg.LaunchLink, sessions.Runners{OMP: sessions.OMPRunner(cfg.Runtime.OMP)})
	r := New(cfg, reg, prewarms.New(context.Background(), cfg, reg, checkout.New(filepath.Join(dir, "checkouts"))))
	notReady := func(agent, repo, model string) string {
		return "prewarm " + config.PrewarmID(agent, repo, model) + " is not ready"
	}
	cases := []struct {
		name      string
		repo      string
		model     string
		agent     string
		reason    Rejection
		wantError string
	}{
		{"explicit second agent", "o/code", "m1", "product-gpt", PrewarmNotReady, notReady("product-gpt", "o/code", "m1")},
		{"explicit first agent", "o/code", "m1", "product-opus", PrewarmNotReady, notReady("product-opus", "o/code", "m1")},
		{"explicit agent without a prewarm for the model", "o/code", "m2", "product-opus", PrewarmNotReady, "agent product-opus has no prewarm for o/code with model m2"},
		{"explicit agent that does not route the repo", "o/solo", "m1", "product-gpt", NoAgent, "routing.yaml does not route o/solo to agent product-gpt"},
		{"explicit unknown agent", "o/code", "m1", "ghost", NoAgent, "routing.yaml does not route o/code to agent ghost"},
		{"explicit agent for an unrouted repo", "o/none", "m1", "product-opus", NoAgent, "routing.yaml does not route o/none to agent product-opus"},
		{"model match picks the first agent with a prewarm", "o/code", "m1", "", PrewarmNotReady, notReady("product-opus", "o/code", "m1")},
		{"model match skips an agent without a prewarm for it", "o/code", "m2", "", PrewarmNotReady, notReady("product-gpt", "o/code", "m2")},
		{"no model match falls back to the first agent", "o/code", "m9", "", PrewarmNotReady, "agent product-opus has no prewarm for o/code with model m9"},
		{"a single routed agent", "o/solo", "m1", "", PrewarmNotReady, notReady("product-opus", "o/solo", "m1")},
		{"unrouted repo", "o/none", "m1", "", NoAgent, "routing.yaml has no agent for o/none"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := r.Read(context.Background(), Request{Seat: "s", Model: c.model, Repo: c.repo, Question: "q", Agenda: "o/a#1", Agent: c.agent})
			var rejected *RejectedError
			if !errors.As(err, &rejected) || rejected.Reason != c.reason || rejected.Message != c.wantError {
				t.Fatalf("err = %v, want rejection %d %q", err, c.reason, c.wantError)
			}
		})
	}
}

func TestReadForksThePrewarmOfTheAgentItRoutesTo(t *testing.T) {
	g := newRigFrom(t, 4, configtest.TwoAgents)
	repo := g.req.Repo
	first := config.PrewarmID(configtest.FirstAgent, repo, g.req.Model)
	second := config.PrewarmID(configtest.SecondAgent, repo, g.req.Model)
	if _, ok := g.cfg.Prewarm(second); !ok {
		t.Fatalf("no prewarm %s; prewarms = %+v", second, g.cfg.Prewarms)
	}
	explicit := g.seat("explicit")
	explicit.Agent = configtest.SecondAgent
	g.read(g.ctx, explicit)
	s := g.waitFor(t, "the second agent's lookup session", func(s snapshot) bool { return s.prewarms[second] })
	if s.prewarms[first] {
		t.Fatalf("a session of %s started for a request naming %s", first, second)
	}
	g.read(g.ctx, g.seat("default"))
	g.waitFor(t, "the first agent's lookup session for a request naming no agent", func(s snapshot) bool { return s.prewarms[first] && s.seats["default"] })
}

func TestReadWaitingForASlotEndsWithItsContext(t *testing.T) {
	g := newRig(t, 1)
	holderCtx, stopHolder := context.WithCancel(g.ctx)
	holder := g.read(holderCtx, g.seat("holder"))
	g.waitFor(t, "the holder live", func(s snapshot) bool { return s.live == 1 })

	invalid := g.seat("invalid")
	invalid.Model = "no-such-model"
	var rejected *RejectedError
	if o := outcome(t, g.read(g.ctx, invalid)); !errors.As(o.err, &rejected) || rejected.Reason != PrewarmNotReady {
		t.Fatalf("invalid read while the slot is taken returned %v, want a prewarm-not-ready rejection", o.err)
	}

	waiterCtx, stopWaiter := context.WithCancel(g.ctx)
	waiter := g.read(waiterCtx, g.seat("waiter"))
	g.holds(t, "only the holder started while the waiter waits", func(s snapshot) bool {
		return len(s.seats) == 1 && s.seats["holder"] && s.live == 1
	})
	stopWaiter()
	o := outcome(t, waiter)
	var failed *SessionFailed
	if !errors.Is(o.err, context.Canceled) || errors.As(o.err, &failed) {
		t.Fatalf("cancelled waiter returned %v, want context.Canceled and no session", o.err)
	}
	g.holds(t, "no session for the cancelled waiter", func(s snapshot) bool {
		return len(s.seats) == 1 && s.live == 1
	})

	stopHolder()
	if o := outcome(t, holder); !errors.As(o.err, &failed) {
		t.Fatalf("cancelled holder returned %v, want a failed session", o.err)
	}
	g.read(g.ctx, g.seat("next"))
	g.waitFor(t, "a later read to start on the freed slot", func(s snapshot) bool { return s.seats["next"] && s.live == 1 })
}

func sessionCwd(t *testing.T, path string) string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var h struct {
			Type string `json:"type"`
			Cwd  string `json:"cwd"`
		}
		if json.Unmarshal(sc.Bytes(), &h) == nil && h.Type == "session" {
			return h.Cwd
		}
	}
	t.Fatalf("no session header with cwd in %s", path)
	return ""
}

func TestOMPIncrementalForkPreservesPrewarmCwdAndReadsLatestCommit(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_OMP_PLAN", "complete")
	cfg := configtest.Example(t, exe)
	route := cfg.Routes[0]
	prewarm, ok := cfg.Prewarm(config.PrewarmID(route.Agent, route.Repo, route.Tiers.Simple))
	if !ok {
		t.Fatalf("no prewarm for %s", route.Repo)
	}
	o := origintest.New(t, origintest.Redirect(t), prewarm.Repo)
	o.Commit(t, prewarm.Branch, "AGENTS.md", "project rules")
	o.Commit(t, prewarm.Branch, "README.md", "v1")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reg := sessions.NewRegistry(cfg.LaunchLink, sessions.Runners{OMP: sessions.OMPRunner(cfg.Runtime.OMP)})
	pm := prewarms.New(ctx, cfg, reg, checkout.New(cfg.Runtime.CheckoutsDir))
	defer pm.Wait()

	if err := pm.Rewarm(prewarm.ID); err != nil {
		t.Fatal(err)
	}
	pm.Wait()
	src, err := pm.ForkSource(prewarm.ID)
	if err != nil || src == nil {
		t.Fatalf("ForkSource = %v, %v", src, err)
	}
	prewarmCwd := sessionCwd(t, src.Path)

	o.Commit(t, prewarm.Branch, "README.md", "v2")
	r := New(cfg, reg, pm)
	res, err := r.Read(ctx, Request{Seat: "s", Model: prewarm.Model, Repo: route.Repo, Question: "q", Agenda: "o/a#1"})
	if err != nil {
		t.Fatalf("Read after branch advance = %v", err)
	}
	if res.Agent != prewarm.Agent {
		t.Fatalf("result agent = %q, want %q", res.Agent, prewarm.Agent)
	}
	lookupDir := filepath.Join(cfg.Runtime.SessionsDir, "lookup", prewarm.ID)
	forks := forksOf(t, lookupDir)
	if len(forks) != 1 || forks[0].ID != res.Session || forks[0].ParentSession != src.ID {
		t.Fatalf("omp fork = %+v, want parent %s", forks, src.ID)
	}
	forkCwd := sessionCwd(t, forks[0].Path)
	if forkCwd != prewarmCwd {
		t.Fatalf("omp fork cwd = %q, want stable prewarm cwd %q", forkCwd, prewarmCwd)
	}
	gotReadme, err := os.ReadFile(filepath.Join(forkCwd, "README.md"))
	if err != nil || string(gotReadme) != "v2" {
		t.Fatalf("omp fork worktree README.md = %q, %v; want v2", gotReadme, err)
	}
	if _, err := os.Stat(filepath.Join(forkCwd, "AGENTS.md")); err != nil {
		t.Fatalf("AGENTS.md missing at stable cwd %s: %v", forkCwd, err)
	}
}

func TestLookupInjectsDeltaPromptAndMeta(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_OMP_PLAN", "complete")
	cfg := configtest.Example(t, exe)
	route := cfg.Routes[0]
	prewarm, ok := cfg.Prewarm(config.PrewarmID(route.Agent, route.Repo, route.Tiers.Simple))
	if !ok {
		t.Fatalf("no prewarm for %s", route.Repo)
	}
	o := origintest.New(t, origintest.Redirect(t), prewarm.Repo)
	o.Commit(t, prewarm.Branch, "old.txt", "drop")
	o.Commit(t, prewarm.Branch, "move.txt", "unique rename body for git rename detection")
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
	r := New(cfg, reg, pm)
	req := Request{Seat: "s", Model: prewarm.Model, Repo: route.Repo, Question: "q", Agenda: "o/a#1"}

	cleanRes, err := r.Read(ctx, req)
	if err != nil {
		t.Fatalf("clean read = %v", err)
	}
	if cleanRes.Agent != prewarm.Agent {
		t.Fatalf("cleanRes.Agent = %q, want %q", cleanRes.Agent, prewarm.Agent)
	}
	if strings.Contains(cleanRes.Facts, "仓库增量提示") {
		t.Fatalf("clean opening unexpectedly carried delta notice:\n%s", cleanRes.Facts)
	}

	const secretDiffLine = "UNIQUE_DIFF_PAYLOAD_MUST_NOT_APPEAR_IN_OPENING"
	o.Commit(t, prewarm.Branch, "README.md", secretDiffLine)
	o.Commit(t, prewarm.Branch, "added.go", "package p\n")
	o.Rename(t, prewarm.Branch, "move.txt", "moved.txt")
	cHead := o.Delete(t, prewarm.Branch, "old.txt")

	behindRes, err := r.Read(ctx, req)
	if err != nil {
		t.Fatalf("behind read = %v", err)
	}
	for _, want := range []string{
		cPrewarm[:7], cHead[:7], "滞后 4 个提交",
		"- M README.md", "- A added.go", "- R move.txt -> moved.txt", "- D old.txt",
		"read", "已删除",
	} {
		if !strings.Contains(behindRes.Facts, want) {
			t.Fatalf("behind opening missing %q:\n%s", want, behindRes.Facts)
		}
	}
	if strings.Contains(behindRes.Facts, secretDiffLine) {
		t.Fatalf("behind opening leaked file diff content:\n%s", behindRes.Facts)
	}
	lookupDir := filepath.Join(cfg.Runtime.SessionsDir, "lookup", prewarm.ID)
	var behindFile *sessions.File
	for _, f := range forksOf(t, lookupDir) {
		if f.ID == behindRes.Session {
			behindFile = f
		}
	}
	if behindFile == nil || behindFile.Meta == nil || behindFile.Meta.HeadCommit != cHead || behindFile.Meta.CommitsBehind != 4 || behindFile.Meta.ChangedFileCount != 4 {
		t.Fatalf("behind meta = %+v, want head %s behind 4 changed 4", behindFile, cHead)
	}

	cOrphan := o.ForcePushOrphan(t, prewarm.Branch, "FRESH.md", "rewritten")
	divRes, err := r.Read(ctx, req)
	if err != nil {
		t.Fatalf("diverged read = %v", err)
	}
	if !strings.Contains(divRes.Facts, "分叉") || !strings.Contains(divRes.Facts, cOrphan[:7]) || strings.Contains(divRes.Facts, "变更文件清单") {
		t.Fatalf("diverged opening = %s", divRes.Facts)
	}

	o.RemoveBare(t)
	sfRes, err := r.Read(ctx, req)
	if err != nil {
		t.Fatalf("sync_failed read = %v", err)
	}
	if !strings.Contains(sfRes.Facts, "同步远端分支失败") || !strings.Contains(sfRes.Facts, cPrewarm[:7]) {
		t.Fatalf("sync_failed opening = %s", sfRes.Facts)
	}
}
