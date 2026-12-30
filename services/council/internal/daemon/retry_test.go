package daemon

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/mouriya-s-lab/meerkat/services/council/internal/github"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/markers"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/queue"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/review"
)

type reviewRun struct {
	job review.Job
	end chan struct{}
}

type heldReviews struct{ started chan reviewRun }

func (f *heldReviews) Run(ctx context.Context, j review.Job) {
	r := reviewRun{job: j, end: make(chan struct{})}
	f.started <- r
	select {
	case <-r.end:
	case <-ctx.Done():
	}
}

func nextRun(t *testing.T, started <-chan reviewRun) reviewRun {
	t.Helper()
	select {
	case r := <-started:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("no review started")
		return reviewRun{}
	}
}

func noRunWithin(t *testing.T, started <-chan reviewRun, d time.Duration) {
	t.Helper()
	select {
	case r := <-started:
		t.Fatalf("started a review for %s (%v), want none", r.job.Ref, r.job.Start)
	case <-time.After(d):
	}
}

func noRun(t *testing.T, started <-chan reviewRun) {
	t.Helper()
	select {
	case r := <-started:
		t.Fatalf("started a review for %s (%v), want none", r.job.Ref, r.job.Start)
	default:
	}
}

type rig struct {
	d   *Daemon
	gh  *fakeGitHub
	fr  *heldReviews
	ctx context.Context
}

func newRig(t *testing.T, gh *fakeGitHub, slots int) *rig {
	t.Helper()
	cfg := shutdownConfig(1)
	cfg.Council.MaxConcurrentReviews = slots
	fr := &heldReviews{started: make(chan reviewRun, 8)}
	ctx, cancel := context.WithCancel(context.Background())
	d, err := New(ctx, cfg, gh, project, fr)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	ran := runDaemon(ctx, d)
	t.Cleanup(func() {
		cancel()
		<-ran
	})
	return &rig{d: d, gh: gh, fr: fr, ctx: ctx}
}

func (r *rig) sync(t *testing.T) {
	t.Helper()
	var unknown UnknownIssueError
	if err := r.d.Retry(r.ctx, 1<<30); !errors.As(err, &unknown) {
		t.Fatalf("barrier retry = %v, want an unknown issue", err)
	}
}

func (r *rig) rebuild(t *testing.T) {
	t.Helper()
	if err := r.d.Rebuild(r.ctx); err != nil {
		t.Fatal(err)
	}
	r.sync(t)
}

func failedItem(n int, kind string) github.Item {
	return github.Item{ID: "i" + string(rune('0'+n)), Repo: "o/agenda", Number: n,
		Fields: map[string]string{"Kind": kind, "Agenda": "D" + string(rune('0'+n)), "Status": "In Progress"}}
}

func failedAfterStart(t *testing.T, numbers ...int) map[int][]github.Comment {
	t.Helper()
	reason := "model not found"
	body, err := markers.Comment("failed", markers.Review{Event: markers.ReviewFailed, Round: 1, Sessions: []markers.ReviewSession{}, Error: &reason})
	if err != nil {
		t.Fatal(err)
	}
	comments := map[int][]github.Comment{}
	for _, n := range numbers {
		comments[n] = []github.Comment{{Body: body, CreatedAt: time.Now().Add(time.Hour)}}
	}
	return comments
}

func TestRetryResumesAFailedIssueWhoseMarkerPostdatesTheStart(t *testing.T) {
	for _, kind := range []string{"Proposal", "User"} {
		t.Run(kind, func(t *testing.T) {
			gh := &fakeGitHub{items: []github.Item{failedItem(1, kind)}, comments: failedAfterStart(t, 1)}
			r := newRig(t, gh, 1)
			r.rebuild(t)
			noRun(t, r.fr.started)

			if err := r.d.Retry(r.ctx, 1); err != nil {
				t.Fatal(err)
			}
			run := nextRun(t, r.fr.started)
			if run.job.Ref != "o/agenda#1" || run.job.Start != queue.StartResume {
				t.Fatalf("job = %+v, want a resume of o/agenda#1", run.job)
			}
			var conflict ConflictError
			if err := r.d.Retry(r.ctx, 1); !errors.As(err, &conflict) || !conflict.Live {
				t.Fatalf("retry while its review runs = %v, want a live-review conflict", err)
			}

			close(run.end)
			noRunWithin(t, r.fr.started, 200*time.Millisecond)
		})
	}
}

func TestRetriedIssueWaitsForAFreeSlot(t *testing.T) {
	gh := &fakeGitHub{items: []github.Item{proposalItem(1, "Todo"), failedItem(2, "Proposal")}, comments: failedAfterStart(t, 2)}
	r := newRig(t, gh, 1)
	first := nextRun(t, r.fr.started)
	if first.job.Ref != "o/agenda#1" {
		t.Fatalf("first review %s, want o/agenda#1", first.job.Ref)
	}

	if err := r.d.Retry(r.ctx, 2); err != nil {
		t.Fatal(err)
	}
	r.sync(t)
	noRun(t, r.fr.started)

	gh.items[0].Fields["Status"] = "Done"
	close(first.end)
	second := nextRun(t, r.fr.started)
	if second.job.Ref != "o/agenda#2" || second.job.Start != queue.StartResume {
		t.Fatalf("job = %+v, want a resume of o/agenda#2 once the slot freed", second.job)
	}
}

func TestRetryRefusesIssuesThatCannotBeRetried(t *testing.T) {
	closed := failedItem(5, "Proposal")
	closed.Closed = true
	impl := proposalItem(6, "Todo")
	impl.Fields["Kind"] = "Implementation"
	gh := &fakeGitHub{items: []github.Item{
		proposalItem(1, "Todo"), proposalItem(2, "Done"), proposalItem(3, "Todo"), proposalItem(4, "Superseded"), closed, impl,
		{ID: "x9", Repo: "o/other", Number: 9, Fields: map[string]string{"Kind": "Proposal", "Agenda": "D9", "Status": "In Progress"}},
	}}
	r := newRig(t, gh, 1)
	nextRun(t, r.fr.started)

	for _, tc := range []struct {
		number int
		want   ConflictError
	}{
		{1, ConflictError{Ref: "o/agenda#1", Live: true, State: queue.StateReady}},
		{2, ConflictError{Ref: "o/agenda#2", State: queue.StateDecided}},
		{3, ConflictError{Ref: "o/agenda#3", State: queue.StateReady}},
		{4, ConflictError{Ref: "o/agenda#4", State: queue.StateSuperseded}},
		{5, ConflictError{Ref: "o/agenda#5", State: queue.StateClosed}},
	} {
		var conflict ConflictError
		err := r.d.Retry(r.ctx, tc.number)
		if !errors.As(err, &conflict) || conflict != tc.want {
			t.Errorf("Retry(%d) = %v, want %+v", tc.number, err, tc.want)
		}
	}
	for _, n := range []int{6, 9, 99} {
		var unknown UnknownIssueError
		err := r.d.Retry(r.ctx, n)
		if !errors.As(err, &unknown) || unknown.Number != n {
			t.Errorf("Retry(%d) = %v, want an unknown issue", n, err)
		}
	}
	r.sync(t)
	noRun(t, r.fr.started)
}

func TestRetryEntryIsDroppedWhenTheIssueBecomesIneligible(t *testing.T) {
	gh := &fakeGitHub{items: []github.Item{failedItem(1, "Proposal"), proposalItem(2, "Todo")}, comments: failedAfterStart(t, 1)}
	r := newRig(t, gh, 1)
	occupier := nextRun(t, r.fr.started)
	if occupier.job.Ref != "o/agenda#2" {
		t.Fatalf("first review %s, want o/agenda#2", occupier.job.Ref)
	}

	if err := r.d.Retry(r.ctx, 1); err != nil {
		t.Fatal(err)
	}
	r.sync(t)
	noRun(t, r.fr.started)

	gh.items[0].Fields["Status"] = "Done"
	r.rebuild(t)
	gh.items[0].Fields["Status"] = "In Progress"
	r.rebuild(t)
	noRun(t, r.fr.started)

	gh.items[1].Fields["Status"] = "Done"
	close(occupier.end)
	noRunWithin(t, r.fr.started, 200*time.Millisecond)
}

func TestConcurrentRetriesStartOneReview(t *testing.T) {
	gh := &fakeGitHub{items: []github.Item{failedItem(1, "Proposal")}, comments: failedAfterStart(t, 1)}
	r := newRig(t, gh, 1)

	const callers = 20
	results := make(chan error, 2*callers)
	var wg sync.WaitGroup
	for range callers {
		wg.Go(func() { results <- r.d.Retry(r.ctx, 1) })
		wg.Go(func() { _ = r.d.Rebuild(r.ctx) })
	}
	wg.Wait()
	close(results)

	accepted, live := 0, 0
	for err := range results {
		var conflict ConflictError
		switch {
		case err == nil:
			accepted++
		case errors.As(err, &conflict) && conflict.Live:
			live++
		default:
			t.Errorf("Retry = %v, want accepted or a live-review conflict", err)
		}
	}
	if accepted != 1 || live != callers-1 {
		t.Fatalf("%d accepted and %d live-review conflicts, want 1 and %d", accepted, live, callers-1)
	}
	nextRun(t, r.fr.started)
	r.sync(t)
	noRun(t, r.fr.started)
}

func TestRetryIsRefusedWhenTheRequestOrTheDaemonEnds(t *testing.T) {
	gh := &fakeGitHub{items: []github.Item{failedItem(1, "Proposal")}, comments: failedAfterStart(t, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	d, err := New(ctx, shutdownConfig(1), gh, project, &heldReviews{started: make(chan reviewRun, 8)})
	if err != nil {
		t.Fatal(err)
	}

	cancelled, stop := context.WithCancel(context.Background())
	stop()
	if err := d.Retry(cancelled, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("Retry on a cancelled request = %v, want %v", err, context.Canceled)
	}

	ran := runDaemon(ctx, d)
	cancel()
	<-ran
	if err := d.Retry(context.Background(), 1); !errors.Is(err, ErrStopped) {
		t.Fatalf("Retry after the daemon stopped = %v, want %v", err, ErrStopped)
	}
}
