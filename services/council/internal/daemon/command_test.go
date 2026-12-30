package daemon

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/mouriya-s-lab/meerkat/services/council/internal/github"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/markers"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/queue"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/review"
)

func runDaemon(ctx context.Context, d *Daemon) <-chan struct{} {
	ran := make(chan struct{})
	go func() {
		d.Run(ctx)
		close(ran)
	}()
	return ran
}

func TestRebuildCommandRunsTheFullRebuildPass(t *testing.T) {
	reason := "model not found"
	failed, err := markers.Comment("failed", markers.Review{Event: markers.ReviewFailed, Round: 1, Sessions: []markers.ReviewSession{}, Error: &reason})
	if err != nil {
		t.Fatal(err)
	}
	gh := &fakeGitHub{items: []github.Item{proposalItem(1, "Done")}}
	cfg := testConfig()
	cfg.Council.MaxConcurrentReviews = 2
	fr := &fakeReviews{started: make(chan review.Job, 8), ended: make(chan error, 8)}
	ctx, cancel := context.WithCancel(context.Background())
	d, err := New(ctx, cfg, gh, project, fr)
	if err != nil {
		t.Fatal(err)
	}
	ran := runDaemon(ctx, d)
	defer func() {
		cancel()
		<-ran
	}()

	gh.items = append(gh.items,
		github.Item{ID: "i2", Repo: "o/agenda", Number: 2, Fields: map[string]string{"Kind": "Proposal", "Agenda": "D2", "Status": "In Progress"}},
		github.Item{ID: "i3", Repo: "o/agenda", Number: 3, Fields: map[string]string{"Kind": "Proposal"}},
	)
	gh.comments = map[int][]github.Comment{2: {{Body: failed, CreatedAt: time.Now().Add(-time.Hour)}}}
	if st := entryState(d.Queue(), "o/agenda#3"); st != "" {
		t.Fatalf("o/agenda#3 is on the queue before any rebuild: %q", st)
	}

	if err := d.Rebuild(ctx); err != nil {
		t.Fatal(err)
	}
	got := map[queue.Ref]queue.Start{}
	for range 2 {
		select {
		case j := <-fr.started:
			got[j.Ref] = j.Start
		case <-time.After(5 * time.Second):
			t.Fatalf("started only %v after the rebuild command", got)
		}
	}
	want := map[queue.Ref]queue.Start{"o/agenda#2": queue.StartResume, "o/agenda#3": queue.StartConvene}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("started %v, want %v", got, want)
	}
	wantWrites := []write{{"i3", "S", "todo-id"}, {"i3", "AG", "D3"}}
	if !reflect.DeepEqual(gh.writes, wantWrites) {
		t.Fatalf("writes = %v, want %v", gh.writes, wantWrites)
	}
	for _, e := range d.Queue() {
		if e.Ref == "o/agenda#3" && (e.Agenda == nil || *e.Agenda != "D3") {
			t.Fatalf("published queue entry %+v, want Agenda D3", e)
		}
	}
	if st := entryState(d.Queue(), "o/agenda#3"); st != queue.StateReady {
		t.Fatalf("o/agenda#3 on the published queue = %q, want ready", st)
	}
}

func TestEveryAcceptedRebuildCommandRunsOneFullRebuild(t *testing.T) {
	gh := &fakeGitHub{items: []github.Item{proposalItem(1, "Done"), proposalItem(2, "Done")}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d, err := New(ctx, testConfig(), gh, project, &fakeReviews{})
	if err != nil {
		t.Fatal(err)
	}
	startup := gh.projectCalls
	ran := runDaemon(ctx, d)

	const rebuilds = 25
	var wg sync.WaitGroup
	for i := range rebuilds {
		wg.Go(func() {
			if err := d.Rebuild(ctx); err != nil {
				t.Errorf("Rebuild: %v", err)
			}
		})
		wg.Go(func() {
			if err := d.Notify(ctx, 1+i%2); err != nil {
				t.Errorf("Notify: %v", err)
			}
		})
		wg.Go(func() { _ = d.Queue() })
	}
	wg.Wait()
	cancel()
	<-ran
	if got := gh.projectCalls - startup; got != rebuilds {
		t.Fatalf("%d rebuild commands ran %d full rebuilds", rebuilds, got)
	}
}

func TestRebuildIsRefusedAfterTheDaemonStopped(t *testing.T) {
	gh := &fakeGitHub{items: []github.Item{proposalItem(1, "Done")}}
	ctx, cancel := context.WithCancel(context.Background())
	d, err := New(ctx, testConfig(), gh, project, &fakeReviews{})
	if err != nil {
		t.Fatal(err)
	}
	startup := gh.projectCalls
	ran := runDaemon(ctx, d)
	cancel()
	<-ran

	if err := d.Rebuild(context.Background()); !errors.Is(err, ErrStopped) {
		t.Fatalf("Rebuild after the daemon stopped = %v, want %v", err, ErrStopped)
	}
	if gh.projectCalls != startup {
		t.Fatalf("a stopped daemon rebuilt: %d ProjectItems calls after startup", gh.projectCalls-startup)
	}
}

func TestRebuildIsRefusedWhenTheDaemonContextEnded(t *testing.T) {
	for range 50 {
		gh := &fakeGitHub{items: []github.Item{proposalItem(1, "Done")}}
		d, err := New(context.Background(), testConfig(), gh, project, &fakeReviews{})
		if err != nil {
			t.Fatal(err)
		}
		startup := gh.projectCalls
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		ran := runDaemon(ctx, d)

		if err := d.Rebuild(context.Background()); !errors.Is(err, ErrStopped) {
			t.Fatalf("Rebuild with the daemon context ended = %v, want %v", err, ErrStopped)
		}
		<-ran
		if gh.projectCalls != startup {
			t.Fatalf("a daemon whose context ended rebuilt: %d ProjectItems calls after startup", gh.projectCalls-startup)
		}
	}
}

func TestRebuildWaitsForABusyWorkerOnlyAsLongAsTheRequest(t *testing.T) {
	fr := &endableReviews{started: make(chan endable, 8)}
	gh := oneProposalReview()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d, err := New(ctx, shutdownConfig(1), gh, project, fr)
	if err != nil {
		t.Fatal(err)
	}
	startup := gh.projectCalls
	ran := runDaemon(ctx, d)
	stubborn := nextStart(t, fr.started)

	gh.items[0].Closed = true
	if err := d.Notify(ctx, 1); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the worker to wait for the stopped review", func() bool {
		return errors.Is(context.Cause(stubborn.ctx), review.ErrLeftDeliberation)
	})

	busy, stopWaiting := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stopWaiting()
	if err := d.Rebuild(busy); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Rebuild against a busy worker = %v, want %v", err, context.DeadlineExceeded)
	}

	close(stubborn.end)
	if err := d.Rebuild(ctx); err != nil {
		t.Fatalf("Rebuild once the worker is free: %v", err)
	}
	cancel()
	<-ran
	if got := gh.projectCalls - startup; got != 1 {
		t.Fatalf("%d full rebuilds ran, want exactly the one accepted command", got)
	}
}
