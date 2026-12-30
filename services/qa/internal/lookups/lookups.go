package lookups

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/prewarms"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/sessions"
)

type Request struct {
	Seat     string `json:"seat"`
	Model    string `json:"model"`
	Repo     string `json:"repo"`
	Question string `json:"question"`
	Agenda   string `json:"agenda"`
	Agent    string `json:"agent"`
}

type Result struct {
	Agent   string `json:"agent"`
	Session string `json:"session"`
	Facts   string `json:"facts"`
}

type Rejection int

const (
	Invalid Rejection = iota
	NoAgent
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

type SessionFailed struct{ Reason string }

func (e *SessionFailed) Error() string { return e.Reason }

type Runner struct {
	cfg      *config.Config
	reg      *sessions.Registry
	prewarms *prewarms.Manager
	sem      chan struct{}
}

func New(cfg *config.Config, reg *sessions.Registry, p *prewarms.Manager) *Runner {
	return &Runner{cfg: cfg, reg: reg, prewarms: p, sem: make(chan struct{}, cfg.Runtime.MaxConcurrentLookups)}
}

func (r *Runner) acquire(ctx context.Context) (func(), error) {
	select {
	case r.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		<-r.sem
		return nil, err
	}
	return func() { <-r.sem }, nil
}

func (r *Runner) Read(ctx context.Context, req Request) (Result, error) {
	for _, f := range []struct{ name, value string }{
		{"seat", req.Seat}, {"model", req.Model}, {"repo", req.Repo}, {"question", req.Question}, {"agenda", req.Agenda},
	} {
		if f.value == "" {
			return Result{}, reject(Invalid, "%s is required", f.name)
		}
	}
	route, ok := r.cfg.ResolveRoute(req.Repo, req.Agent, func(config.Route) string { return req.Model })
	switch {
	case !ok && req.Agent != "":
		return Result{}, reject(NoAgent, "routing.yaml does not route %s to agent %s", req.Repo, req.Agent)
	case !ok:
		return Result{}, reject(NoAgent, "routing.yaml has no agent for %s", req.Repo)
	}
	prewarmID := config.PrewarmID(route.Agent, route.Repo, req.Model)
	prewarm, ok := r.cfg.Prewarm(prewarmID)
	if !ok {
		return Result{}, reject(PrewarmNotReady, "agent %s has no prewarm for %s with model %s", route.Agent, route.Repo, req.Model)
	}
	source, err := r.prewarms.ForkSource(prewarmID)
	if err != nil {
		return Result{}, err
	}
	if source == nil {
		return Result{}, reject(PrewarmNotReady, "prewarm %s is not ready", prewarmID)
	}
	a, _ := r.cfg.Agent(prewarm.Agent)
	opening, cont, err := r.cfg.Goals.Lookup.Render(config.LookupVars{Seat: req.Seat, Agenda: req.Agenda, Repo: route.Repo, Question: req.Question})
	if err != nil {
		return Result{}, err
	}
	releaseSlot, err := r.acquire(ctx)
	if err != nil {
		return Result{}, err
	}
	defer releaseSlot()
	ws, release, err := r.prewarms.ForkWorkspace(ctx, prewarm, source)
	if err != nil {
		return Result{}, err
	}
	defer release()
	opening = prewarms.AppendDeltaNotice(opening, ws.Delta)
	meta := sessions.Meta{Kind: sessions.KindLookup, Ref: req.Agenda, Prewarm: prewarmID, Model: prewarm.Model, Seat: req.Seat}
	prewarms.ApplyDeltaMeta(&meta, ws.Delta)
	rt := r.cfg.Runtime
	res, err := r.reg.Run(ctx, sessions.Spec{
		Model: prewarm.Model, SystemPrompt: a.Prompt, Tools: a.Tools,
		SessionDir: filepath.Join(rt.SessionsDir, "lookup", prewarmID), Cwd: ws.Dir,
		ForkFrom:        source.Path,
		CompletionTools: r.cfg.Goals.Lookup.CompletionTools, Opening: opening, Continue: cont,
		Meta:               meta,
		MaxContinuePrompts: rt.MaxContinuePrompts,
		MaxDuration:        rt.SessionTimeout(),
	})
	if err != nil {
		var f *sessions.Failure
		if errors.As(err, &f) {
			return Result{}, &SessionFailed{Reason: f.Reason}
		}
		return Result{}, err
	}
	var args struct {
		Facts string `json:"facts"`
	}
	if err := json.Unmarshal(res.Args, &args); err != nil {
		return Result{}, &SessionFailed{Reason: fmt.Sprintf("%s arguments: %v", strings.Join(r.cfg.Goals.Lookup.CompletionTools, "/"), err)}
	}
	r.prewarms.MaybeAutoRewarm(ctx, prewarmID)
	return Result{Agent: prewarm.Agent, Session: res.SessionID, Facts: args.Facts}, nil
}
