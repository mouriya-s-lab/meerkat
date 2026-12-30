package prewarms

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mouriya-s-lab/meerkat/packages/acprpc"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/checkout"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/mcptools"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/sessions"
)

var (
	ErrUnknown = errors.New("unknown prewarm")
	ErrWarming = errors.New("prewarm is warming")
)

type Manager struct {
	ctx context.Context
	cfg *config.Config
	reg *sessions.Registry
	co  *checkout.Manager
	sem chan struct{}
	wg  sync.WaitGroup

	mu           sync.Mutex
	warming      map[string]bool
	failure      map[string]warmFailure
	autoRewarmAt map[string]time.Time
	now          func() time.Time
	onReady      func(config.Prewarm)
}

type warmFailure struct {
	at  time.Time
	err string
}

func New(ctx context.Context, cfg *config.Config, reg *sessions.Registry, co *checkout.Manager) *Manager {
	return &Manager{
		ctx: ctx, cfg: cfg, reg: reg, co: co,
		sem:          make(chan struct{}, cfg.Runtime.MaxConcurrentWarmups),
		warming:      map[string]bool{},
		failure:      map[string]warmFailure{},
		autoRewarmAt: map[string]time.Time{},
		now:          time.Now,
	}
}

func (m *Manager) OnReady(fn func(config.Prewarm)) {
	m.mu.Lock()
	m.onReady = fn
	m.mu.Unlock()
}

func (m *Manager) Wait() {
	m.mu.Lock()
	m.mu.Unlock()
	m.wg.Wait()
}

func (m *Manager) Dir(id string) string {
	return filepath.Join(m.cfg.Runtime.SessionsDir, "prewarms", id)
}

func (m *Manager) WarmMissing() error {
	for _, p := range m.cfg.Prewarms {
		ready, err := m.ForkSource(p.ID)
		if err != nil {
			return err
		}
		if ready != nil {
			slog.Info("prewarm ready", "prewarm", p.ID, "session", ready.ID)
			continue
		}
		if err := m.warm(p); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) Rewarm(id string) error {
	p, ok := m.cfg.Prewarm(id)
	if !ok {
		return ErrUnknown
	}
	return m.warm(p)
}

func (m *Manager) warm(p config.Prewarm) error {
	m.mu.Lock()
	if err := m.ctx.Err(); err != nil {
		m.mu.Unlock()
		return err
	}
	if m.warming[p.ID] {
		m.mu.Unlock()
		return ErrWarming
	}
	m.warming[p.ID] = true
	m.wg.Add(1)
	m.mu.Unlock()
	go func() {
		defer m.wg.Done()
		err := m.run(p)
		m.mu.Lock()
		delete(m.warming, p.ID)
		if err != nil {
			m.failure[p.ID] = warmFailure{at: time.Now().UTC(), err: err.Error()}
		} else {
			delete(m.failure, p.ID)
		}
		onReady := m.onReady
		m.mu.Unlock()
		if err != nil {
			slog.Error("warm failed", "prewarm", p.ID, "err", err)
			return
		}
		slog.Info("warm done", "prewarm", p.ID)
		if err := m.prune(p.Repo); err != nil {
			slog.Error("prune checkouts", "repo", p.Repo, "err", err)
		}
		if onReady != nil {
			onReady(p)
		}
	}()
	return nil
}

func (m *Manager) run(p config.Prewarm) error {
	select {
	case m.sem <- struct{}{}:
	case <-m.ctx.Done():
		return m.ctx.Err()
	}
	defer func() { <-m.sem }()
	a, _ := m.cfg.Agent(p.Agent)
	dir, commit, release, err := m.co.SyncStable(m.ctx, p.Repo, p.Branch)
	if err != nil {
		return err
	}
	defer release()
	fp, err := m.currentFingerprint(p, a, m.agyVersion(m.ctx))
	if err != nil {
		return err
	}
	fp.Commit = commit
	opening, cont, err := m.cfg.Goals.Prewarm.Render(config.PrewarmVars{Repo: p.Repo, Branch: p.Branch, Focus: p.Focus})
	if err != nil {
		return err
	}
	rt := m.cfg.Runtime
	_, err = m.reg.Run(m.ctx, sessions.Spec{
		Model: p.Model, SystemPrompt: a.Prompt, Tools: a.Tools,
		SessionDir: m.Dir(p.ID), Cwd: dir,
		CompletionTools: m.cfg.Goals.Prewarm.CompletionTools, Opening: opening, Continue: cont,
		Meta:               sessions.Meta{Kind: sessions.KindPrewarm, Prewarm: p.ID, Model: p.Model, Fingerprint: &fp},
		MaxContinuePrompts: rt.MaxContinuePrompts,
		MaxDuration:        rt.SessionTimeout(),
	})
	return err
}

type ForkWorkspace struct {
	Dir   string
	Delta checkout.Delta
}

func (m *Manager) ForkWorkspace(ctx context.Context, p config.Prewarm, source *sessions.File) (ForkWorkspace, func(), error) {
	var prewarmCommit string
	if fp := recorded(source); fp != nil {
		prewarmCommit = fp.Commit
	}
	dir, headCommit, release, err := m.co.SyncForFork(ctx, p.Repo, p.Branch)
	if err != nil {
		if prewarmCommit != "" {
			coDir, coRelease, coErr := m.co.CheckoutForFork(ctx, p.Repo, p.Branch, prewarmCommit)
			if coErr == nil {
				return ForkWorkspace{
					Dir: coDir,
					Delta: checkout.Delta{
						Kind:          checkout.DeltaSyncFailed,
						PrewarmCommit: prewarmCommit,
						SyncError:     err.Error(),
					},
				}, coRelease, nil
			}
		}
		return ForkWorkspace{}, nil, err
	}
	var delta checkout.Delta
	if prewarmCommit == "" || prewarmCommit == headCommit {
		delta = checkout.Delta{Kind: checkout.DeltaClean, PrewarmCommit: prewarmCommit, HeadCommit: headCommit}
	} else {
		delta, err = m.co.Delta(ctx, p.Repo, prewarmCommit, headCommit, m.cfg.Runtime.IncrementalConfig().MaxChangedFiles)
		if err != nil {
			release()
			return ForkWorkspace{}, nil, err
		}
	}
	if headCommit != prewarmCommit {
		if perr := m.prune(p.Repo); perr != nil {
			slog.Warn("prune checkouts after fork sync", "repo", p.Repo, "err", perr)
		}
	}
	var once sync.Once
	wrapped := func() {
		once.Do(func() {
			release()
			if headCommit != prewarmCommit {
				if perr := m.prune(p.Repo); perr != nil {
					slog.Warn("prune checkouts after fork release", "repo", p.Repo, "err", perr)
				}
			}
		})
	}
	return ForkWorkspace{Dir: dir, Delta: delta}, wrapped, nil
}

func (m *Manager) prune(repo string) error {
	var keep []string
	for _, p := range m.cfg.Prewarms {
		if p.Repo != repo {
			continue
		}
		if latest := m.co.LatestSynced(p.Repo, p.Branch); latest != "" {
			keep = append(keep, latest)
		}
		ready, err := m.ForkSource(p.ID)
		if err != nil {
			return err
		}
		if ready == nil {
			continue
		}
		if fp := recorded(ready); fp != nil && fp.Commit != "" {
			keep = append(keep, fp.Commit)
		}
	}
	return m.co.Prune(m.ctx, repo, keep)
}

func (m *Manager) currentFingerprint(p config.Prewarm, a config.Agent, agyVersion func() (string, error)) (sessions.Fingerprint, error) {
	prompt, err := fileSha256(a.Prompt)
	if err != nil {
		return sessions.Fingerprint{}, err
	}
	settings, err := m.runtimeSettings(p, a, agyVersion)
	if err != nil {
		return sessions.Fingerprint{}, err
	}
	return sessions.Fingerprint{Model: p.Model, PromptSha256: prompt, Tools: a.ToolsArg(), RuntimeSettingsSha256: settings}, nil
}

func (m *Manager) runtimeSettings(p config.Prewarm, a config.Agent, agyVersion func() (string, error)) (string, error) {
	if !acprpc.IsAgyModel(p.Model) {
		settings, err := fileSha256(filepath.Join(m.cfg.Runtime.OMP.ProfileDir, "config.yml"))
		if err != nil {
			return "", fmt.Errorf("omp settings: %w", err)
		}
		if len(m.cfg.Runtime.OMP.Extensions) == 0 {
			return settings, nil
		}
		canonical, err := json.Marshal(struct {
			ConfigSha256 string   `json:"configSha256"`
			Extensions   []string `json:"extensions"`
		}{settings, m.cfg.Runtime.OMP.Extensions})
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256(canonical)
		return hex.EncodeToString(sum[:]), nil
	}
	_, effort, err := acprpc.ParseModel(p.Model)
	if err != nil {
		return "", err
	}
	version, err := agyVersion()
	if err != nil {
		return "", fmt.Errorf("agy settings: %w", err)
	}
	tools := mcptools.Tools()
	digest, err := acprpc.ToolSchemaDigest(tools)
	if err != nil {
		return "", fmt.Errorf("agy settings: %w", err)
	}
	canonical, err := json.Marshal(struct {
		Effort              string   `json:"effort"`
		EnabledTools        []string `json:"enabledTools"`
		MCPToolSchemaDigest string   `json:"mcpToolSchemaDigest"`
		AgyVersion          string   `json:"agyVersion"`
	}{effort, acprpc.EnabledTools(a.Tools, tools), digest, version})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:]), nil
}

func (m *Manager) agyVersion(ctx context.Context) func() (string, error) {
	return sync.OnceValues(func() (string, error) {
		if m.cfg.Runtime.Agy == nil {
			return "", errors.New("qa/runtime.yaml has no agy block")
		}
		return acprpc.AgentVersion(ctx, m.cfg.Runtime.Agy.Bin)
	})
}

func (m *Manager) conversationLost(p config.Prewarm, f *sessions.File) bool {
	a := m.cfg.Runtime.Agy
	return acprpc.IsAgyModel(p.Model) && a != nil && !acprpc.ConversationExists(a.DataDir, f.ID)
}

func (m *Manager) newestSummaryFallback(p config.Prewarm) (bool, error) {
	if a := m.cfg.Runtime.Agy; a == nil || !a.AllowSummaryFallback || !acprpc.IsAgyModel(p.Model) {
		return false, nil
	}
	var newest *sessions.File
	for _, kind := range []sessions.Kind{sessions.KindLookup, sessions.KindQuestion} {
		cands, err := sessions.Newest(filepath.Join(m.cfg.Runtime.SessionsDir, string(kind), p.ID))
		if err != nil {
			return false, err
		}
		for _, c := range cands {
			f, ok, err := c.Parse()
			if err != nil {
				return false, err
			}
			if !ok {
				continue
			}
			if newest == nil || f.StartedAt.After(newest.StartedAt) {
				newest = f
			}
			break
		}
	}
	return newest != nil && newest.Meta != nil && newest.Meta.SummaryFallback, nil
}

func fileSha256(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func (m *Manager) scan(id string) (files []*sessions.File, ready *sessions.File, err error) {
	cands, err := sessions.Newest(m.Dir(id))
	if err != nil {
		return nil, nil, err
	}
	for _, c := range cands {
		f, ok, err := c.Parse()
		if err != nil {
			return nil, nil, err
		}
		if !ok {
			continue
		}
		files = append(files, f)
		if _, ok := f.CompletedAt(m.cfg.Goals.Prewarm.CompletionTools); ok {
			return files, f, nil
		}
	}
	return files, nil, nil
}

func (m *Manager) ForkSource(id string) (*sessions.File, error) {
	_, ready, err := m.scan(id)
	if err != nil || ready == nil {
		return nil, err
	}
	if p, ok := m.cfg.Prewarm(id); ok && m.conversationLost(p, ready) {
		return nil, nil
	}
	return ready, nil
}

type Freshness string

const (
	FreshnessFresh             Freshness = "fresh"
	FreshnessIncremental       Freshness = "incremental"
	FreshnessRewarmRecommended Freshness = "rewarm_recommended"
	FreshnessStale             Freshness = "stale"
)

type DeltaView struct {
	PrewarmCommit string `json:"prewarmCommit,omitempty"`
	HeadCommit    string `json:"headCommit,omitempty"`
	CommitsBehind int    `json:"commitsBehind"`
	ChangedFiles  int    `json:"changedFiles"`
	Synced        bool   `json:"synced"`
	Diverged      bool   `json:"diverged"`
}

type ForkReadView struct {
	PrewarmReadBytes     int64   `json:"prewarmReadBytes"`
	PrewarmContextTokens int64   `json:"prewarmContextTokens,omitempty"`
	ForkSamples          int     `json:"forkSamples"`
	AvgForkReadRatio     float64 `json:"avgForkReadRatio"`
	MaxForkReadRatio     float64 `json:"maxForkReadRatio"`
}

type View struct {
	ID              string        `json:"id"`
	Agent           string        `json:"agent"`
	Repo            string        `json:"repo"`
	Model           string        `json:"model"`
	State           string        `json:"state"`
	Session         *string       `json:"session"`
	WarmedAt        *time.Time    `json:"warmedAt"`
	Error           *string       `json:"error"`
	Freshness       Freshness     `json:"freshness,omitempty"`
	Delta           *DeltaView    `json:"delta,omitempty"`
	ForkRead        *ForkReadView `json:"forkRead,omitempty"`
	Stale           bool          `json:"stale"`
	StaleReason     string        `json:"staleReason"`
	LastWarm        *LastWarm     `json:"lastWarm"`
	SummaryFallback bool          `json:"summaryFallback"`
}

type WarmOutcome string

const (
	WarmDone   WarmOutcome = "done"
	WarmFailed WarmOutcome = "failed"
)

type LastWarm struct {
	At      time.Time   `json:"at"`
	Outcome WarmOutcome `json:"outcome"`
	Error   *string     `json:"error"`
}

func lastWarm(files []*sessions.File, ready *sessions.File, completionTools []string, failed warmFailure) *LastWarm {
	var lw *LastWarm
	if ready != nil {
		at, _ := ready.CompletedAt(completionTools)
		lw = &LastWarm{At: at, Outcome: WarmDone}
	}
	for _, f := range files {
		if f.Failure == "" {
			continue
		}
		at := f.FailedAt
		if at.IsZero() {
			at = f.LastAt
		}
		if lw == nil || at.After(lw.At) {
			reason := f.Failure
			lw = &LastWarm{At: at, Outcome: WarmFailed, Error: &reason}
		}
	}
	if failed.err != "" && (lw == nil || failed.at.After(lw.At)) {
		reason := failed.err
		lw = &LastWarm{At: failed.at, Outcome: WarmFailed, Error: &reason}
	}
	return lw
}

func (m *Manager) List(ctx context.Context) ([]View, error) {
	out := make([]View, 0, len(m.cfg.Prewarms))
	agyVersion := m.agyVersion(ctx)
	for _, p := range m.cfg.Prewarms {
		v := View{ID: p.ID, Agent: p.Agent, Repo: p.Repo, Model: p.Model}
		files, ready, err := m.scan(p.ID)
		if err != nil {
			return nil, err
		}
		m.mu.Lock()
		warming, failure := m.warming[p.ID], m.failure[p.ID]
		m.mu.Unlock()
		v.LastWarm = lastWarm(files, ready, m.cfg.Goals.Prewarm.CompletionTools, failure)
		if v.SummaryFallback, err = m.newestSummaryFallback(p); err != nil {
			return nil, err
		}
		var lost string
		if ready != nil && m.conversationLost(p, ready) {
			lost = fmt.Sprintf("agy conversation %s is gone; rewarm the prewarm", ready.ID)
			ready = nil
		}

		if ready != nil {
			id := ready.ID
			at, _ := ready.CompletedAt(m.cfg.Goals.Prewarm.CompletionTools)
			v.Session, v.WarmedAt = &id, &at
			a, _ := m.cfg.Agent(p.Agent)
			current, err := m.currentFingerprint(p, a, agyVersion)
			if err != nil {
				return nil, err
			}
			inc := m.cfg.Runtime.IncrementalConfig()
			head, headErr := m.co.RemoteHead(ctx, p.Repo, p.Branch)
			rec := recorded(ready)
			deltaView, err := m.localDeltaView(ctx, p.Repo, rec, head, headErr, inc.MaxChangedFiles)
			if err != nil {
				return nil, err
			}
			forkReadView, err := m.forkReadStats(p, ready, inc.ForkReadWindowSize)
			if err != nil {
				return nil, err
			}
			v.Delta = deltaView
			v.ForkRead = forkReadView
			v.Freshness, v.StaleReason = EvaluateFreshness(rec, current, p.Branch, head, headErr, deltaView, forkReadView, inc)
			v.Stale = v.Freshness == FreshnessStale || v.Freshness == FreshnessRewarmRecommended
		}
		switch {
		case warming:
			v.State = "warming"
		case ready != nil:
			v.State = "ready"
		default:
			v.State = "failed"
			reason := failure.err
			if reason == "" {
				reason = lost
			}
			if reason == "" && len(files) > 0 {
				reason = files[0].Failure
			}
			if reason == "" && len(files) > 0 {
				reason = files[0].LastError
			}
			if reason == "" {
				reason = "no ready session"
			}
			v.Error = &reason
		}
		out = append(out, v)
	}
	return out, nil
}

func recorded(f *sessions.File) *sessions.Fingerprint {
	if f.Meta == nil {
		return nil
	}
	return f.Meta.Fingerprint
}

func (m *Manager) localDeltaView(ctx context.Context, repo string, rec *sessions.Fingerprint, head string, headErr error, maxFiles int) (*DeltaView, error) {
	if headErr != nil || rec == nil || rec.Commit == "" || head == "" {
		return nil, nil
	}
	d, synced, err := m.co.LocalDelta(ctx, repo, rec.Commit, head, maxFiles)
	if err != nil {
		return nil, err
	}
	view := &DeltaView{
		PrewarmCommit: rec.Commit,
		HeadCommit:    head,
		Synced:        synced,
		Diverged:      d.Kind == checkout.DeltaDiverged,
	}
	if synced && d.Kind == checkout.DeltaBehind {
		view.CommitsBehind = d.CommitsBehind
		if d.TotalFiles > 0 {
			view.ChangedFiles = d.TotalFiles
		} else {
			view.ChangedFiles = len(d.Files)
		}
	}
	return view, nil
}

func (m *Manager) forkReadStats(p config.Prewarm, ready *sessions.File, window int) (*ForkReadView, error) {
	if window <= 0 {
		window = 5
	}
	view := &ForkReadView{
		PrewarmReadBytes:     ready.ReadBytes,
		PrewarmContextTokens: ready.LastContextTokens,
	}
	var forks []*sessions.File
	for _, kind := range []sessions.Kind{sessions.KindLookup, sessions.KindQuestion} {
		cands, err := sessions.Newest(filepath.Join(m.cfg.Runtime.SessionsDir, string(kind), p.ID))
		if err != nil {
			return nil, err
		}
		matched := 0
		for _, c := range cands {
			if matched >= window {
				break
			}
			f, ok, err := c.Parse()
			if err != nil {
				return nil, err
			}
			if !ok || f.ParentSession != ready.ID {
				continue
			}
			forks = append(forks, f)
			matched++
		}
	}
	if len(forks) == 0 {
		return view, nil
	}
	sort.Slice(forks, func(i, j int) bool { return forks[i].StartedAt.After(forks[j].StartedAt) })
	if len(forks) > window {
		forks = forks[:window]
	}
	view.ForkSamples = len(forks)
	if view.PrewarmReadBytes <= 0 {
		return view, nil
	}
	var sum, maxRatio float64
	denom := float64(view.PrewarmReadBytes)
	for _, f := range forks {
		ratio := float64(f.ReadBytes) / denom
		sum += ratio
		if ratio > maxRatio {
			maxRatio = ratio
		}
	}
	view.AvgForkReadRatio = sum / float64(len(forks))
	view.MaxForkReadRatio = maxRatio
	return view, nil
}

func (m *Manager) MaybeAutoRewarm(ctx context.Context, id string) bool {
	inc := m.cfg.Runtime.IncrementalConfig()
	if inc.RewarmPolicy != config.RewarmAuto {
		return false
	}
	p, ok := m.cfg.Prewarm(id)
	if !ok {
		return false
	}
	ready, err := m.ForkSource(id)
	if err != nil || ready == nil {
		return false
	}
	a, ok := m.cfg.Agent(p.Agent)
	if !ok {
		return false
	}
	current, err := m.currentFingerprint(p, a, m.agyVersion(ctx))
	if err != nil {
		return false
	}
	head, headErr := m.co.RemoteHead(ctx, p.Repo, p.Branch)
	rec := recorded(ready)
	deltaView, err := m.localDeltaView(ctx, p.Repo, rec, head, headErr, inc.MaxChangedFiles)
	if err != nil {
		return false
	}
	forkReadView, err := m.forkReadStats(p, ready, inc.ForkReadWindowSize)
	if err != nil {
		return false
	}
	freshness, reason := EvaluateFreshness(rec, current, p.Branch, head, headErr, deltaView, forkReadView, inc)
	if freshness != FreshnessRewarmRecommended {
		return false
	}
	cooldown := time.Duration(inc.AutoRewarmCooldownSeconds) * time.Second
	now := m.now()
	m.mu.Lock()
	if m.warming[id] {
		m.mu.Unlock()
		return false
	}
	if last, exists := m.autoRewarmAt[id]; exists && now.Sub(last) < cooldown {
		m.mu.Unlock()
		return false
	}
	m.autoRewarmAt[id] = now
	m.mu.Unlock()
	if err := m.warm(p); err != nil {
		slog.Warn("auto rewarm skipped", "prewarm", id, "reason", reason, "err", err)
		return false
	}
	slog.Info("auto rewarm started", "prewarm", id, "reason", reason)
	return true
}

func EvaluateFreshness(
	rec *sessions.Fingerprint,
	current sessions.Fingerprint,
	branch, remoteHead string,
	remoteErr error,
	delta *DeltaView,
	forkRead *ForkReadView,
	inc config.Incremental,
) (Freshness, string) {
	if rec == nil {
		return FreshnessStale, "no fingerprint recorded"
	}
	var reasons []string
	if rec.Model != current.Model {
		reasons = append(reasons, fmt.Sprintf("model changed %s -> %s", rec.Model, current.Model))
	}
	if rec.PromptSha256 != current.PromptSha256 {
		reasons = append(reasons, "system prompt changed")
	}
	if rec.Tools != current.Tools {
		reasons = append(reasons, fmt.Sprintf("tools changed %s -> %s", rec.Tools, current.Tools))
	}
	if rec.RuntimeSettingsSha256 != current.RuntimeSettingsSha256 {
		runtime := "omp"
		if acprpc.IsAgyModel(current.Model) {
			runtime = "agy"
		}
		reasons = append(reasons, runtime+" settings changed")
	}
	if len(reasons) > 0 {
		switch {
		case remoteErr != nil:
			reasons = append(reasons, "remote check failed: "+remoteErr.Error())
		case remoteHead != rec.Commit:
			reasons = append(reasons, fmt.Sprintf("branch %s moved %s -> %s", branch, short(rec.Commit), short(remoteHead)))
		}
		return FreshnessStale, strings.Join(reasons, "; ")
	}
	if remoteErr != nil {
		return FreshnessFresh, "remote check failed: " + remoteErr.Error()
	}
	if remoteHead == rec.Commit {
		return FreshnessFresh, ""
	}
	var recReasons []string
	if delta != nil && delta.Diverged {
		recReasons = append(recReasons, fmt.Sprintf("branch %s diverged %s -> %s", branch, short(rec.Commit), short(remoteHead)))
	}
	if delta != nil && delta.Synced && inc.MaxChangedFiles > 0 && delta.ChangedFiles > inc.MaxChangedFiles {
		recReasons = append(recReasons, fmt.Sprintf("changed files %d exceed limit %d", delta.ChangedFiles, inc.MaxChangedFiles))
	}
	if forkRead != nil && forkRead.PrewarmReadBytes > 0 && forkRead.ForkSamples > 0 && inc.ForkReadRatioThreshold > 0 && forkRead.AvgForkReadRatio >= inc.ForkReadRatioThreshold {
		recReasons = append(recReasons, fmt.Sprintf("fork read ratio %.0f%% reached threshold %.0f%%", forkRead.AvgForkReadRatio*100, inc.ForkReadRatioThreshold*100))
	}
	if len(recReasons) > 0 {
		return FreshnessRewarmRecommended, strings.Join(recReasons, "; ")
	}
	return FreshnessIncremental, fmt.Sprintf("branch %s moved %s -> %s", branch, short(rec.Commit), short(remoteHead))
}

func short(commit string) string {
	if len(commit) > 7 {
		return commit[:7]
	}
	return commit
}
