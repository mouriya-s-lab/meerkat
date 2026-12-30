package daemon

import (
	"context"
	"testing"
	"time"

	"github.com/mouriya-s-lab/meerkat/services/council/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/github"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/review"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/sessions"
)

type stubbornReviews struct {
	started chan review.Job
	release chan struct{}
	causes  chan error
}

func (f *stubbornReviews) Run(ctx context.Context, j review.Job) {
	f.started <- j
	<-f.release
	f.causes <- context.Cause(ctx)
}

func shutdownConfig(timeoutSeconds int) *config.Config {
	cfg := testConfig()
	cfg.Council.MaxConcurrentReviews = 1
	cfg.Runtime.Daemon.ShutdownTimeoutSeconds = timeoutSeconds
	return cfg
}

func oneProposalReview() *fakeGitHub {
	return &fakeGitHub{items: []github.Item{
		{ID: "i1", Repo: "o/agenda", Number: 1, Fields: map[string]string{"Kind": "Proposal", "Agenda": "D1", "Status": "Todo"}},
	}}
}

func TestShutdownCancelsReviewsWithTheStopTime(t *testing.T) {
	fr := &fakeReviews{started: make(chan review.Job, 8), ended: make(chan error, 8)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d, err := New(ctx, shutdownConfig(5), oneProposalReview(), project, fr)
	if err != nil {
		t.Fatal(err)
	}
	ran := make(chan struct{})
	go func() {
		d.Run(ctx)
		close(ran)
	}()
	<-fr.started

	before := time.Now().UTC()
	cancel()
	cause := <-fr.ended
	at, ok := sessions.ShutdownAt(cause)
	if !ok {
		t.Fatalf("cause = %v, want a daemon shutdown", cause)
	}
	if at.Before(before) || at.Sub(before) > time.Second {
		t.Errorf("cancel time %v, want within a second of %v", at, before)
	}
	<-ran
}

func TestShutdownReturnsAfterTimeoutWithStubbornReview(t *testing.T) {
	sr := &stubbornReviews{started: make(chan review.Job, 8), release: make(chan struct{}), causes: make(chan error, 8)}
	defer close(sr.release)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d, err := New(ctx, shutdownConfig(1), oneProposalReview(), project, sr)
	if err != nil {
		t.Fatal(err)
	}
	ran := make(chan struct{})
	go func() {
		d.Run(ctx)
		close(ran)
	}()
	<-sr.started

	start := time.Now()
	cancel()
	select {
	case <-ran:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after the shutdown timeout")
	}
	if elapsed := time.Since(start); elapsed < 900*time.Millisecond {
		t.Errorf("Run returned after %v, before the one-second timeout", elapsed)
	}
}
