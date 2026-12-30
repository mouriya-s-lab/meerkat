package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/mouriya-s-lab/meerkat/services/council/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/github"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/markers"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/queue"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/review"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/sessions"
)

type GitHub interface {
	ProjectItems(ctx context.Context, projectID string) ([]github.Item, error)
	IssueItem(ctx context.Context, repo string, number int, projectID string) (github.Item, bool, error)
	EachComment(ctx context.Context, repo string, number int, fn func(body string, createdAt time.Time) error) error
	BlockedBy(ctx context.Context, repo string, number int) ([]github.IssueRef, error)
	SetText(ctx context.Context, projectID, itemID, fieldID, text string) error
	SetOption(ctx context.Context, projectID, itemID, fieldID, optionID string) error
}

type Reviews interface {
	Run(ctx context.Context, j review.Job)
}

type record struct {
	itemID      string
	updatedAt   time.Time
	comments    int
	lastComment string
	issue       queue.Issue
}

type liveReview struct {
	number int
	ref    queue.Ref
	user   bool
	cancel context.CancelCauseFunc
	done   chan struct{}
}

type Daemon struct {
	cfg      *config.Config
	gh       GitHub
	project  github.Project
	reviews  Reviews
	started  time.Time
	events   chan int
	commands chan command
	stopped  chan struct{}
	finished chan *liveReview
	queue    atomic.Pointer[queue.Queue]

	records map[int]record
	live    map[int]*liveReview
	dirty   map[int]bool
	retries map[queue.Ref]bool
}

func New(ctx context.Context, cfg *config.Config, gh GitHub, project github.Project, reviews Reviews) (*Daemon, error) {
	d := &Daemon{
		cfg: cfg, gh: gh, project: project, reviews: reviews, started: time.Now(),
		events: make(chan int, 64), commands: make(chan command), stopped: make(chan struct{}), finished: make(chan *liveReview),
		records: map[int]record{}, live: map[int]*liveReview{}, dirty: map[int]bool{}, retries: map[queue.Ref]bool{},
	}
	if err := d.rebuild(ctx); err != nil {
		return nil, fmt.Errorf("startup rebuild: %w", err)
	}
	d.admitAndPublish(ctx)
	return d, nil
}

func (d *Daemon) Queue() queue.Queue {
	if q := d.queue.Load(); q != nil {
		return *q
	}
	return queue.Queue{}
}

func (d *Daemon) Notify(ctx context.Context, number int) error {
	select {
	case d.events <- number:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (d *Daemon) Run(ctx context.Context) {
	tick := time.NewTicker(d.cfg.Runtime.Daemon.RebuildInterval())
	defer tick.Stop()
	d.schedule(ctx, d.started)
	for {
		var p pass
		select {
		case <-ctx.Done():
			close(d.stopped)
			d.shutdown()
			return
		case <-tick.C:
			p = d.fullRebuild(ctx)
		case c := <-d.commands:
			p = d.execute(ctx, c)
		case n := <-d.events:
			if err := d.refresh(ctx, n); err != nil {
				slog.Error("issue refresh failed", "issue", n, "err", err)
			}
		case lr := <-d.finished:
			if d.live[lr.number] == lr {
				delete(d.live, lr.number)
			}
			slog.Info("review ended", "issue", lr.ref)
			if err := d.refreshDecided(ctx, lr.number); err != nil {
				slog.Error("issue refresh failed", "issue", lr.number, "err", err)
			}
		}
		if p.skip {
			continue
		}
		d.retryDirty(ctx)
		d.admitAndPublish(ctx)
		d.schedule(ctx, p.resumeBefore)
	}
}

type pass struct {
	skip         bool
	resumeBefore time.Time
}

func (d *Daemon) fullRebuild(ctx context.Context) pass {
	if err := d.rebuild(ctx); err != nil {
		slog.Error("full rebuild failed; keeping the previous copy", "err", err)
		return pass{skip: true}
	}
	slog.Info("full rebuild", "issues", len(d.records))
	return pass{resumeBefore: d.started}
}

func (d *Daemon) retryDirty(ctx context.Context) {
	for n := range d.dirty {
		if err := d.refresh(ctx, n); err != nil {
			slog.Error("stale issue refresh failed; it is not scheduled until a refresh succeeds", "issue", n, "err", err)
		}
	}
}

func (d *Daemon) shutdown() {
	at := time.Now().UTC()
	for _, lr := range d.live {
		lr.cancel(sessions.Shutdown(at))
	}
	ctx, cancel := context.WithTimeout(context.Background(), d.cfg.Runtime.Daemon.ShutdownTimeout())
	defer cancel()
	for _, lr := range d.live {
		select {
		case <-lr.done:
			continue
		case <-ctx.Done():
		}
		select {
		case <-lr.done:
		default:
			slog.Error("review still running at shutdown timeout; exiting without it", "issue", lr.ref)
		}
	}
}

func (d *Daemon) refreshDecided(ctx context.Context, number int) error {
	if err := d.refresh(ctx, number); err != nil {
		return err
	}
	r, ok := d.records[number]
	if !ok {
		return nil
	}
	dec, ok := markers.LastDecision(r.issue.Markers)
	if !ok {
		return nil
	}
	for _, ref := range dec.Superseded {
		repo, n, ok := queue.ParseRef(ref)
		if !ok || !strings.EqualFold(repo, d.cfg.Repos.Agenda.Repo) {
			continue
		}
		if err := d.refresh(ctx, n); err != nil {
			return err
		}
	}
	return nil
}

func (d *Daemon) schedule(ctx context.Context, resumeBefore time.Time) {
	q := d.Queue()
	for ref := range d.retries {
		if e, ok := q.Find(ref); !ok || !e.State.Retryable() {
			delete(d.retries, ref)
		}
	}
	userPending := queue.UserPending(q)
	var stopped []*liveReview
	for n, lr := range d.live {
		r, known := d.records[n]
		switch {
		case !known:
			slog.Info("stopping review: the issue left the Project", "issue", lr.ref)
			lr.cancel(review.ErrLeftDeliberation)
		case r.issue.LeftDeliberation():
			slog.Info("stopping review: the issue left deliberation", "issue", lr.ref, "closed", r.issue.Closed, "status", r.issue.StatusName)
			lr.cancel(review.ErrLeftDeliberation)
		case r.issue.Kind != queue.KindProposal && r.issue.Kind != queue.KindUser:
			slog.Info("stopping review: the issue's Kind is no longer user or proposal", "issue", lr.ref)
			lr.cancel(review.ErrLeftDeliberation)
		case userPending && !lr.user:
			slog.Info("interrupting review for a user issue", "issue", lr.ref)
			lr.cancel(review.ErrInterrupted)
		default:
			continue
		}
		stopped = append(stopped, lr)
		delete(d.live, n)
	}
	for i, lr := range stopped {
		select {
		case <-lr.done:
		case <-ctx.Done():
			for _, running := range stopped[i:] {
				d.live[running.number] = running
			}
			return
		}
	}
	skip := map[queue.Ref]bool{}
	for _, lr := range d.live {
		skip[lr.ref] = true
	}
	for n := range d.dirty {
		if r, ok := d.records[n]; ok {
			skip[r.issue.Ref] = true
		}
	}
	var users []review.UserIssue
	for _, e := range q {
		if e.User() {
			users = append(users, review.UserIssue{Ref: e.Ref, Decided: e.State == queue.StateDecided})
		}
	}
	slots := d.cfg.Council.MaxConcurrentReviews - len(d.live)
	for _, c := range queue.Candidates(q, skip, resumeBefore, d.retries) {
		if slots <= 0 {
			return
		}
		_, n, ok := queue.ParseRef(string(c.Ref))
		r, known := d.records[n]
		if !ok || !known {
			continue
		}
		d.start(ctx, r, c.Start, users)
		slots--
	}
}

func (d *Daemon) start(ctx context.Context, r record, start queue.Start, users []review.UserIssue) {
	rctx, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	lr := &liveReview{number: r.issue.Number, ref: r.issue.Ref, user: r.issue.Kind == queue.KindUser, cancel: cancel, done: make(chan struct{})}
	d.live[lr.number] = lr
	delete(d.retries, r.issue.Ref)
	job := review.Job{
		Ref: r.issue.Ref, ItemID: r.itemID, Agenda: r.issue.Agenda, Start: start,
		UserIssues: slices.Clone(users),
	}
	slog.Info("review starting", "issue", lr.ref, "start", start)
	go func() {
		defer cancel(nil)
		d.reviews.Run(rctx, job)
		close(lr.done)
		select {
		case d.finished <- lr:
		case <-ctx.Done():
		}
	}()
}

func (d *Daemon) rebuild(ctx context.Context) error {
	items, err := d.gh.ProjectItems(ctx, d.project.ID)
	if err != nil {
		return err
	}
	records := make(map[int]record, len(items))
	reread := 0
	for _, it := range items {
		if !strings.EqualFold(it.Repo, d.cfg.Repos.Agenda.Repo) {
			continue
		}
		if r, ok := d.reuse(it); ok {
			if r.issue.OpenUndecided() {
				if r.issue.BlockedBy, err = d.blockedBy(ctx, it); err != nil {
					return err
				}
			}
			records[it.Number] = r
			continue
		}
		r, err := d.read(ctx, it)
		if err != nil {
			return err
		}
		records[it.Number] = r
		reread++
	}
	d.records = records
	clear(d.dirty)
	slog.Info("full rebuild", "issues", len(records), "reread", reread)
	return nil
}

func (d *Daemon) reuse(it github.Item) (record, bool) {
	prev, ok := d.records[it.Number]
	if !ok || d.dirty[it.Number] || it.UpdatedAt.IsZero() || !it.UpdatedAt.Equal(prev.updatedAt) ||
		it.Comments != prev.comments || it.LastComment != prev.lastComment {
		return record{}, false
	}
	return d.patchedRecord(prev, it), true
}

func (d *Daemon) patchedRecord(prev record, it github.Item) record {
	p := d.cfg.Project.Fields
	r := prev
	r.itemID = it.ID
	r.updatedAt = it.UpdatedAt
	r.issue.Kind = kindOf(p.Kind.Options, it.Fields[p.Kind.Name])
	r.issue.Status = statusOf(p.Status.Options, it.Fields[p.Status.Name])
	r.issue.StatusName = it.Fields[p.Status.Name]
	r.issue.Agenda = it.Fields[p.Agenda.Name]
	r.issue.Closed = it.Closed
	return r
}

func (d *Daemon) refresh(ctx context.Context, number int) error {
	if err := d.reread(ctx, number); err != nil {
		d.dirty[number] = true
		return err
	}
	delete(d.dirty, number)
	return nil
}

func (d *Daemon) reread(ctx context.Context, number int) error {
	it, ok, err := d.gh.IssueItem(ctx, d.cfg.Repos.Agenda.Repo, number, d.project.ID)
	if err != nil {
		return err
	}
	if !ok {
		delete(d.records, number)
		slog.Info("issue refreshed: not in the Project", "issue", number)
		return nil
	}
	r, err := d.read(ctx, it)
	if err != nil {
		return err
	}
	d.records[number] = r
	slog.Info("issue refreshed", "issue", r.issue.Ref)
	return nil
}

func (d *Daemon) read(ctx context.Context, it github.Item) (record, error) {
	p := d.cfg.Project.Fields
	ref := queue.FormatRef(it.Repo, it.Number)
	is := queue.Issue{
		Ref:        ref,
		Number:     it.Number,
		Kind:       kindOf(p.Kind.Options, it.Fields[p.Kind.Name]),
		Status:     statusOf(p.Status.Options, it.Fields[p.Status.Name]),
		StatusName: it.Fields[p.Status.Name],
		Agenda:     it.Fields[p.Agenda.Name],
		Closed:     it.Closed,
	}
	if is.Kind == queue.KindNone {
		slog.Info("issue has no Kind; not on the agenda", "issue", ref, "field", p.Kind.Name, "value", it.Fields[p.Kind.Name])
	}
	err := d.gh.EachComment(ctx, it.Repo, it.Number, func(body string, createdAt time.Time) error {
		m, err := markers.Parse(body)
		switch {
		case errors.Is(err, markers.ErrNoMarker):
		case err != nil:
			slog.Error("ignoring malformed marker", "issue", ref, "err", err)
		default:
			is.Markers = append(is.Markers, m)
			if m.Kind() == markers.KindReview {
				is.ReviewAt = createdAt
			}
		}
		return nil
	})
	if err != nil {
		return record{}, err
	}
	if is.BlockedBy, err = d.blockedBy(ctx, it); err != nil {
		return record{}, err
	}
	return record{itemID: it.ID, updatedAt: it.UpdatedAt, comments: it.Comments, lastComment: it.LastComment, issue: is}, nil
}

func (d *Daemon) blockedBy(ctx context.Context, it github.Item) ([]queue.Ref, error) {
	blockers, err := d.gh.BlockedBy(ctx, it.Repo, it.Number)
	if err != nil {
		return nil, err
	}
	var refs []queue.Ref
	for _, b := range blockers {
		refs = append(refs, queue.FormatRef(b.Repo, b.Number))
	}
	return refs, nil
}

func kindOf(o config.KindOptions, name string) queue.Kind {
	switch name {
	case "":
		return queue.KindNone
	case o.User:
		return queue.KindUser
	case o.Proposal:
		return queue.KindProposal
	case o.Implementation:
		return queue.KindImplementation
	}
	return queue.KindNone
}

func statusOf(o config.StatusOptions, name string) queue.Status {
	switch name {
	case "":
		return queue.StatusNone
	case o.Todo:
		return queue.StatusTodo
	case o.InProgress:
		return queue.StatusInProgress
	case o.Done:
		return queue.StatusDone
	case o.Superseded:
		return queue.StatusSuperseded
	}
	return queue.StatusNone
}

func (d *Daemon) admitAndPublish(ctx context.Context) {
	if err := d.admit(ctx); err != nil {
		slog.Error("admission failed", "err", err)
	}
	snap := queue.Snapshot{AgendaPrefix: d.cfg.Council.Agenda.Prefix}
	for _, s := range d.cfg.Seats {
		snap.Seats = append(snap.Seats, queue.Seat{ID: s.ID, CanVote: s.Has(config.RightVote)})
	}
	for _, r := range d.records {
		snap.Issues = append(snap.Issues, r.issue)
	}
	q := queue.Build(snap)
	d.queue.Store(&q)
}

func (d *Daemon) admit(ctx context.Context) error {
	a := d.cfg.Council.Agenda
	next := a.First
	var pending []int
	for n, r := range d.records {
		if k := queue.AgendaNumber(a.Prefix, r.issue.Agenda); k >= next {
			next = k + 1
		}
		if (r.issue.Kind == queue.KindUser || r.issue.Kind == queue.KindProposal) && r.issue.Agenda == "" {
			pending = append(pending, n)
		}
	}
	slices.Sort(pending)
	todoName := d.cfg.Project.Fields.Status.Options.Todo
	for _, n := range pending {
		r := d.records[n]
		agenda := fmt.Sprintf("%s%d", a.Prefix, next)
		if r.issue.Status == queue.StatusNone && r.issue.StatusName == "" {
			if err := d.gh.SetOption(ctx, d.project.ID, r.itemID, d.project.Status.ID, d.project.Status.Options[todoName]); err != nil {
				return fmt.Errorf("admit %s: set %s: %w", r.issue.Ref, todoName, err)
			}
			r.issue.Status, r.issue.StatusName = queue.StatusTodo, todoName
			d.records[n] = r
		}
		if err := d.gh.SetText(ctx, d.project.ID, r.itemID, d.project.Agenda, agenda); err != nil {
			return fmt.Errorf("admit %s: set %s: %w", r.issue.Ref, agenda, err)
		}
		r.issue.Agenda = agenda
		d.records[n] = r
		next++
		slog.Info("admitted", "issue", r.issue.Ref, "agenda", agenda, "status", r.issue.StatusName)
	}
	return nil
}
