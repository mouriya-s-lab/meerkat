package daemon

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mouriya-s-lab/meerkat/services/council/internal/github"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/markers"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/queue"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/review"
)

type endable struct {
	job review.Job
	ctx context.Context
	end chan struct{}
}

type endableReviews struct{ started chan endable }

func (f *endableReviews) Run(ctx context.Context, j review.Job) {
	e := endable{job: j, ctx: ctx, end: make(chan struct{})}
	f.started <- e
	<-e.end
}

func nextStart(t *testing.T, started <-chan endable) endable {
	t.Helper()
	select {
	case e := <-started:
		return e
	case <-time.After(5 * time.Second):
		t.Fatal("no review started")
		return endable{}
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func proposalItem(n int, status string) github.Item {
	return github.Item{ID: "i" + string(rune('0'+n)), Repo: "o/agenda", Number: n,
		Fields: map[string]string{"Kind": "Proposal", "Agenda": "D" + string(rune('0'+n)), "Status": status}}
}

func TestFailedRefreshAfterAReviewEndsKeepsSchedulingCleanIssues(t *testing.T) {
	gh := &fakeGitHub{items: []github.Item{proposalItem(1, "Todo"), proposalItem(2, "Todo")}, readErr: map[int]error{}}
	cfg := testConfig()
	cfg.Council.MaxConcurrentReviews = 1
	cfg.Runtime.Daemon.ShutdownTimeoutSeconds = 1
	fr := &endableReviews{started: make(chan endable, 8)}
	ctx, cancel := context.WithCancel(context.Background())
	d, err := New(ctx, cfg, gh, project, fr)
	if err != nil {
		t.Fatal(err)
	}
	ran := make(chan struct{})
	go func() {
		d.Run(ctx)
		close(ran)
	}()
	defer func() {
		cancel()
		<-ran
	}()

	first := nextStart(t, fr.started)
	if first.job.Ref != "o/agenda#1" {
		t.Fatalf("first review %s, want o/agenda#1", first.job.Ref)
	}
	decision, err := markers.Comment("", markers.Decision{
		Version: 1, Rows: []markers.DecisionRow{}, Impl: []string{}, Superseded: []string{},
	})
	if err != nil {
		t.Fatal(err)
	}
	gh.comments = map[int][]github.Comment{1: {{Body: decision}}}
	gh.items[0].Fields["Status"] = "Done"
	gh.readErr[1] = errors.New("502 Bad Gateway")
	close(first.end)

	second := nextStart(t, fr.started)
	if second.job.Ref != "o/agenda#2" {
		t.Fatalf("after a failed refresh of o/agenda#1 the daemon started %s, want o/agenda#2", second.job.Ref)
	}

	delete(gh.readErr, 1)
	if err := d.Notify(ctx, 2); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "o/agenda#1 to be read again as decided", func() bool {
		return entryState(d.Queue(), "o/agenda#1") == queue.StateDecided
	})
	close(second.end)
}

func TestFailedAdmissionConvenesNothing(t *testing.T) {
	gh := &fakeGitHub{
		items:      []github.Item{{ID: "i1", Repo: "o/agenda", Number: 1, Fields: map[string]string{"Kind": "Proposal", "Status": "Todo"}}},
		setTextErr: errors.New("403 rate limited"),
	}
	cfg := testConfig()
	cfg.Council.MaxConcurrentReviews = 1
	fr := &endableReviews{started: make(chan endable, 8)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d, err := New(ctx, cfg, gh, project, fr)
	if err != nil {
		t.Fatal(err)
	}
	d.schedule(ctx, d.started)
	if len(d.live) != 0 {
		j := <-fr.started
		t.Fatalf("started a review with Agenda %q after the admission failed", j.job.Agenda)
	}
}

func TestScheduleStopsReviewsOfIssuesOffTheAgenda(t *testing.T) {
	gh := &fakeGitHub{items: []github.Item{proposalItem(1, "Todo"), proposalItem(2, "Todo")}}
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

	gh.items[0].Fields["Kind"] = "Implementation"
	gh.items = gh.items[:1]
	for _, n := range []int{1, 2} {
		if err := d.refresh(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	d.admitAndPublish(ctx)
	scheduled := make(chan struct{})
	go func() {
		d.schedule(ctx, time.Time{})
		close(scheduled)
	}()
	for range 2 {
		select {
		case cause := <-fr.ended:
			if !errors.Is(cause, review.ErrLeftDeliberation) {
				t.Fatalf("cause = %v, want %v", cause, review.ErrLeftDeliberation)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a review of an issue that left the Project or the review kinds kept running")
		}
	}
	<-scheduled
	if len(d.live) != 0 {
		t.Fatalf("live = %v, want none", d.live)
	}
}

func TestRunStopsWhileWaitingForAStoppedReview(t *testing.T) {
	fr := &endableReviews{started: make(chan endable, 8)}
	gh := oneProposalReview()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d, err := New(ctx, shutdownConfig(1), gh, project, fr)
	if err != nil {
		t.Fatal(err)
	}
	ran := make(chan struct{})
	go func() {
		d.Run(ctx)
		close(ran)
	}()
	stubborn := nextStart(t, fr.started)
	defer close(stubborn.end)

	gh.items[0].Closed = true
	if err := d.Notify(ctx, 1); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the closed issue's review to be cancelled", func() bool {
		return errors.Is(context.Cause(stubborn.ctx), review.ErrLeftDeliberation)
	})
	cancel()
	select {
	case <-ran:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return while schedule waited for a review that ignores its cancel")
	}
}
