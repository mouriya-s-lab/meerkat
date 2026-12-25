package proxy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mouriya-s-lab/meerkat/packages/acprpc"
	"github.com/mouriya-s-lab/meerkat/packages/agentrpc"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/bases"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/checkout"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/checkout/origintest"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/config/configtest"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/mcptools"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/sessions"
)

func viewOf(t *testing.T, bm *bases.Manager, id string) bases.View {
	t.Helper()
	views, err := bm.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range views {
		if v.ID == id {
			return v
		}
	}
	t.Fatalf("no base %s in %+v", id, views)
	return bases.View{}
}

func forksOf(t *testing.T, dir string) []*sessions.File {
	t.Helper()
	files, err := sessions.Matching(dir, func(*sessions.Meta) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestAgyBaseWarmsForksAndInvalidates(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_ACP", "1")
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	cfg := configtest.AgyBases(t, exe)
	cfg.Runtime.Agy.AllowSummaryFallback = true
	route := cfg.Routes[0]
	base, ok := cfg.Base(config.BaseID(route.Guardian, route.Repo, configtest.AgyModel))
	if !ok {
		t.Fatalf("no agy base for %s in %+v", route.Repo, cfg.Bases)
	}
	originRepo := origintest.New(t, origintest.Redirect(t), base.Repo)
	originRepo.Commit(t, base.Branch, "README.md", "v1")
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
	bm := bases.New(ctx, cfg, reg, checkout.New(cfg.Runtime.CheckoutsDir))
	defer bm.Wait()

	t.Setenv("FAKE_ACP_PLAN", "mcp:meerkat_base_ready")
	t.Setenv("FAKE_ACP_GOALS", "meerkat_base_ready")
	t.Setenv("FAKE_ACP_ARGS", `{"summary":"main.go starts the server"}`)
	if err := bm.Rewarm(base.ID); err != nil {
		t.Fatal(err)
	}
	bm.Wait()
	v := viewOf(t, bm, base.ID)
	if v.State != "ready" || v.Session == nil || v.Stale || v.ForkDegraded {
		t.Fatalf("after the warm: %+v (lastWarm %+v, staleReason %q)", v, v.LastWarm, v.StaleReason)
	}
	baseSession := *v.Session
	src, err := bm.ForkSource(base.ID)
	if err != nil || src == nil || src.Meta == nil || src.Meta.Fingerprint == nil || len(src.Meta.Fingerprint.RuntimeSettingsSha256) != 64 {
		t.Fatalf("fork source = %+v, %v", src, err)
	}

	t.Setenv("FAKE_ACP_PLAN", "mcp:meerkat_return_facts")
	t.Setenv("FAKE_ACP_GOALS", "meerkat_return_facts")
	t.Setenv("FAKE_ACP_ARGS", `{"facts":"the entry point is main.go"}`)
	r := New(cfg, reg, bm)
	req := Request{Seat: "s", Model: configtest.AgyModel, Repo: route.Repo, Question: "where is the entry point?", Agenda: "o/a#1"}
	res, err := r.Read(ctx, req)
	if err != nil || res.Facts != "the entry point is main.go" {
		t.Fatalf("read = %+v, %v", res, err)
	}
	proxyDir := filepath.Join(cfg.Runtime.SessionsDir, "proxy", base.ID)
	forks := forksOf(t, proxyDir)
	if len(forks) != 1 || forks[0].ID != res.Session || forks[0].ParentSession == "" || forks[0].Meta == nil || forks[0].Meta.ForkDegraded {
		t.Fatalf("fork files = %+v", forks)
	}
	if acprpc.ConversationExists(a.DataDir, res.Session) || !acprpc.ConversationExists(a.DataDir, baseSession) {
		t.Fatalf("after the read the fork conversation should be gone and the base one kept")
	}
	if v := viewOf(t, bm, base.ID); v.ForkDegraded {
		t.Fatalf("a restored fork marked the base degraded: %+v", v)
	}

	c2 := originRepo.Commit(t, base.Branch, "README.md", "v2")
	baseCwd := sessionCwd(t, src.Path)
	res2, err := r.Read(ctx, req)
	if err != nil || res2.Facts != "the entry point is main.go" {
		t.Fatalf("incremental agy read = %+v, %v", res2, err)
	}
	if v := viewOf(t, bm, base.ID); v.ForkDegraded {
		t.Fatalf("an incremental fork across %s marked the base degraded: %+v", c2, v)
	}
	var incFork *sessions.File
	for _, f := range forksOf(t, proxyDir) {
		if f.ID == res2.Session {
			incFork = f
		}
	}
	if incFork == nil || incFork.ParentSession != baseSession {
		t.Fatalf("incremental agy fork = %+v, want parent %s", incFork, baseSession)
	}
	forkCwd := sessionCwd(t, incFork.Path)
	if forkCwd != baseCwd {
		t.Fatalf("incremental agy fork cwd = %q, want stable base cwd %q", forkCwd, baseCwd)
	}
	gotReadme, err := os.ReadFile(filepath.Join(forkCwd, "README.md"))
	if err != nil || string(gotReadme) != "v2" {
		t.Fatalf("incremental agy fork worktree README.md = %q, %v; want v2 at %s", gotReadme, err, c2)
	}

	db := filepath.Join(a.DataDir, acprpc.AppDataDir, "conversations", baseSession+".db")
	if err := os.WriteFile(db, []byte("not a database"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = r.Read(ctx, req)
	if err != nil || res.Facts != "the entry point is main.go" {
		t.Fatalf("degraded read = %+v, %v", res, err)
	}
	if v := viewOf(t, bm, base.ID); v.State != "ready" || !v.ForkDegraded {
		t.Fatalf("after a fork that fell back to the summary: %+v", v)
	}

	t.Setenv("FAKE_ACP_VERSION", "9.9.9")
	if v := viewOf(t, bm, base.ID); !v.Stale || !strings.Contains(v.StaleReason, "agy settings changed") {
		t.Fatalf("after an agy upgrade: stale %v %q", v.Stale, v.StaleReason)
	}

	if err := os.Remove(db); err != nil {
		t.Fatal(err)
	}
	v = viewOf(t, bm, base.ID)
	if v.State != "failed" || v.Error == nil || *v.Error != "agy conversation "+baseSession+" is gone; rewarm the base" {
		t.Fatalf("after the base conversation was deleted: %+v", v)
	}
	var rejected *RejectedError
	if _, err := r.Read(ctx, req); !errors.As(err, &rejected) || rejected.Reason != BaseNotReady {
		t.Fatalf("read of a base whose conversation is gone = %v, want base not ready", err)
	}
}
