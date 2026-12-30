package daemon

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/mouriya-s-lab/meerkat/services/council/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/github"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/markers"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/queue"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/review"
)

type fakeReviews struct {
	started chan review.Job
	ended   chan error
}

func (f *fakeReviews) Run(ctx context.Context, j review.Job) {
	f.started <- j
	<-ctx.Done()
	f.ended <- context.Cause(ctx)
}

type write struct{ item, field, value string }

type fakeGitHub struct {
	items         []github.Item
	comments      map[int][]github.Comment
	blockers      map[int][]github.IssueRef
	writes        []write
	projectCalls  int
	commentsCalls map[int]int
	blockedCalls  map[int]int
	readErr       map[int]error
	setTextErr    error
}

func (f *fakeGitHub) ProjectItems(context.Context, string) ([]github.Item, error) {
	f.projectCalls++
	return f.items, nil
}

func (f *fakeGitHub) IssueItem(_ context.Context, repo string, n int, _ string) (github.Item, bool, error) {
	if err := f.readErr[n]; err != nil {
		return github.Item{}, false, err
	}
	for _, it := range f.items {
		if it.Repo == repo && it.Number == n {
			return it, true, nil
		}
	}
	return github.Item{}, false, nil
}

func (f *fakeGitHub) EachComment(_ context.Context, _ string, n int, fn func(string, time.Time) error) error {
	if f.commentsCalls != nil {
		f.commentsCalls[n]++
	}
	for _, c := range f.comments[n] {
		if err := fn(c.Body, c.CreatedAt); err != nil {
			return err
		}
	}
	return nil
}

func (f *fakeGitHub) BlockedBy(_ context.Context, _ string, n int) ([]github.IssueRef, error) {
	if f.blockedCalls != nil {
		f.blockedCalls[n]++
	}
	return f.blockers[n], nil
}

func (f *fakeGitHub) SetText(_ context.Context, _, item, field, text string) error {
	if f.setTextErr != nil {
		return f.setTextErr
	}
	f.writes = append(f.writes, write{item, field, text})
	return nil
}

func (f *fakeGitHub) SetOption(_ context.Context, _, item, field, option string) error {
	f.writes = append(f.writes, write{item, field, option})
	return nil
}

func testConfig() *config.Config {
	cfg := &config.Config{}
	cfg.Repos.Agenda.Repo = "o/agenda"
	cfg.Council.Agenda = config.Agenda{Prefix: "D", First: 1}
	cfg.Runtime.Daemon.RebuildIntervalSeconds = 60
	f := &cfg.Project.Fields
	f.Status.Name, f.Kind.Name, f.Agenda.Name = "Status", "Kind", "Agenda"
	f.Status.Options = config.StatusOptions{Todo: "Todo", InProgress: "In Progress", Done: "Done", Superseded: "Superseded"}
	f.Kind.Options = config.KindOptions{User: "User", Proposal: "Proposal", Implementation: "Implementation"}
	cfg.Seats = []config.Seat{{ID: "A", Rights: []config.Right{config.RightVote}}}
	return cfg
}

var project = github.Project{
	ID:     "P",
	Status: github.Select{ID: "S", Options: map[string]string{"Todo": "todo-id"}},
	Agenda: "AG",
}

func TestAdmission(t *testing.T) {
	gh := &fakeGitHub{
		items: []github.Item{
			{ID: "i1", Repo: "o/agenda", Number: 1, Fields: map[string]string{"Kind": "Proposal", "Agenda": "D3", "Status": "Done"}},
			{ID: "i4", Repo: "o/agenda", Number: 4, Fields: map[string]string{"Kind": "User"}},
			{ID: "i2", Repo: "o/agenda", Number: 2, Fields: map[string]string{"Kind": "Proposal"}},
			{ID: "i3", Repo: "o/agenda", Number: 3, Fields: map[string]string{}},
			{ID: "i5", Repo: "o/agenda", Number: 5, Fields: map[string]string{"Kind": "Implementation"}},
			{ID: "x9", Repo: "o/other", Number: 9, Fields: map[string]string{"Kind": "Proposal"}},
			{ID: "i6", Repo: "o/agenda", Number: 6, Fields: map[string]string{"Kind": "Proposal", "Status": "Done"}},
		},
		blockers: map[int][]github.IssueRef{4: {{Repo: "o/agenda", Number: 1}}},
	}
	d, err := New(context.Background(), testConfig(), gh, project, &fakeReviews{})
	if err != nil {
		t.Fatal(err)
	}
	want := []write{
		{"i2", "S", "todo-id"}, {"i2", "AG", "D4"},
		{"i4", "S", "todo-id"}, {"i4", "AG", "D5"},
		{"i6", "AG", "D6"},
	}
	if !reflect.DeepEqual(gh.writes, want) {
		t.Fatalf("writes = %v, want %v", gh.writes, want)
	}
	q := d.Queue()
	got := map[queue.Ref]string{}
	for _, e := range q {
		got[e.Ref] = *e.Agenda + " " + *e.Status + " " + string(e.State)
	}
	wantQ := map[queue.Ref]string{"o/agenda#1": "D3 Done decided", "o/agenda#2": "D4 Todo held", "o/agenda#4": "D5 Todo ready", "o/agenda#6": "D6 Done decided"}
	if !reflect.DeepEqual(got, wantQ) {
		t.Fatalf("queue = %v, want %v", got, wantQ)
	}
	if q[0].Ref != "o/agenda#4" {
		t.Errorf("user issue not first: %v", q[0].Ref)
	}

	gh.items[1].Fields = map[string]string{"Kind": "User", "Agenda": "D5", "Status": "Todo"}
	gh.items[2].Fields = map[string]string{"Kind": "Proposal", "Agenda": "D4", "Status": "Todo"}
	gh.items[6].Fields = map[string]string{"Kind": "Proposal", "Agenda": "D6", "Status": "Done"}
	gh.writes = nil
	if err := d.rebuild(context.Background()); err != nil {
		t.Fatal(err)
	}
	d.admitAndPublish(context.Background())
	if len(gh.writes) != 0 {
		t.Fatalf("second rebuild wrote %v", gh.writes)
	}

	gh.items = gh.items[1:]
	if err := d.refresh(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	d.admitAndPublish(context.Background())
	if len(d.Queue()) != 3 {
		t.Fatalf("queue after refresh = %v", d.Queue())
	}
}

func TestScheduleInterruptsForUserIssue(t *testing.T) {
	gh := &fakeGitHub{items: []github.Item{
		{ID: "i1", Repo: "o/agenda", Number: 1, Fields: map[string]string{"Kind": "Proposal", "Agenda": "D1", "Status": "Todo"}},
		{ID: "i2", Repo: "o/agenda", Number: 2, Fields: map[string]string{"Kind": "Proposal", "Agenda": "D2", "Status": "Todo"}},
		{ID: "i3", Repo: "o/agenda", Number: 3, Fields: map[string]string{"Kind": "Proposal", "Agenda": "D3", "Status": "Todo"}},
	}}
	cfg := testConfig()
	cfg.Council.MaxConcurrentReviews = 2
	fr := &fakeReviews{started: make(chan review.Job, 8), ended: make(chan error, 8)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d, err := New(ctx, cfg, gh, project, fr)
	if err != nil {
		t.Fatal(err)
	}

	d.schedule(ctx, d.started)
	got := map[queue.Ref]queue.Start{}
	for range 2 {
		j := <-fr.started
		got[j.Ref] = j.Start
	}
	if want := map[queue.Ref]queue.Start{"o/agenda#1": queue.StartConvene, "o/agenda#2": queue.StartConvene}; !reflect.DeepEqual(got, want) {
		t.Fatalf("started %v, want %v", got, want)
	}
	if len(d.live) != 2 {
		t.Fatalf("live = %d", len(d.live))
	}

	gh.items = append(gh.items, github.Item{ID: "i4", Repo: "o/agenda", Number: 4, Fields: map[string]string{"Kind": "User", "Agenda": "D4", "Status": "Todo"}})
	if err := d.refresh(ctx, 4); err != nil {
		t.Fatal(err)
	}
	d.admitAndPublish(ctx)
	d.schedule(ctx, time.Time{})
	for range 2 {
		if cause := <-fr.ended; !errors.Is(cause, review.ErrInterrupted) {
			t.Errorf("cause = %v", cause)
		}
	}
	j := <-fr.started
	if j.Ref != "o/agenda#4" || j.Start != queue.StartConvene || len(j.UserIssues) != 1 || j.UserIssues[0].Decided {
		t.Fatalf("user job = %+v", j)
	}
	if len(d.live) != 1 || d.live[4] == nil || !d.live[4].user {
		t.Fatalf("live after interrupt = %v", d.live)
	}
}

func TestReviewEndRefreshesSupersededIssues(t *testing.T) {
	gh := &fakeGitHub{items: []github.Item{
		{ID: "i1", Repo: "o/agenda", Number: 1, Fields: map[string]string{"Kind": "Proposal", "Agenda": "D1", "Status": "Todo"}},
		{ID: "i2", Repo: "o/agenda", Number: 2, Fields: map[string]string{"Kind": "User", "Agenda": "D2", "Status": "In Progress"}},
	}}
	cfg := testConfig()
	cfg.Council.MaxConcurrentReviews = 1
	fr := &fakeReviews{started: make(chan review.Job, 8), ended: make(chan error, 8)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d, err := New(ctx, cfg, gh, project, fr)
	if err != nil {
		t.Fatal(err)
	}
	if st := entryState(d.Queue(), "o/agenda#1"); st != queue.StateHeld {
		t.Fatalf("proposal issue before the decision = %q, want held", st)
	}

	decision, err := markers.Comment("", markers.Decision{
		Version:    1,
		Rows:       []markers.DecisionRow{{Row: "r1", Outcome: markers.OutcomePassed, Approve: 1, Threshold: 1, Reason: "approve 1 meets threshold 1"}},
		Impl:       []string{},
		Superseded: []string{"o/agenda#1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	mark, err := markers.Comment("", markers.Superseded{By: "o/agenda#2"})
	if err != nil {
		t.Fatal(err)
	}
	gh.comments = map[int][]github.Comment{1: {{Body: mark}}, 2: {{Body: decision}}}
	gh.items[0].Fields = map[string]string{"Kind": "Proposal", "Agenda": "D1", "Status": "Superseded"}
	gh.items[1].Fields = map[string]string{"Kind": "User", "Agenda": "D2", "Status": "Done"}

	if err := d.refreshDecided(ctx, 2); err != nil {
		t.Fatal(err)
	}
	d.admitAndPublish(ctx)
	d.schedule(ctx, time.Time{})
	if len(d.live) != 0 {
		t.Fatalf("reviews started after the supersede: %v", d.live)
	}
	if st := entryState(d.Queue(), "o/agenda#1"); st != queue.StateSuperseded {
		t.Fatalf("proposal issue after the decision = %q, want superseded", st)
	}
}

func entryState(q queue.Queue, ref queue.Ref) queue.State {
	for _, e := range q {
		if e.Ref == ref {
			return e.State
		}
	}
	return ""
}

func TestFailedResumesOnlyFromAnEarlierProcess(t *testing.T) {
	reason := "model not found"
	failed, err := markers.Comment("failed", markers.Review{Event: markers.ReviewFailed, Round: 1, Sessions: []markers.ReviewSession{}, Error: &reason})
	if err != nil {
		t.Fatal(err)
	}
	gh := &fakeGitHub{
		items: []github.Item{
			{ID: "i1", Repo: "o/agenda", Number: 1, Fields: map[string]string{"Kind": "Proposal", "Agenda": "D1", "Status": "In Progress"}},
			{ID: "i2", Repo: "o/agenda", Number: 2, Fields: map[string]string{"Kind": "Proposal", "Agenda": "D2", "Status": "In Progress"}},
		},
		comments: map[int][]github.Comment{
			1: {{Body: failed, CreatedAt: time.Now().Add(-time.Hour)}},
			2: {{Body: "a note"}, {Body: failed, CreatedAt: time.Now().Add(time.Hour)}, {Body: "after the marker"}},
		},
	}
	fr := &fakeReviews{started: make(chan review.Job, 8), ended: make(chan error, 8)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cfg := testConfig()
	cfg.Council.MaxConcurrentReviews = 2
	d, err := New(ctx, cfg, gh, project, fr)
	if err != nil {
		t.Fatal(err)
	}
	d.schedule(ctx, time.Time{})
	if len(d.live) != 0 {
		t.Fatalf("refresh resumed %v", d.live)
	}
	d.schedule(ctx, d.started)
	if j := <-fr.started; j.Ref != "o/agenda#1" || j.Start != queue.StartResume {
		t.Fatalf("job = %+v", j)
	}
	if len(d.live) != 1 || d.live[1] == nil {
		t.Fatalf("live = %v", d.live)
	}
}

func TestScheduleStopsReviewsOfIssuesThatLeftDeliberation(t *testing.T) {
	gh := &fakeGitHub{items: []github.Item{
		{ID: "i1", Repo: "o/agenda", Number: 1, Fields: map[string]string{"Kind": "Proposal", "Agenda": "D1", "Status": "Todo"}},
		{ID: "i2", Repo: "o/agenda", Number: 2, Fields: map[string]string{"Kind": "Proposal", "Agenda": "D2", "Status": "Todo"}},
		{ID: "i3", Repo: "o/agenda", Number: 3, Fields: map[string]string{"Kind": "Proposal", "Agenda": "D3", "Status": "Todo"}},
	}}
	cfg := testConfig()
	cfg.Council.MaxConcurrentReviews = 2
	fr := &fakeReviews{started: make(chan review.Job, 8), ended: make(chan error, 8)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d, err := New(ctx, cfg, gh, project, fr)
	if err != nil {
		t.Fatal(err)
	}
	d.schedule(ctx, d.started)
	for range 2 {
		<-fr.started
	}
	step := func(n int, resumeBefore time.Time) {
		t.Helper()
		if err := d.refresh(ctx, n); err != nil {
			t.Fatal(err)
		}
		d.admitAndPublish(ctx)
		d.schedule(ctx, resumeBefore)
	}
	stoppedBecause := func(want error) {
		t.Helper()
		if cause := <-fr.ended; !errors.Is(cause, want) {
			t.Fatalf("cause = %v, want %v", cause, want)
		}
	}

	gh.items[0].Closed = true
	step(1, time.Time{})
	stoppedBecause(review.ErrLeftDeliberation)
	if j := <-fr.started; j.Ref != "o/agenda#3" {
		t.Fatalf("started %v", j.Ref)
	}

	gh.items[1].Fields["Status"] = "Done"
	step(2, d.started)
	stoppedBecause(review.ErrLeftDeliberation)
	if len(d.live) != 1 || d.live[3] == nil {
		t.Fatalf("live = %v", d.live)
	}

	gh.items = append(gh.items, github.Item{ID: "i4", Repo: "o/agenda", Number: 4, Fields: map[string]string{"Kind": "User", "Agenda": "D4", "Status": "Todo"}})
	step(4, time.Time{})
	stoppedBecause(review.ErrInterrupted)
	if j := <-fr.started; j.Ref != "o/agenda#4" {
		t.Fatalf("started %v", j.Ref)
	}
	gh.items[3].Closed = true
	step(4, time.Time{})
	stoppedBecause(review.ErrLeftDeliberation)
	if j := <-fr.started; j.Ref != "o/agenda#3" {
		t.Fatalf("started %v", j.Ref)
	}
	if len(d.live) != 1 || d.live[3] == nil {
		t.Fatalf("live = %v", d.live)
	}
}

func TestScheduleKeepsTheReviewPublishingItsDecision(t *testing.T) {
	gh := &fakeGitHub{items: []github.Item{
		{ID: "i1", Repo: "o/agenda", Number: 1, Fields: map[string]string{"Kind": "Proposal", "Agenda": "D1", "Status": "Todo"}},
		{ID: "i2", Repo: "o/agenda", Number: 2, Fields: map[string]string{"Kind": "Proposal", "Agenda": "D2", "Status": "Todo"}},
	}}
	cfg := testConfig()
	cfg.Council.MaxConcurrentReviews = 2
	fr := &fakeReviews{started: make(chan review.Job, 8), ended: make(chan error, 8)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d, err := New(ctx, cfg, gh, project, fr)
	if err != nil {
		t.Fatal(err)
	}
	d.schedule(ctx, d.started)
	for range 2 {
		<-fr.started
	}

	decision, err := markers.Comment("", markers.Decision{
		Version:    1,
		Rows:       []markers.DecisionRow{{Row: "r1", Outcome: markers.OutcomePassed, Approve: 1, Threshold: 1, Reason: "approve 1 meets threshold 1"}},
		Impl:       []string{},
		Superseded: []string{},
	})
	if err != nil {
		t.Fatal(err)
	}
	gh.comments = map[int][]github.Comment{1: {{Body: decision}}}
	gh.items[0].Closed = true
	gh.items[0].Fields["Status"] = "In Progress"
	gh.items[1].Closed = true
	for _, n := range []int{1, 2} {
		if err := d.refresh(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	d.admitAndPublish(ctx)
	d.schedule(ctx, time.Time{})
	if cause := <-fr.ended; !errors.Is(cause, review.ErrLeftDeliberation) {
		t.Fatalf("cause = %v, want %v", cause, review.ErrLeftDeliberation)
	}
	if len(d.live) != 1 || d.live[1] == nil {
		t.Fatalf("live = %v, want only the publishing review of o/agenda#1", d.live)
	}
	select {
	case cause := <-fr.ended:
		t.Fatalf("the publishing review ended: %v", cause)
	default:
	}
}

func TestRebuildReusesUnchangedIssues(t *testing.T) {
	t1 := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	item := func(n int, updatedAt time.Time) github.Item {
		return github.Item{
			ID: fmt.Sprintf("i%d", n), Repo: "o/agenda", Number: n,
			UpdatedAt: updatedAt,
			Fields:    map[string]string{"Kind": "Proposal", "Agenda": fmt.Sprintf("D%d", n), "Status": "Todo"},
		}
	}
	gh := &fakeGitHub{
		items:         []github.Item{item(1, t1), item(2, t1)},
		comments:      map[int][]github.Comment{},
		blockers:      map[int][]github.IssueRef{},
		commentsCalls: map[int]int{},
		blockedCalls:  map[int]int{},
	}
	d, err := New(context.Background(), testConfig(), gh, project, &fakeReviews{})
	if err != nil {
		t.Fatal(err)
	}
	gh.commentsCalls = map[int]int{}
	gh.blockedCalls = map[int]int{}

	gh.items[0].Fields["Status"] = "Done"
	if err := d.rebuild(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(gh.commentsCalls) != 0 || !reflect.DeepEqual(gh.blockedCalls, map[int]int{2: 1}) {
		t.Fatalf("rebuild REST calls: comments %v blocked %v, want no comments and Blocked by of #2 only", gh.commentsCalls, gh.blockedCalls)
	}
	r := d.records[1]
	if r.issue.Status != queue.StatusDone || !r.updatedAt.Equal(t1) || r.itemID != "i1" {
		t.Fatalf("reused record not patched from the fresh item: %+v", r)
	}

	gh.items[1].UpdatedAt = t1.Add(time.Minute)
	gh.comments[2] = []github.Comment{{Body: "hello", CreatedAt: t1}}
	resetCalls(gh)
	if err := d.rebuild(context.Background()); err != nil {
		t.Fatal(err)
	}
	if gh.commentsCalls[2] != 1 || gh.blockedCalls[2] != 1 {
		t.Fatalf("reread of changed issue wrong: comments %v blocked %v", gh.commentsCalls, gh.blockedCalls)
	}
	if gh.commentsCalls[1] != 0 || gh.blockedCalls[1] != 0 {
		t.Fatalf("unchanged issue was reread: comments %v blocked %v", gh.commentsCalls, gh.blockedCalls)
	}
	if len(d.records[2].issue.Markers) != 0 {
		t.Fatalf("unexpected markers: %v", d.records[2].issue.Markers)
	}

	reviewMarker, err := markers.Comment("", markers.Review{Event: markers.ReviewStarted, Round: 1, Sessions: []markers.ReviewSession{}})
	if err != nil {
		t.Fatal(err)
	}
	gh.items[1].UpdatedAt = t1.Add(2 * time.Minute)
	gh.comments[2] = []github.Comment{{Body: reviewMarker, CreatedAt: t1.Add(time.Minute)}}
	if err := d.rebuild(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(d.records[2].issue.Markers) != 1 {
		t.Fatalf("marker lost: %v", d.records[2].issue.Markers)
	}
}

func TestRebuildRereadsWhatUpdatedAtMisses(t *testing.T) {
	t1 := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	gh := &fakeGitHub{
		items: []github.Item{{ID: "i1", Repo: "o/agenda", Number: 1, UpdatedAt: t1, Comments: 1, LastComment: "IC_1",
			Fields: map[string]string{"Kind": "Proposal", "Agenda": "D1", "Status": "Todo"}}},
		comments:      map[int][]github.Comment{1: {{Body: "first"}}},
		blockers:      map[int][]github.IssueRef{},
		commentsCalls: map[int]int{},
		blockedCalls:  map[int]int{},
	}
	ctx := context.Background()
	d, err := New(ctx, testConfig(), gh, project, &fakeReviews{})
	if err != nil {
		t.Fatal(err)
	}
	reviewMarker, err := markers.Comment("", markers.Review{Event: markers.ReviewStarted, Round: 1, Sessions: []markers.ReviewSession{}})
	if err != nil {
		t.Fatal(err)
	}
	rebuild := func(t *testing.T) {
		t.Helper()
		resetCalls(gh)
		if err := d.rebuild(ctx); err != nil {
			t.Fatal(err)
		}
	}

	gh.comments[1] = append(gh.comments[1], github.Comment{Body: reviewMarker, CreatedAt: t1})
	gh.items[0].Comments, gh.items[0].LastComment = 2, "IC_2"
	rebuild(t)
	if gh.commentsCalls[1] != 1 || len(d.records[1].issue.Markers) != 1 {
		t.Fatalf("a comment in the same second as the last read: comments calls %v, markers %v", gh.commentsCalls, d.records[1].issue.Markers)
	}

	gh.comments[1] = []github.Comment{{Body: "first"}, {Body: "replaced"}}
	gh.items[0].LastComment = "IC_3"
	rebuild(t)
	if gh.commentsCalls[1] != 1 || len(d.records[1].issue.Markers) != 0 {
		t.Fatalf("a deleted and a new comment in the same second: comments calls %v, markers %v", gh.commentsCalls, d.records[1].issue.Markers)
	}

	gh.blockers[1] = []github.IssueRef{{Repo: "o/agenda", Number: 9}}
	rebuild(t)
	if gh.commentsCalls[1] != 0 || !reflect.DeepEqual(d.records[1].issue.BlockedBy, []queue.Ref{"o/agenda#9"}) {
		t.Fatalf("a new Blocked by on an unchanged issue: comments calls %v, BlockedBy %v", gh.commentsCalls, d.records[1].issue.BlockedBy)
	}

	gh.items[0].UpdatedAt = time.Time{}
	rebuild(t)
	rebuild(t)
	if gh.commentsCalls[1] != 1 {
		t.Fatalf("an issue without updatedAt was reused: comments calls %v", gh.commentsCalls)
	}
}

func TestFullReadsAreNotIncremental(t *testing.T) {
	t1 := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	it := func(n int) github.Item {
		return github.Item{
			ID:        fmt.Sprintf("i%d", n),
			Repo:      "o/agenda",
			Number:    n,
			UpdatedAt: t1,
			Fields:    map[string]string{"Kind": "Proposal", "Agenda": fmt.Sprintf("D%d", n), "Status": "In Progress"},
		}
	}
	gh := &fakeGitHub{
		items:         []github.Item{it(1), it(2), it(3)},
		comments:      map[int][]github.Comment{},
		blockers:      map[int][]github.IssueRef{},
		commentsCalls: map[int]int{},
		blockedCalls:  map[int]int{},
	}
	d, err := New(context.Background(), testConfig(), gh, project, &fakeReviews{})
	if err != nil {
		t.Fatal(err)
	}
	if gh.commentsCalls[1] != 1 || gh.commentsCalls[2] != 1 || gh.commentsCalls[3] != 1 ||
		gh.blockedCalls[1] != 1 || gh.blockedCalls[2] != 1 || gh.blockedCalls[3] != 1 {
		t.Fatalf("startup rebuild was not a full read: comments %v blocked %v", gh.commentsCalls, gh.blockedCalls)
	}
	resetCalls(gh)

	if err := d.refresh(context.Background(), 2); err != nil {
		t.Fatal(err)
	}
	if gh.commentsCalls[2] != 1 || gh.blockedCalls[2] != 1 {
		t.Fatalf("refresh did not read the issue: comments %v blocked %v", gh.commentsCalls, gh.blockedCalls)
	}
	resetCalls(gh)

	if err := d.refreshDecided(context.Background(), 3); err != nil {
		t.Fatal(err)
	}
	if gh.commentsCalls[3] != 1 || gh.blockedCalls[3] != 1 {
		t.Fatalf("refreshDecided did not read the issue: comments %v blocked %v", gh.commentsCalls, gh.blockedCalls)
	}
}

func resetCalls(gh *fakeGitHub) {
	gh.commentsCalls = map[int]int{}
	gh.blockedCalls = map[int]int{}
}
