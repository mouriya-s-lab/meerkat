package review

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mouriya-s-lab/meerkat/services/council/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/github"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/markers"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/queue"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/sessions"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/tally"
)

type GitHub interface {
	Issue(ctx context.Context, repo string, number int) (github.Issue, error)
	Comment(ctx context.Context, repo string, id int64) (string, error)
	EachComment(ctx context.Context, repo string, number int, fn func(body string, createdAt time.Time) error) error
	PostComment(ctx context.Context, repo string, number int, body string) (int64, error)
	SetOption(ctx context.Context, projectID, itemID, fieldID, optionID string) error
}

type Tally interface {
	RecordVote(ctx context.Context, ref queue.Ref, seat string, version int, rows []markers.VoteRow) error
	RecordRuling(ctx context.Context, ref queue.Ref, seat string, version int, rows []markers.RulingRow) error
	Publish(ctx context.Context, p tally.Publication) error
}

var ErrInterrupted = errors.New("interrupted for a user issue")

var ErrLeftDeliberation = errors.New("the issue left deliberation")

type UserIssue struct {
	Ref     queue.Ref `json:"ref"`
	Decided bool      `json:"decided"`
}

type Job struct {
	Ref        queue.Ref
	ItemID     string
	Agenda     string
	Start      queue.Start
	UserIssues []UserIssue
}

type Runner struct {
	cfg      *config.Config
	gh       GitHub
	project  github.Project
	sessions *sessions.Registry
	tally    Tally

	checkoutMu sync.Mutex
	cloneBase  string
}

func New(cfg *config.Config, gh GitHub, project github.Project, reg *sessions.Registry, t Tally) *Runner {
	return &Runner{cfg: cfg, gh: gh, project: project, sessions: reg, tally: t, cloneBase: "https://github.com/"}
}

var detachedWriteTimeout = 5 * time.Minute

func detached(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), detachedWriteTimeout)
}

type StepKind int

const (
	StepDraft StepKind = iota
	StepVote
	StepDone
)

type Step struct {
	Kind    StepKind
	Round   int
	Version int
	Draft   *markers.Draft
	Pending []string
}

func Derive(ms []markers.Marker, voters []string) Step {
	round := 1
	if r, ok := markers.LastReview(ms); ok && r.Round > 0 {
		round = r.Round
	}
	var draft *markers.Draft
	for _, m := range ms {
		if d, ok := m.(markers.Draft); ok && (draft == nil || d.Version > draft.Version) {
			draft = &d
		}
	}
	if draft == nil || draft.Version < round {
		next := 1
		if draft != nil {
			next = draft.Version + 1
		}
		return Step{Kind: StepDraft, Round: round, Version: next, Draft: draft}
	}
	st := Step{Kind: StepDone, Round: round, Version: draft.Version, Draft: draft}
	if draft.Withdrawn != nil {
		return st
	}
	voted := map[string]bool{}
	for _, m := range ms {
		if v, ok := m.(markers.Vote); ok && v.Version == draft.Version {
			voted[v.Seat] = true
		}
	}
	for _, s := range voters {
		if !voted[s] {
			st.Pending = append(st.Pending, s)
		}
	}
	if len(st.Pending) > 0 {
		st.Kind = StepVote
	}
	return st
}

func (r *Runner) Run(ctx context.Context, j Job) {
	repo, n, ok := queue.ParseRef(string(j.Ref))
	if !ok {
		slog.Error("review: bad issue ref", "issue", j.Ref)
		return
	}
	p := &run{Runner: r, job: j, repo: repo, number: n}
	round, open, err := p.run(ctx)
	if p.cwd != "" {
		defer r.removeWorktree(n)
	}
	if err == nil {
		return
	}
	cause := context.Cause(ctx)
	if errors.Is(cause, ErrLeftDeliberation) {
		slog.Info("review stopped: the issue left deliberation", "issue", j.Ref, "killed", open)
		return
	}
	end, post := endMarker(cause, err, round, open)
	if !post {
		slog.Info("review stopped with the daemon", "issue", j.Ref, "err", err)
		return
	}
	var text string
	switch end.Event {
	case markers.ReviewInterrupted:
		slog.Info("review interrupted", "issue", j.Ref, "killed", open)
		text = fmt.Sprintf("因用户议题抢占，第 %d 轮评审已暂停；被中止的会话列在标记里，定案后按配置恢复。", round)
	case markers.ReviewFailed:
		slog.Error("review failed", "issue", j.Ref, "err", err, "running", open)
		if p.decisionPosted(ctx) {
			slog.Info("review failure not posted: the issue already carries its meerkat:decision; a full rebuild finishes the publish", "issue", j.Ref)
			return
		}
		text = fmt.Sprintf("第 %d 轮评审失败：\n\n```text\n%s\n```", round, *end.Error)
	case markers.ReviewStarted, markers.ReviewResumed, markers.ReviewBlocked:
		panic(fmt.Sprintf("review end marker %q", end.Event))
	}
	wctx, cancel := detached(ctx)
	defer cancel()
	if err := p.postReview(wctx, end, text); err != nil {
		slog.Error("review: post failed", "issue", j.Ref, "event", end.Event, "err", err)
	}
}

func (p *run) decisionPosted(ctx context.Context) bool {
	rctx, cancel := detached(ctx)
	defer cancel()
	is, err := p.read(rctx)
	if err != nil {
		slog.Warn("review: re-reading the issue for a decision failed", "issue", p.job.Ref, "err", err)
		return false
	}
	_, ok := markers.LastDecision(is.markers)
	return ok
}

func endMarker(cause, err error, round int, open []markers.ReviewSession) (end markers.Review, post bool) {
	switch {
	case errors.Is(cause, ErrInterrupted):
		if open == nil {
			open = []markers.ReviewSession{}
		}
		return markers.Review{Event: markers.ReviewInterrupted, Round: round, Sessions: open}, true
	case errors.Is(cause, sessions.ErrShutdown):
		return markers.Review{}, false
	}
	reason := err.Error()
	return markers.Review{Event: markers.ReviewFailed, Round: round, Sessions: []markers.ReviewSession{}, Error: &reason}, true
}

type run struct {
	*Runner
	job    Job
	repo   string
	number int
	cwd    string
}

type issue struct {
	title, body string
	escalation  *markers.Escalation
	question    *config.EscalationData
	markers     []markers.Marker
}

func (p *run) run(ctx context.Context) (int, []markers.ReviewSession, error) {
	is, err := p.read(ctx)
	if err != nil {
		return 1, nil, err
	}
	st := Derive(is.markers, p.voters())
	var forks []markers.ReviewSession
	switch p.job.Start {
	case queue.StartConvene:
		st.Round = 1
		inProgress := p.cfg.Project.Fields.Status.Options.InProgress
		if err := p.gh.SetOption(ctx, p.project.ID, p.job.ItemID, p.project.Status.ID, p.project.Status.Options[inProgress]); err != nil {
			return st.Round, nil, fmt.Errorf("set %s: %w", inProgress, err)
		}
		started := markers.Review{Event: markers.ReviewStarted, Round: 1, Sessions: []markers.ReviewSession{}}
		if err := p.postReview(ctx, started, "开始第 1 轮评审。"); err != nil {
			return st.Round, nil, err
		}
	case queue.StartResume:
		last, ok := markers.LastReview(is.markers)
		if ok && last.Event == markers.ReviewInterrupted && p.cfg.Council.Resume == config.ResumeFork {
			forks = last.Sessions
		}
		_, decided := markers.LastDecision(is.markers)
		if !decided && (st.Kind != StepDone || ok && last.Event != markers.ReviewStarted && last.Event != markers.ReviewResumed) {
			resumed := markers.Review{Event: markers.ReviewResumed, Round: st.Round, Sessions: []markers.ReviewSession{}}
			if err := p.postReview(ctx, resumed, fmt.Sprintf("恢复第 %d 轮评审。", st.Round)); err != nil {
				return st.Round, nil, err
			}
		}
	}
	if p.cwd, err = p.syncCheckout(ctx, p.number); err != nil {
		return st.Round, nil, err
	}
	for {
		if is, err = p.read(ctx); err != nil {
			return st.Round, nil, err
		}
		st = Derive(is.markers, p.voters())
		switch st.Kind {
		case StepDone:
			decided, open, err := p.decide(ctx, st, is, forks)
			if err != nil || decided {
				return st.Round, open, err
			}
		case StepDraft:
			if open, err := p.draft(ctx, st, is, forks); err != nil {
				return st.Round, open, err
			}
		case StepVote:
			if open, err := p.vote(ctx, st, is, forks); err != nil {
				return st.Round, open, err
			}
		}
		forks = nil
	}
}

func (p *run) decide(ctx context.Context, st Step, is issue, forks []markers.ReviewSession) (decided bool, open []markers.ReviewSession, err error) {
	var (
		votes   []markers.Vote
		rulings []markers.Ruling
		posted  *markers.Decision
	)
	for _, m := range is.markers {
		switch m := m.(type) {
		case markers.Vote:
			votes = append(votes, m)
		case markers.Ruling:
			rulings = append(rulings, m)
		case markers.Decision:
			if m.Version == st.Version {
				posted = &m
			}
		}
	}
	if posted != nil {
		return true, nil, p.publish(ctx, st, posted.Rows, true)
	}
	var users []string
	for _, u := range p.job.UserIssues {
		users = append(users, string(u.Ref))
	}
	switch o := tally.Evaluate(*st.Draft, votes, rulings, p.cfg.Seats, p.cfg.Tally, users, st.Round).(type) {
	case tally.Arbitrate:
		slog.Info("tally: category dispute", "issue", p.job.Ref, "version", st.Version, "rows", len(o.Disputes))
		open, err := p.arbitrate(ctx, st, is, o.Disputes, forks)
		return false, open, err
	case tally.Revise:
		round := st.Round + 1
		slog.Info("tally: counterexamples; next round", "issue", p.job.Ref, "version", st.Version, "rows", o.Rows, "round", round)
		started := markers.Review{Event: markers.ReviewStarted, Round: round, Sessions: []markers.ReviewSession{}}
		return false, nil, p.postReview(ctx, started, fmt.Sprintf("开始第 %d 轮评审：修订决策表第 %d 版的反例（%s）。", round, st.Version, strings.Join(o.Rows, "、")))
	case tally.Decide:
		return true, nil, p.publish(ctx, st, o.Rows, false)
	default:
		panic(fmt.Sprintf("unknown tally outcome %T", o))
	}
}

func (p *run) publish(ctx context.Context, st Step, rows []markers.DecisionRow, posted bool) error {
	if ctx.Err() != nil && (!posted || !errors.Is(context.Cause(ctx), ErrInterrupted)) {
		return context.Cause(ctx)
	}
	pctx, cancel := detached(ctx)
	stop := context.AfterFunc(ctx, func() {
		if !errors.Is(context.Cause(ctx), ErrInterrupted) {
			cancel()
		}
	})
	defer func() {
		stop()
		cancel()
	}()
	return p.tally.Publish(pctx, tally.Publication{Ref: p.job.Ref, Agenda: p.job.Agenda, Draft: *st.Draft, Rows: rows})
}

func (p *run) arbitrate(ctx context.Context, st Step, is issue, disputes []tally.Dispute, forks []markers.ReviewSession) ([]markers.ReviewSession, error) {
	seat, _ := p.cfg.Seat(p.cfg.Tally.Arbitration.Seat)
	var rs *markers.ReviewSession
	res, err := p.session(ctx, config.KindArbitrate, seat, st, is, fork(forks, config.KindArbitrate, seat.ID), disputes, func(s markers.ReviewSession) { rs = &s })
	if err != nil {
		var open []markers.ReviewSession
		if rs != nil {
			open = []markers.ReviewSession{*rs}
		}
		return open, err
	}
	if res.ToolName != config.ToolRuling {
		return nil, fmt.Errorf("arbitrate session %s ended with %s, not %s", res.SessionID, res.ToolName, config.ToolRuling)
	}
	var a struct {
		Rows []markers.RulingRow `json:"rows"`
	}
	if err := json.Unmarshal(res.Args, &a); err != nil {
		return nil, fmt.Errorf("%s arguments of session %s: %w", res.ToolName, res.SessionID, err)
	}
	if err := rulingCovers(a.Rows, disputes, p.cfg.Tally.Categories); err != nil {
		return nil, fmt.Errorf("%s of session %s: %w", res.ToolName, res.SessionID, err)
	}
	wctx, cancel := detached(ctx)
	defer cancel()
	return nil, p.tally.RecordRuling(wctx, p.job.Ref, seat.ID, st.Version, a.Rows)
}

func rulingCovers(rows []markers.RulingRow, disputes []tally.Dispute, categories []string) error {
	want := map[string]bool{}
	for _, d := range disputes {
		want[d.Row.ID] = true
	}
	seen := map[string]bool{}
	for _, r := range rows {
		switch {
		case !want[r.Row]:
			return fmt.Errorf("row %s is not disputed", r.Row)
		case seen[r.Row]:
			return fmt.Errorf("row %s is ruled twice", r.Row)
		case !slices.Contains(categories, r.Category):
			return fmt.Errorf("row %s: category %q is not one of %s", r.Row, r.Category, strings.Join(categories, ", "))
		}
		seen[r.Row] = true
	}
	if len(seen) != len(want) {
		return fmt.Errorf("rules %d of %d disputed rows", len(seen), len(want))
	}
	return nil
}

func (p *run) voters() []string {
	var ids []string
	for _, s := range p.cfg.Seats {
		if s.Has(config.RightVote) {
			ids = append(ids, s.ID)
		}
	}
	return ids
}

func (p *run) read(ctx context.Context) (issue, error) {
	gi, err := p.gh.Issue(ctx, p.repo, p.number)
	if err != nil {
		return issue{}, err
	}
	is := issue{title: gi.Title, body: gi.Body}
	if m, err := markers.Parse(gi.Body); err == nil {
		if e, ok := m.(markers.Escalation); ok {
			repo, _, ok := queue.ParseRef(e.Issue)
			if !ok {
				return issue{}, fmt.Errorf("escalation issue %q is not owner/repo#n", e.Issue)
			}
			text, err := p.gh.Comment(ctx, repo, e.Question)
			if err != nil {
				return issue{}, err
			}
			is.escalation = &e
			is.question = &config.EscalationData{Issue: e.Issue, Question: e.Question, QuestionText: text}
		}
	}
	if err := p.gh.EachComment(ctx, p.repo, p.number, func(body string, _ time.Time) error {
		m, err := markers.Parse(body)
		switch {
		case errors.Is(err, markers.ErrNoMarker):
		case err != nil:
			slog.Error("ignoring malformed marker", "issue", p.job.Ref, "err", err)
		default:
			is.markers = append(is.markers, m)
		}
		return nil
	}); err != nil {
		return issue{}, err
	}
	return is, nil
}

func (p *run) draft(ctx context.Context, st Step, is issue, forks []markers.ReviewSession) ([]markers.ReviewSession, error) {
	seat, kind := p.cfg.DraftSeat(), config.KindDraft
	if st.Draft != nil {
		kind = config.KindRevise
	}
	var rs *markers.ReviewSession
	res, err := p.session(ctx, kind, seat, st, is, fork(forks, kind, seat.ID), nil, func(s markers.ReviewSession) { rs = &s })
	if err != nil {
		var open []markers.ReviewSession
		if rs != nil {
			open = []markers.ReviewSession{*rs}
		}
		return open, err
	}
	if res.ToolName != config.ToolDraft {
		return nil, fmt.Errorf("draft session %s ended with %s, not %s", res.SessionID, res.ToolName, config.ToolDraft)
	}
	wctx, cancel := detached(ctx)
	defer cancel()
	return nil, p.postDraft(wctx, st, res)
}

type draftArgs struct {
	Rows       []markers.Row    `json:"rows"`
	Supersedes []string         `json:"supersedes"`
	Resolve    *markers.Resolve `json:"resolve"`
	Withdrawn  *string          `json:"withdrawn"`
}

func normalizeDeliver(args json.RawMessage) ([]markers.Row, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(args, &obj); err != nil {
		return nil, err
	}
	var rawRows []json.RawMessage
	if incoming, ok := obj["rows"]; !ok || incoming == nil {
		rawRows = []json.RawMessage{}
	} else if err := json.Unmarshal(incoming, &rawRows); err != nil {
		return nil, err
	}
	rows := make([]markers.Row, 0, len(rawRows))
	for i, raw := range rawRows {
		var row map[string]json.RawMessage
		if err := json.Unmarshal(raw, &row); err != nil {
			return nil, fmt.Errorf("rows[%d]: %w", i, err)
		}
		if _, ok := row["deliver"]; !ok {
			row["deliver"] = json.RawMessage("null")
		}
		var r markers.Row
		if fixed, err := json.Marshal(row); err != nil {
			return nil, fmt.Errorf("rows[%d]: %w", i, err)
		} else if err = json.Unmarshal(fixed, &r); err != nil {
			return nil, fmt.Errorf("rows[%d]: %w", i, err)
		}
		rows = append(rows, r)
	}
	return rows, nil
}

func (p *run) postDraft(ctx context.Context, st Step, res sessions.Result) error {
	var a draftArgs
	if err := json.Unmarshal(res.Args, &a); err != nil {
		return fmt.Errorf("%s arguments of session %s: %w", res.ToolName, res.SessionID, err)
	}
	if a.Rows == nil {
		a.Rows = []markers.Row{}
	}
	if a.Supersedes == nil {
		a.Supersedes = []string{}
	}
	if a.Withdrawn != nil && st.Draft == nil {
		return fmt.Errorf("session %s: withdrawn must be null: only a revise session may withdraw the agenda", res.SessionID)
	}
	rows, err := normalizeDeliver(res.Args)
	if err != nil {
		return fmt.Errorf("%s arguments of session %s: %w", res.ToolName, res.SessionID, err)
	}
	a.Rows = rows
	is, err := p.read(ctx)
	if err != nil {
		return err
	}
	highest := 0
	for _, m := range is.markers {
		if d, ok := m.(markers.Draft); ok && d.Version > highest {
			highest = d.Version
		}
	}
	if highest >= st.Round {
		slog.Info("draft dropped: the round already has one", "issue", p.job.Ref, "session", res.SessionID, "version", highest)
		return nil
	}
	d := markers.Draft{Version: highest + 1, Rows: a.Rows, Supersedes: a.Supersedes, Resolve: a.Resolve, Withdrawn: a.Withdrawn}
	body, err := markers.Comment(tally.DraftText(d), d)
	if err != nil {
		return fmt.Errorf("draft of session %s: %w", res.SessionID, err)
	}
	id, err := p.gh.PostComment(ctx, p.repo, p.number, body)
	if err != nil {
		return err
	}
	slog.Info("draft posted", "issue", p.job.Ref, "version", d.Version, "comment", id, "session", res.SessionID)
	return nil
}

func (p *run) vote(ctx context.Context, st Step, is issue, forks []markers.ReviewSession) ([]markers.ReviewSession, error) {
	type slot struct {
		rs   *markers.ReviewSession
		done bool
	}
	var (
		mu    sync.Mutex
		slots = make([]slot, len(st.Pending))
		first error
		wg    sync.WaitGroup
	)
	for i, id := range st.Pending {
		seat, _ := p.cfg.Seat(id)
		wg.Go(func() {
			res, err := p.session(ctx, config.KindVote, seat, st, is, fork(forks, config.KindVote, id), nil, func(s markers.ReviewSession) {
				mu.Lock()
				slots[i].rs = &s
				mu.Unlock()
			})
			if err == nil {
				wctx, cancelWrite := detached(ctx)
				err = p.recordVote(wctx, st, seat.ID, res)
				cancelWrite()
			}
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				slots[i].done = true
				return
			}
			if first == nil {
				first = err
			}
		})
	}
	wg.Wait()
	var open []markers.ReviewSession
	for _, s := range slots {
		if s.rs != nil && !s.done {
			open = append(open, *s.rs)
		}
	}
	if ctx.Err() != nil {
		return open, context.Cause(ctx)
	}
	return open, first
}

func (p *run) recordVote(ctx context.Context, st Step, seat string, res sessions.Result) error {
	if res.ToolName != config.ToolVote {
		return fmt.Errorf("vote session %s ended with %s, not %s", res.SessionID, res.ToolName, config.ToolVote)
	}
	var a struct {
		Rows []markers.VoteRow `json:"rows"`
	}
	if err := json.Unmarshal(res.Args, &a); err != nil {
		return fmt.Errorf("%s arguments of session %s: %w", res.ToolName, res.SessionID, err)
	}
	if a.Rows == nil {
		a.Rows = []markers.VoteRow{}
	}
	return p.tally.RecordVote(ctx, p.job.Ref, seat, st.Version, a.Rows)
}

func (p *run) forkFile(kind config.SessionKind, seat string, fork *markers.ReviewSession) string {
	if fork == nil || fork.File == "" {
		return ""
	}
	if _, err := os.Stat(fork.File); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return fork.File
		}
		slog.Warn("session fork source missing, starting a fresh session",
			"issue", p.job.Ref, "kind", kind, "seat", seat, "fork", fork.File, "err", err)
		return ""
	}
	return fork.File
}

func fork(forks []markers.ReviewSession, kind config.SessionKind, seat string) *markers.ReviewSession {
	i := slices.IndexFunc(forks, func(s markers.ReviewSession) bool { return s.Kind == string(kind) && s.Seat == seat })
	if i < 0 {
		return nil
	}
	return &forks[i]
}

type sessionContext struct {
	Ref        queue.Ref           `json:"ref"`
	Seat       string              `json:"seat"`
	Rights     []config.Right      `json:"rights"`
	AgendaRepo string              `json:"agendaRepo"`
	Repos      contextRepos        `json:"repos"`
	RepoAccess config.RepoAccess   `json:"repoAccess"`
	UserIssues []UserIssue         `json:"userIssues"`
	Draft      *markers.Draft      `json:"draft"`
	Escalation *markers.Escalation `json:"escalation"`
	Categories []string            `json:"categories"`
	Disputed   []string            `json:"disputed"`
}

type contextRepos struct {
	Code   []string `json:"code"`
	Design []string `json:"design"`
	OMP    []string `json:"omp"`
}

func (p *run) session(ctx context.Context, kind config.SessionKind, seat config.Seat, st Step, is issue, fork *markers.ReviewSession, disputes []tally.Dispute, onReady func(markers.ReviewSession)) (sessions.Result, error) {
	goal := p.cfg.Goals.Of(kind)
	data := config.OpeningData{
		Ref: string(p.job.Ref), Title: is.title, Body: is.body, Agenda: p.job.Agenda,
		Round: st.Round, Version: st.Version, MaxRounds: p.cfg.Tally.MaxRounds, Escalation: is.question,
		Categories: p.cfg.Tally.Categories,
	}
	disputed := []string{}
	switch kind {
	case config.KindDraft:
	case config.KindVote:
	case config.KindRevise:
		var votes []markers.Vote
		for _, m := range is.markers {
			if v, ok := m.(markers.Vote); ok {
				votes = append(votes, v)
			}
		}
		for _, c := range tally.Counterexamples(*st.Draft, votes, p.cfg.Seats) {
			data.Counterexamples = append(data.Counterexamples, config.CounterexampleData{Seat: c.Seat, Row: c.Row, Counterexample: c.Text})
		}
	case config.KindArbitrate:
		for _, d := range disputes {
			dd := config.DisputeData{Row: d.Row, Seat: d.Seat}
			if d.Citation != nil {
				dd.Citation = *d.Citation
			}
			if d.Classification != nil {
				dd.Classification = *d.Classification
			}
			data.Disputes = append(data.Disputes, dd)
			disputed = append(disputed, d.Row.ID)
		}
	default:
		panic(fmt.Sprintf("unknown session kind %q", kind))
	}
	if st.Draft != nil {
		b, err := json.Marshal(st.Draft)
		if err != nil {
			return sessions.Result{}, err
		}
		data.Draft = string(b)
	}
	render, forkFile := goal.RenderOpening, ""
	if fork != nil {
		if forkFile = p.forkFile(kind, seat.ID, fork); forkFile != "" {
			render = goal.RenderResume
		}
	}
	opening, err := render(data)
	if err != nil {
		return sessions.Result{}, fmt.Errorf("%s template: %w", kind, err)
	}

	dir := filepath.Join(p.cfg.Runtime.SessionsDir, strconv.Itoa(p.number))
	contextFile := filepath.Join(dir, "context", fmt.Sprintf("%s-%s-r%d-v%d.json", kind, seat.ID, st.Round, st.Version))
	b, err := json.Marshal(p.contextOf(seat, st, is, disputed))
	if err != nil {
		return sessions.Result{}, err
	}
	if err := os.MkdirAll(filepath.Dir(contextFile), 0o755); err != nil {
		return sessions.Result{}, err
	}
	if err := os.WriteFile(contextFile, b, 0o644); err != nil {
		return sessions.Result{}, err
	}

	slog.Info("session starting", "issue", p.job.Ref, "kind", kind, "seat", seat.ID, "round", st.Round, "version", st.Version, "fork", forkFile)
	return p.sessions.Run(ctx, sessions.Spec{
		Model:           seat.Model,
		SystemPrompt:    seat.Prompt,
		Tools:           seat.Tools,
		PluginTools:     kind.PluginTools(),
		SessionDir:      dir,
		Cwd:             p.cwd,
		ForkFrom:        forkFile,
		CompletionTools: goal.CompletionTools,
		Opening:         opening,
		Continue:        goal.Continue,
		Meta: sessions.Meta{
			Kind: kind, Seat: seat.ID, Model: seat.Model, Ref: string(p.job.Ref), Round: st.Round, Version: st.Version,
		},
		ContextFile:           contextFile,
		QAURL:                 p.cfg.Runtime.QAURL,
		MaxContinuePrompts:    p.cfg.Runtime.MaxContinuePrompts,
		SessionTimeoutSeconds: p.cfg.Runtime.SessionTimeoutSeconds,
		OnReady: func(id, file string) {
			slog.Info("session ready", "issue", p.job.Ref, "kind", kind, "seat", seat.ID, "session", id, "file", file)
			onReady(markers.ReviewSession{Seat: seat.ID, Kind: string(kind), Session: id, File: file})
		},
	})
}

func (p *run) contextOf(seat config.Seat, st Step, is issue, disputed []string) sessionContext {
	access, _ := p.cfg.RepoAccessFor(seat.ID)
	if access.Others == nil {
		access.Others = []string{}
	}
	if access.Content == nil {
		access.Content = []config.Content{}
	}
	users := p.job.UserIssues
	if users == nil {
		users = []UserIssue{}
	}
	sc := sessionContext{
		Ref: p.job.Ref, Seat: seat.ID, Rights: seat.Rights, AgendaRepo: p.cfg.Repos.Agenda.Repo,
		Repos: contextRepos{Code: []string{}, Design: p.cfg.Repos.Design, OMP: p.cfg.Repos.OMP},
		RepoAccess: access, UserIssues: users, Draft: st.Draft, Escalation: is.escalation,
		Categories: p.cfg.Tally.Categories, Disputed: disputed,
	}
	if sc.Repos.Design == nil {
		sc.Repos.Design = []string{}
	}
	if sc.Repos.OMP == nil {
		sc.Repos.OMP = []string{}
	}
	for _, c := range p.cfg.Repos.Code {
		sc.Repos.Code = append(sc.Repos.Code, c.Repo)
	}
	return sc
}

func (p *run) postReview(ctx context.Context, end markers.Review, text string) error {
	body, err := markers.Comment(text, end)
	if err != nil {
		return err
	}
	id, err := p.gh.PostComment(ctx, p.repo, p.number, body)
	if err != nil {
		return err
	}
	slog.Info("review posted", "issue", p.job.Ref, "event", end.Event, "round", end.Round, "comment", id)
	return nil
}

func (r *Runner) checkoutDir() string {
	return filepath.Join(r.cfg.Runtime.CheckoutDir, filepath.FromSlash(r.cfg.Repos.Agenda.Repo))
}

func (r *Runner) worktreeDir(number int) string {
	return filepath.Join(r.cfg.Runtime.CheckoutDir, filepath.FromSlash(r.cfg.Repos.Agenda.Repo)+".reviews", strconv.Itoa(number))
}

func (r *Runner) syncCheckout(ctx context.Context, number int) (string, error) {
	r.checkoutMu.Lock()
	defer r.checkoutMu.Unlock()
	dir := r.checkoutDir()
	if _, err := os.Stat(filepath.Join(dir, ".git")); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
			return "", err
		}
		if err := git(ctx, "", "clone", r.cloneBase+r.cfg.Repos.Agenda.Repo+".git", dir); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	}
	if err := git(ctx, dir, "fetch", "--prune", "origin"); err != nil {
		return "", err
	}
	if err := git(ctx, dir, "remote", "set-head", "origin", "--auto"); err != nil {
		return "", err
	}
	wt := r.worktreeDir(number)
	if _, err := os.Stat(filepath.Join(wt, ".git")); errors.Is(err, os.ErrNotExist) {
		if err := git(ctx, dir, "worktree", "prune"); err != nil {
			return "", err
		}
		if err := os.MkdirAll(filepath.Dir(wt), 0o755); err != nil {
			return "", err
		}
		return wt, git(ctx, dir, "worktree", "add", "--force", "--detach", wt, "origin/HEAD")
	} else if err != nil {
		return "", err
	}
	return wt, git(ctx, wt, "reset", "--hard", "origin/HEAD")
}

func (r *Runner) removeWorktree(number int) {
	r.checkoutMu.Lock()
	defer r.checkoutMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := git(ctx, r.checkoutDir(), "worktree", "remove", "--force", r.worktreeDir(number)); err != nil {
		slog.Warn("review: removing the review's worktree failed", "issue", number, "err", err)
	}
}

func git(ctx context.Context, dir string, args ...string) error {
	if dir != "" {
		args = append([]string{"-C", dir}, args...)
	}
	out, err := exec.CommandContext(ctx, "git", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}
