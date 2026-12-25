package bases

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

	"github.com/mouriya-s-lab/meerkat/packages/omprpc/fakeomp"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/checkout"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/checkout/origintest"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/config/configtest"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/sessions"
)

func TestMain(m *testing.M) {
	if os.Getenv("FAKE_OMP_PLAN") != "" {
		os.Exit(fakeomp.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

func TestEvaluateFreshness(t *testing.T) {
	rec := &sessions.Fingerprint{Model: "m1", PromptSha256: "p1", Tools: "read,meerkat_base_ready,meerkat_return_facts", RuntimeSettingsSha256: "s1", Commit: "1a2b3c4d5e"}
	same := sessions.Fingerprint{Model: "m1", PromptSha256: "p1", Tools: "read,meerkat_base_ready,meerkat_return_facts", RuntimeSettingsSha256: "s1"}
	agyRec := &sessions.Fingerprint{Model: "agy/m:high", PromptSha256: "p1", Tools: same.Tools, RuntimeSettingsSha256: "a1", Commit: "1a2b3c4d5e"}
	inc := config.Runtime{}.IncrementalConfig()
	cases := []struct {
		name          string
		rec           *sessions.Fingerprint
		current       sessions.Fingerprint
		head          string
		headErr       error
		delta         *DeltaView
		reload        *ReloadView
		wantFreshness Freshness
		wantReason    string
	}{
		{"unchanged", rec, same, "1a2b3c4d5e", nil, nil, nil, FreshnessFresh, ""},
		{"branch moved within threshold", rec, same, "5d6e7f8a9b", nil, &DeltaView{Synced: true, CommitsBehind: 2, ChangedFiles: 3}, &ReloadView{BaseReadBytes: 1000, ForkSamples: 2, AvgReloadRatio: 0.2}, FreshnessIncremental, "branch main moved 1a2b3c4 -> 5d6e7f8"},
		{"branch moved with zero base read bytes", rec, same, "5d6e7f8a9b", nil, &DeltaView{Synced: true, CommitsBehind: 1, ChangedFiles: 1}, &ReloadView{BaseReadBytes: 0, ForkSamples: 2}, FreshnessIncremental, "branch main moved 1a2b3c4 -> 5d6e7f8"},
		{"reload ratio reached threshold", rec, same, "5d6e7f8a9b", nil, &DeltaView{Synced: true, CommitsBehind: 2, ChangedFiles: 3}, &ReloadView{BaseReadBytes: 1000, ForkSamples: 2, AvgReloadRatio: 0.4, MaxReloadRatio: 0.5}, FreshnessRewarmRecommended, "read reload ratio 40% reached threshold 35%"},
		{"branch diverged", rec, same, "5d6e7f8a9b", nil, &DeltaView{Synced: true, Diverged: true}, nil, FreshnessRewarmRecommended, "branch main diverged 1a2b3c4 -> 5d6e7f8"},
		{"changed files exceed limit", rec, same, "5d6e7f8a9b", nil, &DeltaView{Synced: true, CommitsBehind: 5, ChangedFiles: 250}, nil, FreshnessRewarmRecommended, "changed files 250 exceed limit 200"},
		{"tools changed and branch moved", rec,
			sessions.Fingerprint{Model: "m1", PromptSha256: "p1", Tools: "read,grep,meerkat_base_ready,meerkat_return_facts", RuntimeSettingsSha256: "s1"},
			"5d6e7f8a9b", nil, nil, nil, FreshnessStale,
			"tools changed read,meerkat_base_ready,meerkat_return_facts -> read,grep,meerkat_base_ready,meerkat_return_facts; branch main moved 1a2b3c4 -> 5d6e7f8"},
		{"prompt changed", rec, sessions.Fingerprint{Model: "m1", PromptSha256: "p2", Tools: same.Tools, RuntimeSettingsSha256: "s1"}, "1a2b3c4d5e", nil, nil, nil, FreshnessStale, "system prompt changed"},
		{"model changed", rec, sessions.Fingerprint{Model: "m2", PromptSha256: "p1", Tools: same.Tools, RuntimeSettingsSha256: "s1"}, "1a2b3c4d5e", nil, nil, nil, FreshnessStale, "model changed m1 -> m2"},
		{"omp settings changed", rec, sessions.Fingerprint{Model: "m1", PromptSha256: "p1", Tools: same.Tools, RuntimeSettingsSha256: "s2"}, "1a2b3c4d5e", nil, nil, nil, FreshnessStale, "omp settings changed"},
		{"prompt and omp settings changed, branch moved", rec, sessions.Fingerprint{Model: "m1", PromptSha256: "p2", Tools: same.Tools, RuntimeSettingsSha256: "s2"}, "5d6e7f8a9b", nil, nil, nil, FreshnessStale,
			"system prompt changed; omp settings changed; branch main moved 1a2b3c4 -> 5d6e7f8"},
		{"record without omp settings", &sessions.Fingerprint{Model: "m1", PromptSha256: "p1", Tools: same.Tools, Commit: "1a2b3c4d5e"}, same, "1a2b3c4d5e", nil, nil, nil, FreshnessStale, "omp settings changed"},
		{"remote check failed alone", rec, same, "", errors.New("exit status 128"), nil, nil, FreshnessFresh, "remote check failed: exit status 128"},
		{"remote failed with prompt change", rec, sessions.Fingerprint{Model: "m1", PromptSha256: "p2", Tools: same.Tools, RuntimeSettingsSha256: "s1"}, "", errors.New("offline"), nil, nil, FreshnessStale,
			"system prompt changed; remote check failed: offline"},
		{"no fingerprint", nil, same, "1a2b3c4d5e", nil, nil, nil, FreshnessStale, "no fingerprint recorded"},
		{"agy settings changed", agyRec, sessions.Fingerprint{Model: "agy/m:high", PromptSha256: "p1", Tools: same.Tools, RuntimeSettingsSha256: "a2"}, "1a2b3c4d5e", nil, nil, nil, FreshnessStale, "agy settings changed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, reason := EvaluateFreshness(c.rec, c.current, "main", c.head, c.headErr, c.delta, c.reload, inc)
			if f != c.wantFreshness || reason != c.wantReason {
				t.Fatalf("got (%q, %q), want (%q, %q)", f, reason, c.wantFreshness, c.wantReason)
			}
		})
	}
}

// TestOMPSettingsFingerprint follows a base through warm, restart, a settings change and a
// rewarm: the fingerprint a warm run records (currentFingerprint plus the commit, stored as JSON
// in the meerkat-meta entry) is compared with currentFingerprint over a temporary agent dir.
func TestOMPSettingsFingerprint(t *testing.T) {
	dir := t.TempDir()
	agentDir := filepath.Join(dir, "omp")
	prompt := filepath.Join(dir, "prompt.md")
	settings := filepath.Join(agentDir, "config.yml")
	writeFile(t, prompt, "you guard the repository\n")
	writeFile(t, settings, "defaultThinkingLevel: high\n")
	m := &Manager{cfg: &config.Config{Runtime: config.Runtime{OMP: config.OMP{AgentDir: agentDir}}}}
	noAgy := func() (string, error) { return "", errors.New("no agy") }
	b := config.Base{ID: "g.o__r.m", Guardian: "g", Repo: "o/r", Branch: "main", Model: "p/m"}
	g := config.Guardian{ID: "g", Prompt: prompt, Tools: []string{"read"}}
	const commit = "1a2b3c4d5e"

	// warm records what run() records: the current fingerprint plus the checked-out commit,
	// round-tripped through the session file's JSON.
	warm := func() *sessions.Fingerprint {
		t.Helper()
		fp, err := m.currentFingerprint(b, g, noAgy)
		if err != nil {
			t.Fatal(err)
		}
		fp.Commit = commit
		return roundTrip(t, fp)
	}
	compare := func(rec *sessions.Fingerprint) (bool, string) {
		t.Helper()
		current, err := m.currentFingerprint(b, g, noAgy)
		if err != nil {
			t.Fatal(err)
		}
		f, reason := EvaluateFreshness(rec, current, b.Branch, commit, nil, nil, nil, config.Runtime{}.IncrementalConfig())
		return f == FreshnessStale || f == FreshnessRewarmRecommended, reason
	}

	rec := warm()
	if len(rec.RuntimeSettingsSha256) != 64 {
		t.Fatalf("recorded runtimeSettingsSha256 = %q", rec.RuntimeSettingsSha256)
	}
	if stale, reason := compare(rec); stale || reason != "" {
		t.Fatalf("same settings: got (%v, %q), want (false, \"\")", stale, reason)
	}

	writeFile(t, settings, "defaultThinkingLevel: medium\n")
	if stale, reason := compare(rec); !stale || !strings.Contains(reason, "omp settings changed") {
		t.Fatalf("changed settings: got (%v, %q), want stale with %q", stale, reason, "omp settings changed")
	}

	var old sessions.Fingerprint
	legacy := `{"model":"p/m","promptSha256":"` + rec.PromptSha256 + `","tools":"` + rec.Tools + `","commit":"` + commit + `"}`
	if err := json.Unmarshal([]byte(legacy), &old); err != nil {
		t.Fatal(err)
	}
	if stale, reason := compare(&old); !stale || !strings.Contains(reason, "omp settings changed") {
		t.Fatalf("record without the settings hash: got (%v, %q), want stale with %q", stale, reason, "omp settings changed")
	}

	var written sessions.Fingerprint
	legacyHash := `{"model":"p/m","promptSha256":"` + rec.PromptSha256 + `","tools":"` + rec.Tools + `","ompSettingsSha256":"` + rec.RuntimeSettingsSha256 + `","commit":"` + commit + `"}`
	if err := json.Unmarshal([]byte(legacyHash), &written); err != nil {
		t.Fatal(err)
	}
	if written.RuntimeSettingsSha256 != rec.RuntimeSettingsSha256 {
		t.Fatalf("a record written as ompSettingsSha256 read back %q, want %q", written.RuntimeSettingsSha256, rec.RuntimeSettingsSha256)
	}

	rewarmed := warm()
	if rewarmed.RuntimeSettingsSha256 == rec.RuntimeSettingsSha256 {
		t.Fatalf("rewarm recorded the old settings hash %q", rec.RuntimeSettingsSha256)
	}
	if stale, reason := compare(rewarmed); stale || reason != "" {
		t.Fatalf("after rewarm: got (%v, %q), want (false, \"\")", stale, reason)
	}

	m.cfg.Runtime.OMP.Extensions = []string{"/ext/omp-pool-router.ts"}
	if stale, reason := compare(rewarmed); !stale || !strings.Contains(reason, "omp settings changed") {
		t.Fatalf("added extension: got (%v, %q), want stale with %q", stale, reason, "omp settings changed")
	}
	withExt := warm()
	if stale, reason := compare(withExt); stale || reason != "" {
		t.Fatalf("after rewarm with extension: got (%v, %q), want (false, \"\")", stale, reason)
	}

	m.cfg.Runtime.OMP.Extensions = []string{"/ext/omp-pool-router.ts", "/ext/audit.ts"}
	if stale, reason := compare(withExt); !stale || !strings.Contains(reason, "omp settings changed") {
		t.Fatalf("changed extensions: got (%v, %q), want stale with %q", stale, reason, "omp settings changed")
	}

	m.cfg.Runtime.OMP.Extensions = nil
	if stale, reason := compare(withExt); !stale || !strings.Contains(reason, "omp settings changed") {
		t.Fatalf("removed extensions: got (%v, %q), want stale with %q", stale, reason, "omp settings changed")
	}
	if stale, reason := compare(rewarmed); stale || reason != "" {
		t.Fatalf("restored no extensions: got (%v, %q), want (false, \"\")", stale, reason)
	}
}

func TestCurrentFingerprintWithoutOMPSettings(t *testing.T) {
	dir := t.TempDir()
	prompt := filepath.Join(dir, "prompt.md")
	writeFile(t, prompt, "you guard the repository\n")
	m := &Manager{cfg: &config.Config{Runtime: config.Runtime{OMP: config.OMP{AgentDir: filepath.Join(dir, "omp")}}}}
	_, err := m.currentFingerprint(config.Base{Model: "p/m"}, config.Guardian{Prompt: prompt}, nil)
	if !errors.Is(err, os.ErrNotExist) || !strings.HasPrefix(err.Error(), "omp settings: ") {
		t.Fatalf("err = %v, want omp settings: <not exist>", err)
	}
}

func roundTrip(t *testing.T, fp sessions.Fingerprint) *sessions.Fingerprint {
	t.Helper()
	data, err := json.Marshal(sessions.Meta{Kind: sessions.KindBase, Fingerprint: &fp})
	if err != nil {
		t.Fatal(err)
	}
	var meta sessions.Meta
	if err := json.Unmarshal(data, &meta); err != nil {
		t.Fatal(err)
	}
	return meta.Fingerprint
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFailedRewarmBeforeOMPShowsInLastWarm(t *testing.T) {
	m := newTestManager(t, t.TempDir())
	writeSession(t, m, "ready-1", readyStarted, readyAt)
	before := time.Now().UTC()
	if err := m.Rewarm(testBase); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	v := listOne(t, m)
	if v.State != "ready" || v.Session == nil || *v.Session != "ready-1" {
		t.Fatalf("view = %+v, want the old session still serving", v)
	}
	if v.LastWarm == nil || v.LastWarm.Outcome != WarmFailed || v.LastWarm.At.Before(before) ||
		v.LastWarm.Error == nil || !strings.Contains(*v.LastWarm.Error, "git clone") {
		t.Fatalf("lastWarm = %s, want the rewarm that failed in git clone", lastWarmJSON(t, v))
	}
}

const testBase = "g.o__r.m"

// newTestManager is a Manager over one base whose session directory is under a temp root.
// The omp agent dir holds the config.yml that the fingerprint hashes, so List can read it.
func newTestManager(t *testing.T, root string) *Manager {
	t.Helper()
	origintest.Redirect(t)
	prompt := filepath.Join(root, "prompt.md")
	if err := os.WriteFile(prompt, []byte("prompt"), 0o644); err != nil {
		t.Fatal(err)
	}
	agentDir := filepath.Join(root, "omp")
	writeFile(t, filepath.Join(agentDir, "config.yml"), "defaultThinkingLevel: high\n")
	cfg := &config.Config{
		Runtime:   config.Runtime{SessionsDir: filepath.Join(root, "sessions"), MaxConcurrentWarmups: 1, OMP: config.OMP{AgentDir: agentDir}},
		Guardians: []config.Guardian{{ID: "g", Prompt: prompt}},
		Bases:     []config.Base{{ID: testBase, Guardian: "g", Repo: "o/r", Branch: "main", Model: "m"}},
		Goals:     config.Goals{Base: config.Goal{Tools: []string{"meerkat_base_ready"}}},
	}
	return New(context.Background(), cfg, sessions.NewRegistry(config.LaunchLink{}, sessions.Runners{}), checkout.New(filepath.Join(root, "checkouts")))
}

type warmRig struct {
	m     *Manager
	cfg   *config.Config
	code  *origintest.Repo
	ready chan string
}

func newWarmRig(t *testing.T, ctx context.Context, plan string) warmRig {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_OMP_PLAN", plan)
	cfg := configtest.Example(t, exe)
	git := origintest.Redirect(t)
	rig := warmRig{cfg: cfg, ready: make(chan string, 8)}
	for _, b := range cfg.Bases {
		o := origintest.New(t, git, b.Repo)
		o.Commit(t, b.Branch, "README.md", b.Repo+" v1")
		if b.ID == cfg.Bases[0].ID {
			rig.code = o
		}
	}
	rig.m = New(ctx, cfg, sessions.NewRegistry(cfg.LaunchLink, sessions.Runners{OMP: sessions.OMPRunner(cfg.Runtime.OMP)}), checkout.New(cfg.Runtime.CheckoutsDir))
	rig.m.OnReady(func(b config.Base) { rig.ready <- b.ID })
	return rig
}

func (r warmRig) awaitReady(t *testing.T, id string) {
	t.Helper()
	select {
	case got := <-r.ready:
		if got != id {
			t.Fatalf("ready %s, want %s", got, id)
		}
	case <-time.After(30 * time.Second):
		t.Fatalf("base %s not ready", id)
	}
}

func (r warmRig) forkWorkspace(t *testing.T, b config.Base) (ForkWorkspace, func(), string) {
	t.Helper()
	src, err := r.m.ForkSource(b.ID)
	if err != nil || src == nil {
		t.Fatalf("ForkSource(%s) = %v, %v", b.ID, src, err)
	}
	ws, release, err := r.m.ForkWorkspace(context.Background(), b, src)
	if err != nil {
		t.Fatal(err)
	}
	readme, err := os.ReadFile(filepath.Join(ws.Dir, "README.md"))
	if err != nil {
		release()
		t.Fatal(err)
	}
	return ws, release, string(readme)
}

func TestWarmForksFromTheReadyCommitAndPrunesOldTrees(t *testing.T) {
	rig := newWarmRig(t, context.Background(), "goal")
	if len(rig.cfg.Bases) != 2 {
		t.Fatalf("example bases = %+v", rig.cfg.Bases)
	}
	if err := rig.m.WarmMissing(); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for range rig.cfg.Bases {
		select {
		case id := <-rig.ready:
			seen[id] = true
		case <-time.After(30 * time.Second):
			t.Fatalf("ready = %v, want every base", seen)
		}
	}
	code := rig.cfg.Bases[0]
	oldWS, releaseOld, readme := rig.forkWorkspace(t, code)
	releaseOld()
	if oldWS.Delta.Kind != checkout.DeltaClean || readme != code.Repo+" v1" {
		t.Fatalf("clean fork = %+v, readme = %q", oldWS, readme)
	}

	c2 := rig.code.Commit(t, code.Branch, "README.md", code.Repo+" v2")
	incWS, releaseInc, incReadme := rig.forkWorkspace(t, code)
	releaseInc()
	if incWS.Dir != oldWS.Dir || incWS.Delta.Kind != checkout.DeltaBehind || incWS.Delta.CommitsBehind != 1 || incWS.Delta.HeadCommit != c2 || incReadme != code.Repo+" v2" {
		t.Fatalf("incremental fork = %+v (oldDir %s), readme = %q", incWS, oldWS.Dir, incReadme)
	}

	if err := rig.m.Rewarm(code.ID); err != nil {
		t.Fatal(err)
	}
	rig.awaitReady(t, code.ID)
	src, err := rig.m.ForkSource(code.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fp := recorded(src); fp == nil || fp.Commit != c2 {
		t.Fatalf("rewarmed fingerprint = %+v, want commit %s", fp, c2)
	}
	newWS, releaseNew, readme := rig.forkWorkspace(t, code)
	releaseNew()
	if newWS.Dir != oldWS.Dir || newWS.Delta.Kind != checkout.DeltaClean || readme != code.Repo+" v2" {
		t.Fatalf("fork after rewarm = %+v reading %q, want stable clean tree %s reading v2", newWS, readme, oldWS.Dir)
	}
}

func TestForkWorkspaceReturnsSyncFailedWithoutHidingStaleBase(t *testing.T) {
	rig := newWarmRig(t, context.Background(), "goal")
	if err := rig.m.WarmMissing(); err != nil {
		t.Fatal(err)
	}
	for range rig.cfg.Bases {
		select {
		case <-rig.ready:
		case <-time.After(30 * time.Second):
			t.Fatal("bases not ready")
		}
	}
	code := rig.cfg.Bases[0]
	src, err := rig.m.ForkSource(code.ID)
	if err != nil || src == nil {
		t.Fatalf("ForkSource = %v, %v", src, err)
	}
	baseCommit := recorded(src).Commit

	rig.code.RemoveBare(t)
	ws, release, err := rig.m.ForkWorkspace(context.Background(), code, src)
	if err != nil {
		t.Fatalf("ForkWorkspace when remote unreachable = %v, want DeltaSyncFailed", err)
	}
	defer release()
	if ws.Delta.Kind != checkout.DeltaSyncFailed || ws.Delta.BaseCommit != baseCommit || ws.Delta.HeadCommit != "" || ws.Delta.SyncError == "" {
		t.Fatalf("sync failed delta = %+v", ws.Delta)
	}
}

func TestForkWorkspaceReportsDivergedOnForcePush(t *testing.T) {
	rig := newWarmRig(t, context.Background(), "goal")
	if err := rig.m.WarmMissing(); err != nil {
		t.Fatal(err)
	}
	for range rig.cfg.Bases {
		select {
		case <-rig.ready:
		case <-time.After(30 * time.Second):
			t.Fatal("bases not ready")
		}
	}
	code := rig.cfg.Bases[0]
	src, err := rig.m.ForkSource(code.ID)
	if err != nil || src == nil {
		t.Fatalf("ForkSource = %v, %v", src, err)
	}
	cOrphan := rig.code.ForcePushOrphan(t, code.Branch, "README.md", "rewritten")
	ws, release, err := rig.m.ForkWorkspace(context.Background(), code, src)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if ws.Delta.Kind != checkout.DeltaDiverged || ws.Delta.HeadCommit != cOrphan || len(ws.Delta.Files) != 0 {
		t.Fatalf("diverged workspace = %+v", ws)
	}
}

func TestForkWorkspacePrunesIdleIntermediateTreesWhileKeepingLeasedAndBase(t *testing.T) {
	rig := newWarmRig(t, context.Background(), "goal")
	if err := rig.m.WarmMissing(); err != nil {
		t.Fatal(err)
	}
	for range rig.cfg.Bases {
		select {
		case <-rig.ready:
		case <-time.After(30 * time.Second):
			t.Fatal("bases not ready")
		}
	}
	code := rig.cfg.Bases[0]
	stableWS, relStable, _ := rig.forkWorkspace(t, code)
	defer relStable()

	rig.code.Commit(t, code.Branch, "README.md", code.Repo+" v2")
	midWS, relMid, midReadme := rig.forkWorkspace(t, code)
	if midWS.Dir == stableWS.Dir || midReadme != code.Repo+" v2" {
		t.Fatalf("concurrent mid fork = %+v (%q), want isolated overflow tree reading v2", midWS, midReadme)
	}

	rig.code.Commit(t, code.Branch, "README.md", code.Repo+" v3")
	latestWS, relLatest, latestReadme := rig.forkWorkspace(t, code)
	defer relLatest()
	if latestWS.Dir == stableWS.Dir || latestWS.Dir == midWS.Dir || latestReadme != code.Repo+" v3" {
		t.Fatalf("concurrent latest fork = %+v (%q), want isolated overflow tree reading v3", latestWS, latestReadme)
	}

	if _, err := os.Stat(midWS.Dir); err != nil {
		t.Fatalf("leased intermediate tree %s was removed prematurely: %v", midWS.Dir, err)
	}
	if _, err := os.Stat(stableWS.Dir); err != nil {
		t.Fatalf("stable base tree %s was removed: %v", stableWS.Dir, err)
	}

	relMid()
	if _, err := os.Stat(midWS.Dir); !os.IsNotExist(err) {
		t.Fatalf("released intermediate tree %s still exists (%v)", midWS.Dir, err)
	}
	if _, err := os.Stat(stableWS.Dir); err != nil {
		t.Fatalf("stable base tree %s was removed after release: %v", stableWS.Dir, err)
	}
	if _, err := os.Stat(latestWS.Dir); err != nil {
		t.Fatalf("latest head tree %s was removed after release: %v", latestWS.Dir, err)
	}
}

func TestCancelEndsRunningWarms(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rig := newWarmRig(t, ctx, "text,stall")
	if err := rig.m.WarmMissing(); err != nil {
		t.Fatal(err)
	}
	for _, b := range rig.cfg.Bases {
		for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			files, _ := filepath.Glob(filepath.Join(rig.m.Dir(b.ID), "*.jsonl"))
			if len(files) > 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("base %s never started its session", b.ID)
			}
		}
	}
	cancel()
	done := make(chan struct{})
	go func() {
		rig.m.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("warm runs still running 10s after cancel")
	}
	for _, v := range listAll(t, rig.m) {
		if v.State != "failed" || v.LastWarm == nil || v.LastWarm.Outcome != WarmFailed {
			t.Fatalf("view after cancel = %+v", v)
		}
	}
	if err := rig.m.Rewarm(rig.cfg.Bases[0].ID); !errors.Is(err, context.Canceled) {
		t.Fatalf("Rewarm after cancel = %v, want context.Canceled", err)
	}
}

func listAll(t *testing.T, m *Manager) []View {
	t.Helper()
	views, err := m.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return views
}

// writeSession writes a base session file started at started; readyAt, when non-zero, is the
// time of its successful meerkat_base_ready result.
func writeSession(t *testing.T, m *Manager, id string, started, readyAt time.Time) string {
	t.Helper()
	dir := m.Dir(testBase)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	ts := func(at time.Time) string { return at.UTC().Format(time.RFC3339Nano) }
	body := fmt.Sprintf(`{"type":"session","version":3,"id":%q,"timestamp":%q,"cwd":"/c"}`+"\n", id, ts(started)) +
		fmt.Sprintf(`{"type":"custom","customType":"meerkat-meta","data":{"kind":"base","base":%q,"model":"m"},"id":"x","timestamp":%q}`+"\n", testBase, ts(started.Add(time.Second)))
	if !readyAt.IsZero() {
		body += fmt.Sprintf(`{"type":"message","id":"y","timestamp":%q,"message":{"role":"toolResult","toolName":"meerkat_base_ready","isError":false}}`+"\n", ts(readyAt))
	}
	path := filepath.Join(dir, id+".jsonl")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// writeFailure writes the failure record Registry.Run leaves beside a failed session file.
func writeFailure(t *testing.T, sessionFile, reason string, at time.Time) {
	t.Helper()
	b, err := json.Marshal(map[string]any{"reason": reason, "at": at})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sessions.FailurePath(sessionFile), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func listOne(t *testing.T, m *Manager) View {
	t.Helper()
	views, err := m.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(views) != 1 {
		t.Fatalf("views = %+v", views)
	}
	return views[0]
}

func lastWarmJSON(t *testing.T, v View) string {
	t.Helper()
	b, err := json.Marshal(v.LastWarm)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

var (
	readyStarted = time.Date(2026, 11, 7, 15, 10, 0, 0, time.UTC)
	readyAt      = time.Date(2026, 11, 7, 15, 14, 20, 137e6, time.UTC)
)

// (a) Only a ready session: the last warm is done at warmedAt.
func TestLastWarmReadyOnly(t *testing.T) {
	m := newTestManager(t, t.TempDir())
	writeSession(t, m, "ready-1", readyStarted, readyAt)
	v := listOne(t, m)
	if v.State != "ready" || v.Session == nil || *v.Session != "ready-1" || v.WarmedAt == nil || v.Error != nil {
		t.Fatalf("view = %+v", v)
	}
	if v.LastWarm == nil || v.LastWarm.Outcome != WarmDone || !v.LastWarm.At.Equal(*v.WarmedAt) || v.LastWarm.Error != nil {
		t.Fatalf("lastWarm = %+v", v.LastWarm)
	}
	if got, want := lastWarmJSON(t, v), `{"at":"2026-11-07T15:14:20.137Z","outcome":"done","error":null}`; got != want {
		t.Fatalf("lastWarm json = %s, want %s", got, want)
	}
}

// (b) A rewarm that failed after the ready session: the base still serves the old session and
// the last warm is the failure, with the record's reason and time.
func TestLastWarmFailedRewarm(t *testing.T) {
	root := t.TempDir()
	m := newTestManager(t, root)
	writeSession(t, m, "ready-1", readyStarted, readyAt)
	failed := writeSession(t, m, "rewarm-1", time.Date(2026, 11, 7, 16, 46, 58, 0, time.UTC), time.Time{})
	writeFailure(t, failed, "session timeout after 300s", time.Date(2026, 11, 7, 16, 51, 58, 0, time.UTC))
	assertFailedRewarm(t, listOne(t, m))
}

func assertFailedRewarm(t *testing.T, v View) {
	t.Helper()
	if v.State != "ready" || v.Session == nil || *v.Session != "ready-1" ||
		v.WarmedAt == nil || !v.WarmedAt.Equal(readyAt) || v.Error != nil {
		t.Fatalf("view = %+v", v)
	}
	failedAt := time.Date(2026, 11, 7, 16, 51, 58, 0, time.UTC)
	if v.LastWarm == nil || v.LastWarm.Outcome != WarmFailed || !v.LastWarm.At.Equal(failedAt) ||
		v.LastWarm.Error == nil || *v.LastWarm.Error != "session timeout after 300s" {
		t.Fatalf("lastWarm = %+v", v.LastWarm)
	}
	if got, want := lastWarmJSON(t, v), `{"at":"2026-11-07T16:51:58Z","outcome":"failed","error":"session timeout after 300s"}`; got != want {
		t.Fatalf("lastWarm json = %s, want %s", got, want)
	}
}

// (c) A failure recorded before the ready session: the last warm is the ready one.
func TestLastWarmFailureBeforeReady(t *testing.T) {
	m := newTestManager(t, t.TempDir())
	failed := writeSession(t, m, "warm-0", time.Date(2026, 11, 7, 14, 0, 0, 0, time.UTC), time.Time{})
	writeFailure(t, failed, "omp exited", time.Date(2026, 11, 7, 14, 5, 0, 0, time.UTC))
	writeSession(t, m, "ready-1", readyStarted, readyAt)
	v := listOne(t, m)
	if v.State != "ready" || v.Session == nil || *v.Session != "ready-1" || v.WarmedAt == nil || v.Error != nil {
		t.Fatalf("view = %+v", v)
	}
	if v.LastWarm == nil || v.LastWarm.Outcome != WarmDone || !v.LastWarm.At.Equal(*v.WarmedAt) || v.LastWarm.Error != nil {
		t.Fatalf("lastWarm = %+v", v.LastWarm)
	}
}

// (d) A new Manager over the same directory (a restarted program) reports the failed rewarm
// from the record on disk.
func TestLastWarmFailedRewarmAfterRestart(t *testing.T) {
	root := t.TempDir()
	m := newTestManager(t, root)
	writeSession(t, m, "ready-1", readyStarted, readyAt)
	failed := writeSession(t, m, "rewarm-1", time.Date(2026, 11, 7, 16, 46, 58, 0, time.UTC), time.Time{})
	writeFailure(t, failed, "session timeout after 300s", time.Date(2026, 11, 7, 16, 51, 58, 0, time.UTC))
	assertFailedRewarm(t, listOne(t, m))
	assertFailedRewarm(t, listOne(t, newTestManager(t, root)))
}

func writeReadSession(t *testing.T, path, id, parent string, started time.Time, metaJSON string, readText string, goalTool string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	ts := func(at time.Time) string { return at.UTC().Format(time.RFC3339Nano) }
	parentField := ""
	if parent != "" {
		parentField = fmt.Sprintf(`,"parentSession":%q`, parent)
	}
	var lines []string
	lines = append(lines, fmt.Sprintf(`{"type":"session","version":3,"id":%q,"timestamp":%q,"cwd":"/c"%s}`, id, ts(started), parentField))
	if metaJSON != "" {
		lines = append(lines, fmt.Sprintf(`{"type":"custom","customType":"meerkat-meta","data":%s,"id":"m1","timestamp":%q}`, metaJSON, ts(started.Add(time.Second))))
	}
	if readText != "" {
		lines = append(lines, fmt.Sprintf(`{"type":"message","id":"r1","timestamp":%q,"message":{"role":"toolResult","toolName":"read","isError":false,"content":[{"type":"text","text":%q}]}}`, ts(started.Add(2*time.Second)), readText))
	}
	lines = append(lines, fmt.Sprintf(`{"type":"message","id":"a1","timestamp":%q,"message":{"role":"assistant","usage":{"input":10,"cacheRead":90,"cacheWrite":0}}}`, ts(started.Add(3*time.Second))))
	if goalTool != "" {
		lines = append(lines, fmt.Sprintf(`{"type":"message","id":"g1","timestamp":%q,"message":{"role":"toolResult","toolName":%q,"isError":false}}`, ts(started.Add(4*time.Second)), goalTool))
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestListBasesFreshnessReloadRatioAndAutoRewarm(t *testing.T) {
	rig := newWarmRig(t, context.Background(), "goal")
	code := rig.cfg.Bases[0]
	if err := rig.m.WarmMissing(); err != nil {
		t.Fatal(err)
	}
	for range rig.cfg.Bases {
		select {
		case <-rig.ready:
		case <-time.After(30 * time.Second):
			t.Fatal("bases not ready")
		}
	}

	src, err := rig.m.ForkSource(code.ID)
	if err != nil || src == nil {
		t.Fatalf("ForkSource = %v, %v", src, err)
	}
	baseFP := recorded(src)
	baseMetaBytes, _ := json.Marshal(sessions.Meta{Kind: sessions.KindBase, Base: code.ID, Model: code.Model, Fingerprint: baseFP})
	baseID := "base-with-read"
	writeReadSession(t, filepath.Join(rig.m.Dir(code.ID), "z-base.jsonl"), baseID, "", src.StartedAt.Add(time.Millisecond), string(baseMetaBytes), strings.Repeat("b", 1000), "meerkat_base_ready")

	findCode := func() View {
		t.Helper()
		for _, v := range listAll(t, rig.m) {
			if v.ID == code.ID {
				return v
			}
		}
		t.Fatalf("missing view for %s", code.ID)
		return View{}
	}

	v := findCode()
	if v.Freshness != FreshnessFresh || v.Stale || v.Reload == nil || v.Reload.BaseReadBytes != 1000 || v.Reload.ForkSamples != 0 {
		t.Fatalf("fresh view = %+v, reload=%+v", v, v.Reload)
	}

	c2 := rig.code.Commit(t, code.Branch, "README.md", code.Repo+" v2")
	rig.m.co = checkout.New(rig.cfg.Runtime.CheckoutsDir)
	v = findCode()
	if v.Freshness != FreshnessIncremental || v.Stale || v.Delta == nil || v.Delta.HeadCommit != c2 || v.Delta.Synced {
		t.Fatalf("unsynced incremental view = %+v, delta=%+v", v, v.Delta)
	}

	ws, rel, err := rig.m.ForkWorkspace(context.Background(), code, func() *sessions.File { s, _ := rig.m.ForkSource(code.ID); return s }())
	if err != nil {
		t.Fatal(err)
	}
	rel()
	if ws.Delta.Kind != checkout.DeltaBehind || ws.Delta.CommitsBehind != 1 {
		t.Fatalf("ws = %+v", ws)
	}

	proxyDir := filepath.Join(rig.cfg.Runtime.SessionsDir, "proxy", code.ID)
	writeReadSession(t, filepath.Join(proxyDir, "f1.jsonl"), "f1", baseID, src.StartedAt.Add(2*time.Millisecond), `{"kind":"proxy","base":"`+code.ID+`","model":"`+code.Model+`"}`, strings.Repeat("x", 200), "meerkat_return_facts")
	v = findCode()
	if v.Freshness != FreshnessIncremental || v.Stale || v.Delta == nil || !v.Delta.Synced || v.Delta.CommitsBehind != 1 || v.Delta.ChangedFiles != 1 || v.Reload == nil || v.Reload.ForkSamples != 1 || v.Reload.AvgReloadRatio != 0.2 {
		t.Fatalf("below-threshold incremental view = %+v, delta=%+v, reload=%+v", v, v.Delta, v.Reload)
	}

	writeReadSession(t, filepath.Join(proxyDir, "f2.jsonl"), "f2", baseID, src.StartedAt.Add(3*time.Millisecond), `{"kind":"proxy","base":"`+code.ID+`","model":"`+code.Model+`"}`, strings.Repeat("y", 600), "meerkat_return_facts")
	v = findCode()
	if v.Freshness != FreshnessRewarmRecommended || !v.Stale || v.Reload == nil || v.Reload.ForkSamples != 2 || v.Reload.AvgReloadRatio != 0.4 || v.Reload.MaxReloadRatio != 0.6 {
		t.Fatalf("above-threshold view = %+v, reload=%+v", v, v.Reload)
	}

	if rig.m.MaybeAutoRewarm(context.Background(), code.ID) {
		t.Fatal("manual policy must never auto-rewarm")
	}

	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	rig.m.now = func() time.Time { return now }
	rig.cfg.Runtime.Incremental = &config.Incremental{
		RewarmPolicy:              config.RewarmAuto,
		ReloadRatioThreshold:      0.35,
		ReloadWindowSize:          5,
		MaxChangedFiles:           200,
		AutoRewarmCooldownSeconds: 300,
	}
	if !rig.m.MaybeAutoRewarm(context.Background(), code.ID) {
		t.Fatal("auto policy should trigger rewarm when rewarm_recommended")
	}
	rig.awaitReady(t, code.ID)
	v = findCode()
	if v.Freshness != FreshnessFresh || v.Stale {
		t.Fatalf("after auto rewarm view = %+v", v)
	}

	c3 := rig.code.Commit(t, code.Branch, "README.md", code.Repo+" v3")
	newSrc, _ := rig.m.ForkSource(code.ID)
	ws3, rel3, err := rig.m.ForkWorkspace(context.Background(), code, newSrc)
	if err != nil {
		t.Fatal(err)
	}
	rel3()
	if ws3.Delta.HeadCommit != c3 {
		t.Fatalf("ws3 = %+v", ws3)
	}
	newMeta, _ := json.Marshal(sessions.Meta{Kind: sessions.KindBase, Base: code.ID, Model: code.Model, Fingerprint: recorded(newSrc)})
	writeReadSession(t, filepath.Join(rig.m.Dir(code.ID), "zz-base2.jsonl"), "base-2", "", newSrc.StartedAt.Add(time.Millisecond), string(newMeta), strings.Repeat("b", 1000), "meerkat_base_ready")
	writeReadSession(t, filepath.Join(proxyDir, "f3.jsonl"), "f3", "base-2", newSrc.StartedAt.Add(2*time.Millisecond), `{"kind":"proxy","base":"`+code.ID+`","model":"`+code.Model+`"}`, strings.Repeat("z", 500), "meerkat_return_facts")
	if rig.m.MaybeAutoRewarm(context.Background(), code.ID) {
		t.Fatal("auto rewarm fired within cooldown window")
	}
	now = now.Add(301 * time.Second)
	if !rig.m.MaybeAutoRewarm(context.Background(), code.ID) {
		t.Fatal("auto rewarm did not fire after cooldown expired")
	}
	rig.awaitReady(t, code.ID)
}
