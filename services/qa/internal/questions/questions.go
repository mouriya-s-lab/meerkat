package questions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/github"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/markers"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/prewarms"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/sessions"
)

type Request struct {
	Issue    string `json:"issue"`
	Comment  int64  `json:"comment"`
	Question string `json:"question"`
	Tier     string `json:"tier"`
	Agent    string `json:"agent"`
}

type Rejection int

const (
	Invalid Rejection = iota
	UnknownRepo
	PrewarmNotReady
)

type RejectedError struct {
	Reason  Rejection
	Message string
}

func (e *RejectedError) Error() string { return e.Message }

func reject(reason Rejection, format string, args ...any) error {
	return &RejectedError{Reason: reason, Message: fmt.Sprintf(format, args...)}
}

type Outcome int

const (
	Started Outcome = iota
	Exists
)

type question struct {
	Ref      string
	Repo     string
	Number   int
	Comment  int64
	Question string
	Tier     config.Tier
}

var refPattern = regexp.MustCompile(`^([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)#([1-9][0-9]*)$`)

func parse(req Request) (question, error) {
	m := refPattern.FindStringSubmatch(strings.TrimSpace(req.Issue))
	if m == nil {
		return question{}, reject(Invalid, "issue must be owner/name#n, got %q", req.Issue)
	}
	n, err := strconv.Atoi(m[2])
	if err != nil {
		return question{}, reject(Invalid, "issue number %q: %v", m[2], err)
	}
	if req.Comment <= 0 {
		return question{}, reject(Invalid, "comment must be a positive question comment id")
	}
	if strings.TrimSpace(req.Question) == "" {
		return question{}, reject(Invalid, "question is required")
	}
	tier, ok := config.ParseTier(req.Tier)
	if !ok {
		return question{}, reject(Invalid, "tier must be simple or complex, got %q", req.Tier)
	}
	return question{Ref: req.Issue, Repo: m[1], Number: n, Comment: req.Comment, Question: req.Question, Tier: tier}, nil
}

type Runner struct {
	ctx       context.Context
	cfg       *config.Config
	reg       *sessions.Registry
	prewarms  *prewarms.Manager
	gh        GitHub
	githubEnv json.RawMessage
	wg        sync.WaitGroup
	sem       chan struct{}

	mu     sync.Mutex
	active map[int64]bool
}

type GitHub interface {
	Issue(ctx context.Context, repo string, n int) (github.Issue, error)
	OpenIssues(ctx context.Context, repo string) ([]github.Issue, error)
	Comments(ctx context.Context, repo string, n int) ([]github.Comment, error)
}

type githubEnv struct {
	AgendaRepo string               `json:"agendaRepo"`
	Project    config.Project       `json:"project"`
	Fields     config.ProjectFields `json:"fields"`
	Code       []config.CodeRepo    `json:"code"`
}

func New(ctx context.Context, cfg *config.Config, reg *sessions.Registry, p *prewarms.Manager, gh GitHub) (*Runner, error) {
	env, err := json.Marshal(githubEnv{
		AgendaRepo: cfg.Repos.Agenda.Repo, Project: cfg.Repos.Agenda.Project, Fields: cfg.Project.Fields, Code: cfg.Repos.Code,
	})
	if err != nil {
		return nil, err
	}
	return &Runner{
		ctx: ctx, cfg: cfg, reg: reg, prewarms: p, gh: gh,
		githubEnv: env,
		sem:       make(chan struct{}, cfg.Runtime.MaxConcurrentQuestions),
		active:    map[int64]bool{},
	}, nil
}

func (r *Runner) acquire() (func(), error) {
	select {
	case r.sem <- struct{}{}:
	case <-r.ctx.Done():
		return nil, r.ctx.Err()
	}
	if err := r.ctx.Err(); err != nil {
		<-r.sem
		return nil, err
	}
	return func() { <-r.sem }, nil
}

func (r *Runner) Wait() {
	r.mu.Lock()
	r.mu.Unlock()
	r.wg.Wait()
}

func (r *Runner) Dir() string { return filepath.Join(r.cfg.Runtime.SessionsDir, "question") }

func (r *Runner) Submit(ctx context.Context, req Request) (Outcome, error) {
	q, err := parse(req)
	if err != nil {
		return 0, err
	}
	if q, err = r.canonical(q); err != nil {
		return 0, err
	}
	route, err := r.route(q, req.Agent)
	if err != nil {
		return 0, err
	}
	model := route.Tiers.Model(q.Tier)
	prewarmID := config.PrewarmID(route.Agent, q.Repo, model)
	prewarm, ok := r.cfg.Prewarm(prewarmID)
	if !ok {
		return 0, reject(PrewarmNotReady, "agent %s has no prewarm for %s with model %s", route.Agent, q.Repo, model)
	}
	source, err := r.prewarms.ForkSource(prewarmID)
	if err != nil {
		return 0, err
	}
	if source == nil {
		return 0, reject(PrewarmNotReady, "prewarm %s is not ready", prewarmID)
	}

	if claimed, err := r.claim(q.Comment); err != nil || !claimed {
		return Exists, err
	}
	ws, releaseCwd, err := r.prewarms.ForkWorkspace(ctx, prewarm, source)
	if err != nil {
		r.release(q.Comment)
		return 0, err
	}
	spec, err := r.spec(ctx, q, prewarm, source, ws)
	if err != nil {
		releaseCwd()
		r.release(q.Comment)
		return 0, err
	}
	go func() {
		defer r.release(q.Comment)
		defer releaseCwd()
		releaseSlot, err := r.acquire()
		if err != nil {
			slog.Warn("question session not started", "question", q.Comment, "issue", q.Ref, "err", err)
			return
		}
		defer releaseSlot()
		res, err := r.reg.Run(r.ctx, spec)
		if err != nil {
			slog.Error("question session failed", "question", q.Comment, "issue", q.Ref, "err", err)
			return
		}
		slog.Info("question session done", "question", q.Comment, "issue", q.Ref, "session", res.SessionID)
		r.prewarms.MaybeAutoRewarm(r.ctx, prewarm.ID)
	}()
	return Started, nil
}

func (r *Runner) route(q question, explicit string) (config.Route, error) {
	model := func(rt config.Route) string { return rt.Tiers.Model(q.Tier) }
	if explicit != "" {
		route, ok := r.cfg.ResolveRoute(q.Repo, explicit, model)
		if !ok {
			return config.Route{}, reject(UnknownRepo, "routing.yaml does not route %s to agent %s", q.Repo, explicit)
		}
		return route, nil
	}
	if len(r.cfg.RoutesFor(q.Repo)) > 1 {
		agent, err := r.submittedAgent(q.Comment)
		if err != nil {
			return config.Route{}, err
		}
		if route, ok := r.cfg.RouteOf(q.Repo, agent); ok {
			return route, nil
		}
	}
	route, ok := r.cfg.ResolveRoute(q.Repo, "", model)
	if !ok {
		return config.Route{}, reject(UnknownRepo, "routing.yaml has no agent for %s", q.Repo)
	}
	return route, nil
}

func (r *Runner) submittedAgent(comment int64) (string, error) {
	files, err := sessions.Matching(r.Dir(), func(m *sessions.Meta) bool {
		return m.Kind == sessions.KindQuestion && m.Question == comment
	})
	if err != nil {
		return "", err
	}
	var newest *sessions.File
	for _, f := range files {
		if newest == nil || f.StartedAt.After(newest.StartedAt) {
			newest = f
		}
	}
	if newest == nil {
		return "", nil
	}
	prewarm, ok := r.cfg.Prewarm(newest.Meta.Prewarm)
	if !ok {
		return "", nil
	}
	return prewarm.Agent, nil
}

func (r *Runner) canonical(q question) (question, error) {
	code, ok := r.cfg.Repos.CodeRepo(q.Repo)
	if !ok {
		return question{}, reject(UnknownRepo, "%s is not a code repository in shared/repos.yaml", q.Repo)
	}
	q.Repo = code.Repo
	q.Ref = fmt.Sprintf("%s#%d", code.Repo, q.Number)
	return q, nil
}

func (r *Runner) claim(comment int64) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.ctx.Err(); err != nil {
		return false, err
	}
	if r.active[comment] {
		return false, nil
	}
	files, err := sessions.Matching(r.Dir(), func(m *sessions.Meta) bool {
		return m.Kind == sessions.KindQuestion && m.Question == comment
	})
	if err != nil {
		return false, err
	}
	for _, f := range files {
		if _, done := f.CompletedAt(r.cfg.Goals.Question.CompletionTools); done || r.reg.Live(f.ID) {
			return false, nil
		}
	}
	r.active[comment] = true
	r.wg.Add(1)
	return true, nil
}

func (r *Runner) release(comment int64) {
	r.mu.Lock()
	delete(r.active, comment)
	r.mu.Unlock()
	r.wg.Done()
}

func (r *Runner) spec(ctx context.Context, q question, prewarm config.Prewarm, source *sessions.File, ws prewarms.ForkWorkspace) (sessions.Spec, error) {
	issue, err := r.gh.Issue(ctx, q.Repo, q.Number)
	if err != nil {
		return sessions.Spec{}, fmt.Errorf("read %s: %w", q.Ref, err)
	}
	opening, cont, err := r.cfg.Goals.Question.Render(config.QuestionVars{
		Issue: q.Ref, IssueTitle: issue.Title, IssueBody: issue.Body, Question: q.Question, Tier: q.Tier,
	})
	if err != nil {
		return sessions.Spec{}, err
	}
	opening = prewarms.AppendDeltaNotice(opening, ws.Delta)
	var fp *sessions.Fingerprint
	if source.Meta != nil {
		fp = source.Meta.Fingerprint
	}
	meta := sessions.Meta{
		Kind: sessions.KindQuestion, Ref: q.Ref, Question: q.Comment, Prewarm: prewarm.ID, Model: prewarm.Model,
		Tier: q.Tier, Fingerprint: fp,
	}
	prewarms.ApplyDeltaMeta(&meta, ws.Delta)
	a, _ := r.cfg.Agent(prewarm.Agent)
	rt := r.cfg.Runtime
	return sessions.Spec{
		Model: prewarm.Model, SystemPrompt: a.Prompt, Tools: a.Tools,
		SessionDir: filepath.Join(r.Dir(), prewarm.ID), Cwd: ws.Dir,
		ForkFrom:        source.Path,
		CompletionTools: r.cfg.Goals.Question.CompletionTools, Opening: opening, Continue: cont,
		Meta:               meta,
		GitHub:             r.githubEnv,
		MaxContinuePrompts: rt.MaxContinuePrompts,
		MaxDuration:        rt.SessionTimeout(),
	}, nil
}

func (r *Runner) Recover(ctx context.Context) {
	for _, cr := range r.cfg.Repos.Code {
		r.RecoverRepo(ctx, cr.Repo)
	}
}

func (r *Runner) RecoverRepo(ctx context.Context, repo string) {
	cr, ok := r.cfg.Repos.CodeRepo(repo)
	if !ok {
		return
	}
	issues, err := r.gh.OpenIssues(ctx, cr.Repo)
	if err != nil {
		slog.Error("recover questions: list issues", "repo", cr.Repo, "err", err)
		return
	}
	for _, is := range issues {
		ref := fmt.Sprintf("%s#%d", cr.Repo, is.Number)
		comments, err := r.gh.Comments(ctx, cr.Repo, is.Number)
		if err != nil {
			slog.Error("recover questions: list comments", "issue", ref, "err", err)
			continue
		}
		list := make([]markers.Comment, len(comments))
		for i, c := range comments {
			list[i] = markers.Comment{ID: c.ID, Body: c.Body}
		}
		pending, invalid := markers.Pending(list)
		for _, inv := range invalid {
			slog.Error("invalid marker ignored", "issue", ref, "comment", inv.Comment, "err", inv.Err)
		}
		for _, p := range pending {
			out, err := r.Submit(ctx, Request{Issue: ref, Comment: p.Comment, Question: p.Question, Tier: string(p.Tier)})
			var rejected *RejectedError
			switch {
			case errors.As(err, &rejected):
				slog.Warn("recover questions: skipped", "issue", ref, "question", p.Comment, "reason", rejected.Message)
			case err != nil:
				slog.Error("recover questions: start failed", "issue", ref, "question", p.Comment, "err", err)
			case out == Started:
				slog.Info("recover questions: started", "issue", ref, "question", p.Comment)
			case out == Exists:
				slog.Info("recover questions: session running or done", "issue", ref, "question", p.Comment)
			}
		}
	}
}
