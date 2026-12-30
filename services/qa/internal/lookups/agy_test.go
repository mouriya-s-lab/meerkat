package lookups

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mouriya-s-lab/meerkat/packages/acprpc"
	"github.com/mouriya-s-lab/meerkat/packages/agentrpc"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/checkout"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/checkout/origintest"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config/configtest"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/mcptools"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/prewarms"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/sessions"
)

func viewOf(t *testing.T, pm *prewarms.Manager, id string) prewarms.View {
	t.Helper()
	views, err := pm.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range views {
		if v.ID == id {
			return v
		}
	}
	t.Fatalf("no prewarm %s in %+v", id, views)
	return prewarms.View{}
}

func forksOf(t *testing.T, dir string) []*sessions.File {
	t.Helper()
	files, err := sessions.Matching(dir, func(*sessions.Meta) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestAgyPrewarmWarmsForksAndInvalidates(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_ACP", "1")
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	cfg := configtest.AgyPrewarms(t, exe)
	cfg.Runtime.Agy.AllowSummaryFallback = true
	route := cfg.Routes[0]
	prewarm, ok := cfg.Prewarm(config.PrewarmID(route.Agent, route.Repo, configtest.AgyModel))
	if !ok {
		t.Fatalf("no agy prewarm for %s in %+v", route.Repo, cfg.Prewarms)
	}
	originRepo := origintest.New(t, origintest.Redirect(t), prewarm.Repo)
	originRepo.Commit(t, prewarm.Branch, "README.md", "v1")
	a := cfg.Runtime.Agy
	agy, err := acprpc.NewRunner(acprpc.Config{Bin: a.Bin, DataDir: a.DataDir, ReadyTimeout: a.ReadyTimeout(), ExitGrace: a.ExitGrace(), AllowSummaryFallback: a.AllowSummaryFallback})
	if err != nil {
		t.Fatal(err)
	}
	defer agy.Close()
	reg := sessions.NewRegistry(cfg.LaunchLink, sessions.Runners{
		OMP: sessions.OMPRunner(cfg.Runtime.OMP),
		Agy: agy,
		Tools: func(s mcptools.Session) agentrpc.Toolset {
			return mcptools.New(s, mcptools.Deps{})
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pm := prewarms.New(ctx, cfg, reg, checkout.New(cfg.Runtime.CheckoutsDir))
	defer pm.Wait()

	t.Setenv("FAKE_ACP_PLAN", "mcp:meerkat_prewarm_ready")
	t.Setenv("FAKE_ACP_COMPLETIONS", "meerkat_prewarm_ready")
	t.Setenv("FAKE_ACP_ARGS", `{"summary":"main.go starts the server"}`)
	if err := pm.Rewarm(prewarm.ID); err != nil {
		t.Fatal(err)
	}
	pm.Wait()
	v := viewOf(t, pm, prewarm.ID)
	if v.State != "ready" || v.Session == nil || v.Stale || v.SummaryFallback {
		t.Fatalf("after the warm: %+v (lastWarm %+v, staleReason %q)", v, v.LastWarm, v.StaleReason)
	}
	prewarmSession := *v.Session
	src, err := pm.ForkSource(prewarm.ID)
	if err != nil || src == nil || src.Meta == nil || src.Meta.Fingerprint == nil || len(src.Meta.Fingerprint.RuntimeSettingsSha256) != 64 {
		t.Fatalf("fork source = %+v, %v", src, err)
	}

	t.Setenv("FAKE_ACP_PLAN", "mcp:meerkat_return_facts")
	t.Setenv("FAKE_ACP_COMPLETIONS", "meerkat_return_facts")
	t.Setenv("FAKE_ACP_ARGS", `{"facts":"the entry point is main.go"}`)
	r := New(cfg, reg, pm)
	req := Request{Seat: "s", Model: configtest.AgyModel, Repo: route.Repo, Question: "where is the entry point?", Agenda: "o/a#1"}
	res, err := r.Read(ctx, req)
	if err != nil || res.Facts != "the entry point is main.go" || res.Agent != prewarm.Agent {
		t.Fatalf("read = %+v, %v", res, err)
	}
	lookupDir := filepath.Join(cfg.Runtime.SessionsDir, "lookup", prewarm.ID)
	forks := forksOf(t, lookupDir)
	if len(forks) != 1 || forks[0].ID != res.Session || forks[0].ParentSession == "" || forks[0].Meta == nil || forks[0].Meta.SummaryFallback {
		t.Fatalf("fork files = %+v", forks)
	}
	if acprpc.ConversationExists(a.DataDir, res.Session) || !acprpc.ConversationExists(a.DataDir, prewarmSession) {
		t.Fatalf("after the read the fork conversation should be gone and the prewarm one kept")
	}
	if v := viewOf(t, pm, prewarm.ID); v.SummaryFallback {
		t.Fatalf("a restored fork marked the prewarm as summary fallback: %+v", v)
	}

	c2 := originRepo.Commit(t, prewarm.Branch, "README.md", "v2")
	prewarmCwd := sessionCwd(t, src.Path)
	res2, err := r.Read(ctx, req)
	if err != nil || res2.Facts != "the entry point is main.go" {
		t.Fatalf("incremental agy read = %+v, %v", res2, err)
	}
	if v := viewOf(t, pm, prewarm.ID); v.SummaryFallback {
		t.Fatalf("an incremental fork across %s marked the prewarm as summary fallback: %+v", c2, v)
	}
	var incFork *sessions.File
	for _, f := range forksOf(t, lookupDir) {
		if f.ID == res2.Session {
			incFork = f
		}
	}
	if incFork == nil || incFork.ParentSession != prewarmSession {
		t.Fatalf("incremental agy fork = %+v, want parent %s", incFork, prewarmSession)
	}
	forkCwd := sessionCwd(t, incFork.Path)
	if forkCwd != prewarmCwd {
		t.Fatalf("incremental agy fork cwd = %q, want stable prewarm cwd %q", forkCwd, prewarmCwd)
	}
	gotReadme, err := os.ReadFile(filepath.Join(forkCwd, "README.md"))
	if err != nil || string(gotReadme) != "v2" {
		t.Fatalf("incremental agy fork worktree README.md = %q, %v; want v2 at %s", gotReadme, err, c2)
	}

	db := filepath.Join(a.DataDir, acprpc.AppDataDir, "conversations", prewarmSession+".db")
	if err := os.WriteFile(db, []byte("not a database"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = r.Read(ctx, req)
	if err != nil || res.Facts != "the entry point is main.go" {
		t.Fatalf("summary fallback read = %+v, %v", res, err)
	}
	if v := viewOf(t, pm, prewarm.ID); v.State != "ready" || !v.SummaryFallback {
		t.Fatalf("after a fork that fell back to the summary: %+v", v)
	}

	t.Setenv("FAKE_ACP_VERSION", "9.9.9")
	if v := viewOf(t, pm, prewarm.ID); !v.Stale || !strings.Contains(v.StaleReason, "agy settings changed") {
		t.Fatalf("after an agy upgrade: stale %v %q", v.Stale, v.StaleReason)
	}

	if err := os.Remove(db); err != nil {
		t.Fatal(err)
	}
	v = viewOf(t, pm, prewarm.ID)
	if v.State != "failed" || v.Error == nil || *v.Error != "agy conversation "+prewarmSession+" is gone; rewarm the prewarm" {
		t.Fatalf("after the prewarm conversation was deleted: %+v", v)
	}
	var rejected *RejectedError
	if _, err := r.Read(ctx, req); !errors.As(err, &rejected) || rejected.Reason != PrewarmNotReady {
		t.Fatalf("read of a prewarm whose conversation is gone = %v, want prewarm not ready", err)
	}
}
