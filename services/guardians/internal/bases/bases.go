// Package bases warms base sessions and derives their state from the base session files.
package bases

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
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/checkout"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/mcptools"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/sessions"
)

var (
	ErrUnknown = errors.New("unknown base")
	ErrWarming = errors.New("base is warming")
)

// Manager owns warm runs. A base's state is derived from its session directory plus the
// in-memory set of live warm runs and their last failure reasons.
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
	onReady      func(config.Base)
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

func (m *Manager) OnReady(fn func(config.Base)) {
	m.mu.Lock()
	m.onReady = fn
	m.mu.Unlock()
}

func (m *Manager) Wait() {
	m.mu.Lock()
	m.mu.Unlock()
	m.wg.Wait()
}

// Dir is the session directory of base id.
func (m *Manager) Dir(id string) string {
	return filepath.Join(m.cfg.Runtime.SessionsDir, "bases", id)
}

// WarmMissing starts a warm run for every configured base without a ready session file.
func (m *Manager) WarmMissing() error {
	for _, b := range m.cfg.Bases {
		ready, err := m.ForkSource(b.ID)
		if err != nil {
			return err
		}
		if ready != nil {
			slog.Info("base ready", "base", b.ID, "session", ready.ID)
			continue
		}
		if err := m.warm(b); err != nil {
			return err
		}
	}
	return nil
}

// Rewarm starts a warm run for base id. The previous ready file stays the fork source until the
// new one is ready.
func (m *Manager) Rewarm(id string) error {
	b, ok := m.cfg.Base(id)
	if !ok {
		return ErrUnknown
	}
	return m.warm(b)
}

func (m *Manager) warm(b config.Base) error {
	m.mu.Lock()
	if err := m.ctx.Err(); err != nil {
		m.mu.Unlock()
		return err
	}
	if m.warming[b.ID] {
		m.mu.Unlock()
		return ErrWarming
	}
	m.warming[b.ID] = true
	m.wg.Add(1)
	m.mu.Unlock()
	go func() {
		defer m.wg.Done()
		err := m.run(b)
		m.mu.Lock()
		delete(m.warming, b.ID)
		if err != nil {
			m.failure[b.ID] = warmFailure{at: time.Now().UTC(), err: err.Error()}
		} else {
			delete(m.failure, b.ID)
		}
		onReady := m.onReady
		m.mu.Unlock()
		if err != nil {
			slog.Error("warm failed", "base", b.ID, "err", err)
			return
		}
		slog.Info("warm done", "base", b.ID)
		if err := m.prune(b.Repo); err != nil {
			slog.Error("prune checkouts", "repo", b.Repo, "err", err)
		}
		if onReady != nil {
			onReady(b)
		}
	}()
	return nil
}

func (m *Manager) run(b config.Base) error {
	select {
	case m.sem <- struct{}{}:
	case <-m.ctx.Done():
		return m.ctx.Err()
	}
	defer func() { <-m.sem }()
	g, _ := m.cfg.Guardian(b.Guardian)
	dir, commit, release, err := m.co.SyncStable(m.ctx, b.Repo, b.Branch)
	if err != nil {
		return err
	}
	defer release()
	fp, err := m.currentFingerprint(b, g, m.agyVersion(m.ctx))
	if err != nil {
		return err
	}
	fp.Commit = commit
	opening, cont, err := m.cfg.Goals.Base.Render(config.BaseVars{Repo: b.Repo, Branch: b.Branch, Focus: b.Focus})
	if err != nil {
		return err
	}
	rt := m.cfg.Runtime
	_, err = m.reg.Run(m.ctx, sessions.Spec{
		Model: b.Model, SystemPrompt: g.Prompt, Tools: g.Tools,
		SessionDir: m.Dir(b.ID), Cwd: dir,
		GoalTools: m.cfg.Goals.Base.Tools, Opening: opening, Continue: cont,
		Meta:               sessions.Meta{Kind: sessions.KindBase, Base: b.ID, Model: b.Model, Fingerprint: &fp},
		MaxContinuePrompts: rt.MaxContinuePrompts,
		MaxDuration:        rt.SessionTimeout(),
	})
	return err
}

type ForkWorkspace struct {
	Dir   string
	Delta checkout.Delta
}

func (m *Manager) ForkWorkspace(ctx context.Context, b config.Base, source *sessions.File) (ForkWorkspace, func(), error) {
	var baseCommit string
	if fp := recorded(source); fp != nil {
		baseCommit = fp.Commit
	}
	dir, headCommit, release, err := m.co.SyncForFork(ctx, b.Repo, b.Branch)
	if err != nil {
		if baseCommit != "" {
			coDir, coRelease, coErr := m.co.CheckoutForFork(ctx, b.Repo, b.Branch, baseCommit)
			if coErr == nil {
				return ForkWorkspace{
					Dir: coDir,
					Delta: checkout.Delta{
						Kind:       checkout.DeltaSyncFailed,
						BaseCommit: baseCommit,
						SyncError:  err.Error(),
					},
				}, coRelease, nil
			}
		}
		return ForkWorkspace{}, nil, err
	}
	var delta checkout.Delta
	if baseCommit == "" || baseCommit == headCommit {
		delta = checkout.Delta{Kind: checkout.DeltaClean, BaseCommit: baseCommit, HeadCommit: headCommit}
	} else {
		delta, err = m.co.Delta(ctx, b.Repo, baseCommit, headCommit, m.cfg.Runtime.IncrementalConfig().MaxChangedFiles)
		if err != nil {
			release()
			return ForkWorkspace{}, nil, err
		}
	}
	if headCommit != baseCommit {
		if perr := m.prune(b.Repo); perr != nil {
			slog.Warn("prune checkouts after fork sync", "repo", b.Repo, "err", perr)
		}
	}
	var once sync.Once
	wrapped := func() {
		once.Do(func() {
			release()
			if headCommit != baseCommit {
				if perr := m.prune(b.Repo); perr != nil {
					slog.Warn("prune checkouts after fork release", "repo", b.Repo, "err", perr)
				}
			}
		})
	}
	return ForkWorkspace{Dir: dir, Delta: delta}, wrapped, nil
}

func (m *Manager) prune(repo string) error {
	var keep []string
	for _, b := range m.cfg.Bases {
		if b.Repo != repo {
			continue
		}
		if latest := m.co.LatestSynced(b.Repo, b.Branch); latest != "" {
			keep = append(keep, latest)
		}
		ready, err := m.ForkSource(b.ID)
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

// currentFingerprint is the fingerprint the current configuration would warm base b with,
// without the commit. The omp settings are <omp.agentDir>/config.yml, which every omp child
// reads through PI_CODING_AGENT_DIR; the agy settings are what agy is asked to run with
// (effort, enabled tools, the meerkat MCP tool schemas) and the agy version.
func (m *Manager) currentFingerprint(b config.Base, g config.Guardian, agyVersion func() (string, error)) (sessions.Fingerprint, error) {
	prompt, err := fileSha256(g.Prompt)
	if err != nil {
		return sessions.Fingerprint{}, err
	}
	settings, err := m.runtimeSettings(b, g, agyVersion)
	if err != nil {
		return sessions.Fingerprint{}, err
	}
	return sessions.Fingerprint{Model: b.Model, PromptSha256: prompt, Tools: g.ToolsArg(), RuntimeSettingsSha256: settings}, nil
}

func (m *Manager) runtimeSettings(b config.Base, g config.Guardian, agyVersion func() (string, error)) (string, error) {
	if !acprpc.IsAgyModel(b.Model) {
		settings, err := fileSha256(filepath.Join(m.cfg.Runtime.OMP.AgentDir, "config.yml"))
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
	_, effort, err := acprpc.ParseModel(b.Model)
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
	}{effort, acprpc.EnabledTools(g.Tools, tools), digest, version})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:]), nil
}

func (m *Manager) agyVersion(ctx context.Context) func() (string, error) {
	return sync.OnceValues(func() (string, error) {
		if m.cfg.Runtime.Agy == nil {
			return "", errors.New("guardians/runtime.yaml has no agy block")
		}
		return acprpc.AgentVersion(ctx, m.cfg.Runtime.Agy.Bin)
	})
}

func (m *Manager) conversationLost(b config.Base, f *sessions.File) bool {
	a := m.cfg.Runtime.Agy
	return acprpc.IsAgyModel(b.Model) && a != nil && !acprpc.ConversationExists(a.DataDir, f.ID)
}

func (m *Manager) newestForkDegraded(b config.Base) (bool, error) {
	if a := m.cfg.Runtime.Agy; a == nil || !a.AllowSummaryFallback || !acprpc.IsAgyModel(b.Model) {
		return false, nil
	}
	var newest *sessions.File
	for _, kind := range []sessions.Kind{sessions.KindProxy, sessions.KindQuery} {
		cands, err := sessions.Newest(filepath.Join(m.cfg.Runtime.SessionsDir, string(kind), b.ID))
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
	return newest != nil && newest.Meta != nil && newest.Meta.ForkDegraded, nil
}

func fileSha256(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// scan returns the sessions of base id parsed so far, newest first, and the newest one in which
// a base goal tool succeeded (nil if none). It parses session files newest first and stops at
// the ready one, so the list ends with it.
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
		if _, ok := f.GoalAt(m.cfg.Goals.Base.Tools); ok {
			return files, f, nil
		}
	}
	return files, nil, nil
}

// ForkSource returns the newest ready session file of base id, nil when there is none.
func (m *Manager) ForkSource(id string) (*sessions.File, error) {
	_, ready, err := m.scan(id)
	if err != nil || ready == nil {
		return nil, err
	}
	if b, ok := m.cfg.Base(id); ok && m.conversationLost(b, ready) {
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
	BaseCommit    string `json:"baseCommit,omitempty"`
	HeadCommit    string `json:"headCommit,omitempty"`
	CommitsBehind int    `json:"commitsBehind"`
	ChangedFiles  int    `json:"changedFiles"`
	Synced        bool   `json:"synced"`
	Diverged      bool   `json:"diverged"`
}

type ReloadView struct {
	BaseReadBytes     int64   `json:"baseReadBytes"`
	BaseContextTokens int64   `json:"baseContextTokens,omitempty"`
	ForkSamples       int     `json:"forkSamples"`
	AvgReloadRatio    float64 `json:"avgReloadRatio"`
	MaxReloadRatio    float64 `json:"maxReloadRatio"`
}

type View struct {
	ID           string      `json:"id"`
	Guardian     string      `json:"guardian"`
	Repo         string      `json:"repo"`
	Model        string      `json:"model"`
	State        string      `json:"state"`
	Session      *string     `json:"session"`
	WarmedAt     *time.Time  `json:"warmedAt"`
	Error        *string     `json:"error"`
	Freshness    Freshness   `json:"freshness,omitempty"`
	Delta        *DeltaView  `json:"delta,omitempty"`
	Reload       *ReloadView `json:"reload,omitempty"`
	Stale        bool        `json:"stale"`
	StaleReason  string      `json:"staleReason"`
	LastWarm     *LastWarm   `json:"lastWarm"`
	ForkDegraded bool        `json:"forkDegraded"`
}

// WarmOutcome is how a warm attempt ended.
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

func lastWarm(files []*sessions.File, ready *sessions.File, goalTools []string, failed warmFailure) *LastWarm {
	var lw *LastWarm
	if ready != nil {
		at, _ := ready.GoalAt(goalTools)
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

// List derives the state of every configured base.
func (m *Manager) List(ctx context.Context) ([]View, error) {
	out := make([]View, 0, len(m.cfg.Bases))
	agyVersion := m.agyVersion(ctx)
	for _, b := range m.cfg.Bases {
		v := View{ID: b.ID, Guardian: b.Guardian, Repo: b.Repo, Model: b.Model}
		files, ready, err := m.scan(b.ID)
		if err != nil {
			return nil, err
		}
		m.mu.Lock()
		warming, failure := m.warming[b.ID], m.failure[b.ID]
		m.mu.Unlock()
		v.LastWarm = lastWarm(files, ready, m.cfg.Goals.Base.Tools, failure)
		if v.ForkDegraded, err = m.newestForkDegraded(b); err != nil {
			return nil, err
		}
		var lost string
		if ready != nil && m.conversationLost(b, ready) {
			lost = fmt.Sprintf("agy conversation %s is gone; rewarm the base", ready.ID)
			ready = nil
		}

		if ready != nil {
			id := ready.ID
			at, _ := ready.GoalAt(m.cfg.Goals.Base.Tools)
			v.Session, v.WarmedAt = &id, &at
			g, _ := m.cfg.Guardian(b.Guardian)
			current, err := m.currentFingerprint(b, g, agyVersion)
			if err != nil {
				return nil, err
			}
			inc := m.cfg.Runtime.IncrementalConfig()
			head, headErr := m.co.RemoteHead(ctx, b.Repo, b.Branch)
			rec := recorded(ready)
			deltaView, err := m.localDeltaView(ctx, b.Repo, rec, head, headErr, inc.MaxChangedFiles)
			if err != nil {
				return nil, err
			}
			reloadView, err := m.reloadStats(b, ready, inc.ReloadWindowSize)
			if err != nil {
				return nil, err
			}
			v.Delta = deltaView
			v.Reload = reloadView
			v.Freshness, v.StaleReason = EvaluateFreshness(rec, current, b.Branch, head, headErr, deltaView, reloadView, inc)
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
		BaseCommit: rec.Commit,
		HeadCommit: head,
		Synced:     synced,
		Diverged:   d.Kind == checkout.DeltaDiverged,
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

func (m *Manager) reloadStats(b config.Base, ready *sessions.File, window int) (*ReloadView, error) {
	if window <= 0 {
		window = 5
	}
	view := &ReloadView{
		BaseReadBytes:     ready.ReadBytes,
		BaseContextTokens: ready.LastContextTokens,
	}
	var forks []*sessions.File
	for _, kind := range []sessions.Kind{sessions.KindProxy, sessions.KindQuery} {
		cands, err := sessions.Newest(filepath.Join(m.cfg.Runtime.SessionsDir, string(kind), b.ID))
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
	if view.BaseReadBytes <= 0 {
		return view, nil
	}
	var sum, maxRatio float64
	denom := float64(view.BaseReadBytes)
	for _, f := range forks {
		ratio := float64(f.ReadBytes) / denom
		sum += ratio
		if ratio > maxRatio {
			maxRatio = ratio
		}
	}
	view.AvgReloadRatio = sum / float64(len(forks))
	view.MaxReloadRatio = maxRatio
	return view, nil
}

func (m *Manager) MaybeAutoRewarm(ctx context.Context, id string) bool {
	inc := m.cfg.Runtime.IncrementalConfig()
	if inc.RewarmPolicy != config.RewarmAuto {
		return false
	}
	b, ok := m.cfg.Base(id)
	if !ok {
		return false
	}
	ready, err := m.ForkSource(id)
	if err != nil || ready == nil {
		return false
	}
	g, ok := m.cfg.Guardian(b.Guardian)
	if !ok {
		return false
	}
	current, err := m.currentFingerprint(b, g, m.agyVersion(ctx))
	if err != nil {
		return false
	}
	head, headErr := m.co.RemoteHead(ctx, b.Repo, b.Branch)
	rec := recorded(ready)
	deltaView, err := m.localDeltaView(ctx, b.Repo, rec, head, headErr, inc.MaxChangedFiles)
	if err != nil {
		return false
	}
	reloadView, err := m.reloadStats(b, ready, inc.ReloadWindowSize)
	if err != nil {
		return false
	}
	freshness, reason := EvaluateFreshness(rec, current, b.Branch, head, headErr, deltaView, reloadView, inc)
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
	if err := m.warm(b); err != nil {
		slog.Warn("auto rewarm skipped", "base", id, "reason", reason, "err", err)
		return false
	}
	slog.Info("auto rewarm started", "base", id, "reason", reason)
	return true
}

func EvaluateFreshness(
	rec *sessions.Fingerprint,
	current sessions.Fingerprint,
	branch, remoteHead string,
	remoteErr error,
	delta *DeltaView,
	reload *ReloadView,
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
	if reload != nil && reload.BaseReadBytes > 0 && reload.ForkSamples > 0 && inc.ReloadRatioThreshold > 0 && reload.AvgReloadRatio >= inc.ReloadRatioThreshold {
		recReasons = append(recReasons, fmt.Sprintf("read reload ratio %.0f%% reached threshold %.0f%%", reload.AvgReloadRatio*100, inc.ReloadRatioThreshold*100))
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
