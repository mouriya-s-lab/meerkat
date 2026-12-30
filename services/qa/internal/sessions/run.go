package sessions

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mouriya-s-lab/meerkat/packages/acprpc"
	"github.com/mouriya-s-lab/meerkat/packages/agentrpc"
	"github.com/mouriya-s-lab/meerkat/packages/omprpc"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/mcptools"
)

type Spec struct {
	Model, SystemPrompt string
	Tools               []string
	SessionDir, Cwd     string
	ForkFrom            string
	CompletionTools     []string
	Opening, Continue   string
	Meta                Meta
	GitHub              json.RawMessage
	Env                 []string
	MaxContinuePrompts  int
	MaxDuration         time.Duration
}

type Result struct {
	SessionID   string
	SessionFile string
	Args        json.RawMessage
}

type Failure struct {
	SessionID string
	Reason    string
}

func (f *Failure) Error() string { return f.Reason }

type Registry struct {
	launchLink config.LaunchLink
	runners    Runners
	mu         sync.Mutex
	live       map[string]bool
	running    map[string]int
}

type Runners struct {
	OMP   agentrpc.Runner
	Agy   agentrpc.Runner
	Tools func(mcptools.Session) agentrpc.Toolset
}

func OMPRunner(o config.OMP) omprpc.Runner {
	return omprpc.Runner{
		Bin:             o.Bin,
		AgentDir:        o.AgentDir,
		Extension:       o.Extension,
		ExtraExtensions: o.Extensions,
		ReadyTimeout:    o.ReadyTimeout(),
		ExitGrace:       o.ExitGrace(),
	}
}

func NewRegistry(launchLink config.LaunchLink, r Runners) *Registry {
	return &Registry{launchLink: launchLink, runners: r, live: map[string]bool{}, running: map[string]int{}}
}

func (r *Registry) Running(model func(string) bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for m := range r.running {
		if model(m) {
			return true
		}
	}
	return false
}

func (r *Registry) track(model string) func() {
	r.mu.Lock()
	r.running[model]++
	r.mu.Unlock()
	return func() {
		r.mu.Lock()
		if r.running[model]--; r.running[model] == 0 {
			delete(r.running, model)
		}
		r.mu.Unlock()
	}
}

func (r *Registry) spec(s Spec, meta, launchLink []byte) (agentrpc.Runner, agentrpc.SessionSpec, error) {
	spec := agentrpc.SessionSpec{
		Model: s.Model, SystemPromptFile: s.SystemPrompt, SessionDir: s.SessionDir, Cwd: s.Cwd, ForkFrom: s.ForkFrom,
		CompletionTools: s.CompletionTools, Opening: s.Opening, Continue: s.Continue, Meta: meta,
		MaxContinuePrompts: s.MaxContinuePrompts, MaxDuration: s.MaxDuration,
	}
	if !acprpc.IsAgyModel(s.Model) {
		spec.Tools = slices.Concat(s.Tools, config.MeerkatTools)
		spec.Env = []string{
			"MEERKAT_KIND=" + string(s.Meta.Kind),
			"MEERKAT_COMPLETION_TOOLS=" + strings.Join(s.CompletionTools, ","),
			"MEERKAT_CONTINUE=" + s.Continue,
			"MEERKAT_LAUNCH_LINK=" + string(launchLink),
		}
		if s.GitHub != nil {
			spec.Env = append(spec.Env, "MEERKAT_GITHUB="+string(s.GitHub))
		}
		spec.Env = append(spec.Env, s.Env...)
		return r.runners.OMP, spec, nil
	}
	if r.runners.Agy == nil || r.runners.Tools == nil {
		return nil, spec, fmt.Errorf("model %s needs the agy runtime, which qa/runtime.yaml does not configure", s.Model)
	}
	raw, err := json.Marshal(struct {
		Meta   json.RawMessage `json:"meta"`
		GitHub json.RawMessage `json:"github,omitempty"`
		Link   json.RawMessage `json:"link"`
	}{meta, s.GitHub, launchLink})
	if err != nil {
		return nil, spec, err
	}
	var session mcptools.Session
	if err := json.Unmarshal(raw, &session); err != nil {
		return nil, spec, err
	}
	spec.Tools, spec.Toolset, spec.Env = s.Tools, r.runners.Tools(session), s.Env
	return r.runners.Agy, spec, nil
}

func (r *Registry) Run(ctx context.Context, s Spec) (Result, error) {
	started := time.Now().UTC()
	if err := os.MkdirAll(s.SessionDir, 0o755); err != nil {
		return Result{}, &Failure{Reason: err.Error()}
	}
	meta, err := json.Marshal(s.Meta)
	if err != nil {
		return Result{}, &Failure{Reason: err.Error()}
	}
	launchLink, err := json.Marshal(r.launchLink)
	if err != nil {
		return Result{}, &Failure{Reason: err.Error()}
	}
	runner, spec, err := r.spec(s, meta, launchLink)
	if err != nil {
		return Result{}, &Failure{Reason: err.Error()}
	}
	defer r.track(s.Model)()
	var sessionID, sessionFile string
	spec.OnReady = func(id, file string) {
		sessionID, sessionFile = id, file
		r.mu.Lock()
		r.live[id] = true
		r.mu.Unlock()
	}
	res, err := runner.Run(ctx, spec)
	if err != nil && sessionFile != "" {
		rec := failureRecord{
			Reason: err.Error(), At: time.Now().UTC(),
			ID: sessionID, Kind: s.Meta.Kind, Prewarm: s.Meta.Prewarm, Ref: s.Meta.Ref,
			Seat: s.Meta.Seat, Question: s.Meta.Question, Tier: s.Meta.Tier,
			Model: s.Meta.Model, StartedAt: started,
		}
		if rec.Model == "" {
			rec.Model = s.Model
		}
		if werr := writeFailure(sessionFile, rec); werr != nil {
			slog.Error("record session failure", "session", sessionID, "err", werr)
		}
	}
	if sessionID != "" {
		r.mu.Lock()
		delete(r.live, sessionID)
		r.mu.Unlock()
	}
	if err != nil {
		return Result{}, &Failure{SessionID: sessionID, Reason: err.Error()}
	}
	return Result{SessionID: res.SessionID, SessionFile: res.SessionFile, Args: res.Args}, nil
}

type Summary struct {
	ID        string     `json:"id"`
	Kind      Kind       `json:"kind"`
	Label     string     `json:"label"`
	Model     string     `json:"model"`
	StartedAt time.Time  `json:"startedAt"`
	EndedAt   *time.Time `json:"endedAt"`
	State     string     `json:"state"`
	Error     *string    `json:"error"`
	Ref       *string    `json:"ref"`
	Parent    *string    `json:"parent"`
	Usage     *Usage     `json:"usage,omitempty"`
}

func (r *Registry) List(dir string, completionTools map[Kind][]string, limit int) ([]Summary, error) {
	cands, err := Newest(dir)
	if err != nil {
		return nil, err
	}
	files := make([]*File, 0, min(limit, len(cands)))
	for _, c := range cands {
		if len(files) == limit {
			break
		}
		f, ok, err := c.Parse()
		if err != nil {
			return nil, err
		}
		if ok {
			files = append(files, f)
		}
	}
	return r.summaries(files, completionTools), nil
}

func (r *Registry) summaries(files []*File, completionTools map[Kind][]string) []Summary {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Summary, 0, len(files))
	for _, f := range files {
		s := Summary{ID: f.ID, StartedAt: f.StartedAt, Usage: f.Usage}
		if f.ParentSession != "" {
			parent := f.ParentSession
			s.Parent = &parent
		}
		var label string
		if m := f.Meta; m != nil {
			s.Kind, s.Model = m.Kind, m.Model
			label = m.Prewarm
			if m.Ref != "" {
				ref := m.Ref
				s.Ref = &ref
				label = ref
			}
		}
		s.Label = string(s.Kind) + " " + label
		switch _, done := f.CompletedAt(completionTools[s.Kind]); {
		case r.live[f.ID]:
			s.State = "running"
		case done:
			s.State = "done"
			ended := f.LastAt
			s.EndedAt = &ended
		default:
			s.State = "failed"
			errText := f.LastError
			if f.Failure != "" {
				errText = f.Failure
			}
			if errText == "" {
				errText = "session ended without calling " + strings.Join(completionTools[s.Kind], " or ")
			}
			s.Error = &errText
			ended := f.LastAt
			if !f.FailedAt.IsZero() {
				ended = f.FailedAt
			}
			s.EndedAt = &ended
		}
		out = append(out, s)
	}
	return out
}

func (r *Registry) Live(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.live[id]
}

func FindFile(dir, id string) (string, bool, error) {
	var found string
	lr := newLineReader(headerBuf)
	err := walk(dir, func(path string) error {
		h, err := readHeader(path, lr)
		if skipped(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if h.id != id {
			return nil
		}
		found = path
		return fs.SkipAll
	}, nil)
	if err != nil {
		return "", false, err
	}
	return found, found != "", nil
}
