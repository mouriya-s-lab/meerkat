package panel

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mouriya-s-lab/meerkat/services/council/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/github"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/markers"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/queue"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/tally"
)

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	args = append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "init.defaultBranch=main"}, args...)
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

type origin struct {
	base, bare, work string
}

func newOrigin(t *testing.T) origin {
	t.Helper()
	base := t.TempDir()
	o := origin{base: base, bare: filepath.Join(base, "o", "agenda.git"), work: filepath.Join(base, "work")}
	if err := os.MkdirAll(o.bare, 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, o.bare, "init", "--bare")
	gitT(t, base, "clone", o.bare, o.work)
	o.commit(t, "main", "README.md", "v1")
	return o
}

func (o origin) commit(t *testing.T, branch, file, content string) {
	t.Helper()
	gitT(t, o.work, "checkout", "-B", branch)
	if err := os.WriteFile(filepath.Join(o.work, file), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, o.work, "add", file)
	gitT(t, o.work, "commit", "-m", content)
	gitT(t, o.work, "push", "origin", branch)
}

func checkoutRunner(t *testing.T, o origin) *Runner {
	t.Helper()
	cfg := &config.Config{}
	cfg.Repos.Agenda.Repo = "o/agenda"
	cfg.Runtime.CheckoutDir = filepath.Join(t.TempDir(), "checkouts")
	r := New(cfg, nil, github.Project{}, nil, nil)
	r.cloneBase = "file://" + o.base + "/"
	return r
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

func TestSyncCheckoutFollowsADefaultBranchRename(t *testing.T) {
	o := newOrigin(t)
	r := checkoutRunner(t, o)
	ctx := context.Background()
	wt, err := r.syncCheckout(ctx, 7)
	if err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(wt, "README.md")); got != "v1" {
		t.Fatalf("README.md = %q, want v1", got)
	}

	o.commit(t, "trunk", "README.md", "v2 on trunk")
	gitT(t, o.bare, "symbolic-ref", "HEAD", "refs/heads/trunk")
	gitT(t, o.bare, "update-ref", "-d", "refs/heads/main")
	if wt, err = r.syncCheckout(ctx, 7); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(wt, "README.md")); got != "v2 on trunk" {
		t.Fatalf("README.md after the default branch moved to trunk = %q, want v2 on trunk", got)
	}
}

func TestSyncCheckoutGivesEachPanelItsOwnTree(t *testing.T) {
	o := newOrigin(t)
	r := checkoutRunner(t, o)
	ctx := context.Background()
	wt7, err := r.syncCheckout(ctx, 7)
	if err != nil {
		t.Fatal(err)
	}
	o.commit(t, "main", "README.md", "v2")
	wt8, err := r.syncCheckout(ctx, 8)
	if err != nil {
		t.Fatal(err)
	}
	if wt7 == wt8 {
		t.Fatalf("panels 7 and 8 share the working tree %s", wt7)
	}
	if got := readFile(t, filepath.Join(wt8, "README.md")); got != "v2" {
		t.Fatalf("panel 8 README.md = %q, want v2", got)
	}
	if got := readFile(t, filepath.Join(wt7, "README.md")); got != "v1" {
		t.Fatalf("panel 7 README.md = %q: another panel's sync changed it under its sessions", got)
	}
}

type failingTally struct{ err error }

func (f failingTally) RecordVote(context.Context, queue.Ref, string, int, []markers.VoteRow) error {
	return nil
}
func (f failingTally) RecordRuling(context.Context, queue.Ref, string, int, []markers.RulingRow) error {
	return nil
}
func (f failingTally) Publish(context.Context, tally.Publication) error { return f.err }

func mustComment(t *testing.T, m markers.Marker) string {
	t.Helper()
	c, err := markers.Comment("", m)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestAFailedPublishOfAPostedDecisionPostsNoPanelMarker(t *testing.T) {
	o := newOrigin(t)
	r := checkoutRunner(t, o)
	r.cfg.Seats = []config.Seat{{ID: "A", Rights: []config.Right{config.RightDraft, config.RightVote}}}
	r.cfg.Council.Resume = config.ResumeFork
	reason := "archive: 422"
	draft := markers.Draft{Version: 1, Rows: []markers.Row{{ID: "D7-01", What: "w", Where: "x", How: "h", Tradeoff: "t", Category: "c"}}, Supersedes: []string{}}
	gh := &draftGitHub{comments: []string{
		mustComment(t, markers.Panel{Event: markers.PanelStarted, Round: 1, Sessions: []markers.PanelSession{}}),
		mustComment(t, draft),
		mustComment(t, markers.Vote{Seat: "A", Version: 1, Rows: []markers.VoteRow{{Row: "D7-01", Choice: markers.ChoiceApprove}}}),
		mustComment(t, markers.Decision{Version: 1, Rows: []markers.DecisionRow{{Row: "D7-01", Outcome: markers.OutcomePassed, Approve: 1, Threshold: 1, Reason: "ok"}}, Impl: []string{}, Superseded: []string{}}),
		mustComment(t, markers.Panel{Event: markers.PanelFailed, Round: 1, Sessions: []markers.PanelSession{}, Error: &reason}),
	}}
	r.gh = gh
	r.tally = failingTally{err: errors.New("update o/agenda main: HTTP 422")}

	r.Run(context.Background(), Job{Ref: "o/agenda#7", Agenda: "D7", Start: queue.StartResume})
	if len(gh.posted) != 0 {
		t.Fatalf("posted %d comments on a decided issue, want none:\n%s", len(gh.posted), strings.Join(gh.posted, "\n---\n"))
	}
}

type blockingPoster struct{ draftGitHub }

func (b *blockingPoster) PostComment(ctx context.Context, _ string, _ int, _ string) (int64, error) {
	<-ctx.Done()
	return 0, ctx.Err()
}

func TestTheEndMarkerPostIsBounded(t *testing.T) {
	saved := detachedWriteTimeout
	detachedWriteTimeout = 100 * time.Millisecond
	defer func() { detachedWriteTimeout = saved }()
	cfg := &config.Config{}
	cfg.Repos.Agenda.Repo = "o/agenda"
	r := New(cfg, &blockingPoster{}, github.Project{}, nil, nil)
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(ErrInterrupted)
	done := make(chan struct{})
	go func() {
		r.Run(ctx, Job{Ref: "o/agenda#7", Agenda: "D7", Start: queue.StartResume})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Run blocked on the interrupted marker post past the write timeout")
	}
}
