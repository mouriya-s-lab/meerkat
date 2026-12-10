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
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/mcptools"
)

// Spec is one session to run until one of its goal tools succeeds.
type Spec struct {
	Model, SystemPrompt string
	Tools               []string
	SessionDir, Cwd     string
	ForkFrom            string   // base session file for forks; empty for bases
	GoalTools           []string // any one succeeding completes the session
	Opening, Continue   string
	Meta                Meta
	GitHub              json.RawMessage
	Env                 []string // extra environment of the runtime child, KEY=VALUE
	MaxContinuePrompts  int
	MaxDuration         time.Duration // bounds the session from start to its goal tool
}

// Result is a session that reached its goal: Args are the goal tool call's arguments.
type Result struct {
	SessionID   string
	SessionFile string
	Args        json.RawMessage
}

// Failure is a session that ended without its goal. SessionID is empty when omp failed before
// creating the session.
type Failure struct {
	SessionID string
	Reason    string
}

func (f *Failure) Error() string { return f.Reason }

// Registry runs sessions and remembers, for this process lifetime, which are live. Everything
// else about a session comes from its file and the failure record beside it. Every session it
// starts sees the configured launch link: an omp child as MEERKAT_LAUNCH_LINK, an agy session
// through its tools.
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
		GoalTools: s.GoalTools, Opening: s.Opening, Continue: s.Continue, Meta: meta,
		MaxContinuePrompts: s.MaxContinuePrompts, MaxDuration: s.MaxDuration,
	}
	if !acprpc.IsAgyModel(s.Model) {
		spec.Tools = slices.Concat(s.Tools, config.MeerkatTools)
		spec.Env = []string{
			"MEERKAT_KIND=" + string(s.Meta.Kind),
			"MEERKAT_GOAL_TOOL=" + strings.Join(s.GoalTools, ","),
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
		return nil, spec, fmt.Errorf("model %s needs the agy runtime, which guardians/runtime.yaml does not configure", s.Model)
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

// Run starts the session's runtime per s (omp, or agy for agy/ models) and records, while it
// runs, that the session is live and, if it fails, why (at FailurePath of its session file).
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
	// The failure record is written before the session stops being live, so a listing never sees
	// a finished failed session without its reason and end time. omp writes nothing once killed,
	// so this moment, not the session file's last entry, is when the session ended. The record
	// carries what Run knew from its Spec, so the session lists even when omp never wrote its
	// file.
	if err != nil && sessionFile != "" {
		rec := failureRecord{
			Reason: err.Error(), At: time.Now().UTC(),
			ID: sessionID, Kind: s.Meta.Kind, Base: s.Meta.Base, Ref: s.Meta.Ref,
			Seat: s.Meta.Seat, Ask: s.Meta.Ask, Tier: s.Meta.Tier,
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

// Summary is one row of GET /v1/sessions.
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

// List derives session rows from the session files under dir, newest first, at most limit rows.
// Only the files that make the rows are parsed; the rest are known by their header. A session
// whose file omp never wrote lists from its failure record alone.
func (r *Registry) List(dir string, goalTools map[Kind][]string, limit int) ([]Summary, error) {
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
	return r.summaries(files, goalTools), nil
}

// summaries derives one row per file, in order.
func (r *Registry) summaries(files []*File, goalTools map[Kind][]string) []Summary {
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
			label = m.Base
			if m.Ref != "" {
				ref := m.Ref
				s.Ref = &ref
				label = ref
			}
		}
		s.Label = string(s.Kind) + " " + label
		switch _, done := f.GoalAt(goalTools[s.Kind]); {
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
				errText = "session ended without calling " + strings.Join(goalTools[s.Kind], " or ")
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

// Live reports whether the session id is held by a running process.
func (r *Registry) Live(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.live[id]
}

// FindFile returns the session file under dir whose header id is id, reading headers only. A
// failure record without its session file names no openable log, so orphan entries never match.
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
