package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mouriya-s-lab/meerkat/services/council/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/daemon"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/github"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/markers"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/queue"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/review"
)

type fakeGitHub struct {
	items        []github.Item
	comments     map[int][]github.Comment
	blockers     map[int][]github.IssueRef
	projectCalls atomic.Int32
}

func (g *fakeGitHub) ProjectItems(context.Context, string) ([]github.Item, error) {
	g.projectCalls.Add(1)
	return g.items, nil
}

func (g *fakeGitHub) IssueItem(_ context.Context, repo string, n int, _ string) (github.Item, bool, error) {
	for _, it := range g.items {
		if it.Repo == repo && it.Number == n {
			return it, true, nil
		}
	}
	return github.Item{}, false, nil
}

func (g *fakeGitHub) EachComment(_ context.Context, _ string, n int, fn func(string, time.Time) error) error {
	for _, c := range g.comments[n] {
		if err := fn(c.Body, c.CreatedAt); err != nil {
			return err
		}
	}
	return nil
}

func (g *fakeGitHub) BlockedBy(_ context.Context, _ string, n int) ([]github.IssueRef, error) {
	return g.blockers[n], nil
}

func (g *fakeGitHub) SetText(context.Context, string, string, string, string) error { return nil }

func (g *fakeGitHub) SetOption(context.Context, string, string, string, string) error { return nil }

type heldReviews struct{ started chan review.Job }

func (r heldReviews) Run(ctx context.Context, j review.Job) {
	r.started <- j
	<-ctx.Done()
}

func item(n int, status string) github.Item {
	return github.Item{ID: "i" + string(rune('0'+n)), Repo: "o/agenda", Number: n,
		Fields: map[string]string{"Kind": "Proposal", "Agenda": "D" + string(rune('0'+n)), "Status": status}}
}

func failedComments(t *testing.T, number int) map[int][]github.Comment {
	t.Helper()
	reason := "model not found"
	body, err := markers.Comment("failed", markers.Review{Event: markers.ReviewFailed, Round: 1, Sessions: []markers.ReviewSession{}, Error: &reason})
	if err != nil {
		t.Fatal(err)
	}
	return map[int][]github.Comment{number: {{Body: body, CreatedAt: time.Now().Add(time.Hour)}}}
}

func newDaemon(t *testing.T, gh *fakeGitHub) (*daemon.Daemon, heldReviews) {
	t.Helper()
	cfg := &config.Config{}
	cfg.Repos.Agenda.Repo = "o/agenda"
	cfg.Council.Agenda = config.Agenda{Prefix: "D", First: 1}
	cfg.Council.MaxConcurrentReviews = 1
	cfg.Runtime.Daemon.RebuildIntervalSeconds = 3600
	cfg.Runtime.Daemon.ShutdownTimeoutSeconds = 1
	f := &cfg.Project.Fields
	f.Status.Name, f.Kind.Name, f.Agenda.Name = "Status", "Kind", "Agenda"
	f.Status.Options = config.StatusOptions{Todo: "Todo", InProgress: "In Progress", Done: "Done", Superseded: "Superseded"}
	f.Kind.Options = config.KindOptions{User: "User", Proposal: "Proposal", Implementation: "Implementation"}
	reviews := heldReviews{started: make(chan review.Job, 8)}
	d, err := daemon.New(context.Background(), cfg, gh, github.Project{ID: "P"}, reviews)
	if err != nil {
		t.Fatal(err)
	}
	return d, reviews
}

func running(t *testing.T, d *daemon.Daemon) context.CancelFunc {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ran := make(chan struct{})
	go func() {
		d.Run(ctx)
		close(ran)
	}()
	t.Cleanup(func() {
		cancel()
		<-ran
	})
	return cancel
}

func serverFor(d Daemon) http.Handler {
	var goals config.Goals
	var loaded config.Loaded
	return New(d, nil, goals, loaded, "o/agenda", "", time.Now(), Auth{}).Handler()
}

func post(ctx context.Context, h http.Handler, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]string {
	t.Helper()
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body %q is not a JSON object of strings: %v", rec.Body.String(), err)
	}
	return body
}

func expect(t *testing.T, rec *httptest.ResponseRecorder, status int, want map[string]string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body %s", rec.Code, status, rec.Body)
	}
	got := decode(t, rec)
	if len(got) != len(want) {
		t.Fatalf("body = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("body = %v, want %v", got, want)
		}
	}
}

func TestGetQueueOutputsUserProposalKindAndReviewProgress(t *testing.T) {
	gh := &fakeGitHub{
		items: []github.Item{
			{ID: "i1", Repo: "o/agenda", Number: 1, Fields: map[string]string{"Kind": "User", "Agenda": "D1", "Status": "Done"}},
			{ID: "i2", Repo: "o/agenda", Number: 2, Fields: map[string]string{"Kind": "Proposal", "Agenda": "D2", "Status": "In Progress"}},
		},
		comments: failedComments(t, 2),
		blockers: map[int][]github.IssueRef{1: {{Repo: "o/agenda", Number: 2}}},
	}
	d, _ := newDaemon(t, gh)
	req := httptest.NewRequest(http.MethodGet, "/v1/queue", nil)
	rec := httptest.NewRecorder()
	serverFor(d).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	var entries []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0]["kind"] != "User" || entries[1]["kind"] != "Proposal" {
		t.Fatalf("entries = %s", rec.Body)
	}
	if _, ok := entries[1]["review"]; !ok {
		t.Fatalf("proposal entry lacks review field: %s", rec.Body)
	}
	if notes, ok := entries[0]["notes"].([]any); !ok || len(notes) != 1 || notes[0] != "Blocked by o/agenda#2 ignored: not a user issue in the Project" {
		t.Fatalf("user entry notes = %v", entries[0]["notes"])
	}
}

func TestCheckConfigEndpointValidatesNewSchema(t *testing.T) {
	d, _ := newDaemon(t, &fakeGitHub{})
	h := serverFor(d)
	src := filepath.Join("..", "..", "..", "..", "config.example")
	files := map[string]string{}
	for _, rel := range []string{
		"council/runtime.yaml",
		"council/council.yaml",
		"council/seats.yaml",
		"council/goals.yaml",
		"council/tally.yaml",
		"council/repo-access.yaml",
		"council/omp/prompts/Argon.md",
		"council/omp/prompts/ClaudeHigh.md",
		"council/omp/prompts/Coordination.md",
		"council/omp/prompts/LeadMentor.md",
		"shared/repos.yaml",
		"shared/project.yaml",
	} {
		b, err := os.ReadFile(filepath.Join(src, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		files[rel] = string(b)
	}
	sendCheck := func(payload map[string]string) map[string]any {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"files": payload})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/v1/config/check", bytes.NewReader(raw))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d %s", rec.Code, rec.Body)
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := sendCheck(files); out["ok"] != true {
		t.Fatalf("valid config check = %v", out)
	}
	files["council/runtime.yaml"] = strings.Replace(files["council/runtime.yaml"], "qaURL", "legacyURL", 1)
	if out := sendCheck(files); out["ok"] != false {
		t.Fatalf("invalid config check = %v", out)
	}
}

func TestRebuildQueueIsAcceptedAndTheWorkerRebuilds(t *testing.T) {
	gh := &fakeGitHub{}
	d, _ := newDaemon(t, gh)
	startup := gh.projectCalls.Load()
	running(t, d)

	rec := post(context.Background(), serverFor(d), "/v1/queue/rebuild")
	expect(t, rec, http.StatusAccepted, map[string]string{"rebuild": "accepted"})
	deadline := time.Now().Add(5 * time.Second)
	for gh.projectCalls.Load() != startup+1 {
		if time.Now().After(deadline) {
			t.Fatalf("the worker ran %d full rebuilds after the 202, want 1", gh.projectCalls.Load()-startup)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestRebuildQueueIsUnavailableOnceTheDaemonStopped(t *testing.T) {
	gh := &fakeGitHub{}
	d, _ := newDaemon(t, gh)
	startup := gh.projectCalls.Load()
	stop := running(t, d)
	stop()

	rec := post(context.Background(), serverFor(d), "/v1/queue/rebuild")
	expect(t, rec, http.StatusServiceUnavailable, map[string]string{"error": "unavailable", "message": daemon.ErrStopped.Error()})
	if gh.projectCalls.Load() != startup {
		t.Fatalf("a daemon whose context ended rebuilt after the 503")
	}
}

func TestRebuildQueueIsUnavailableWhenTheRequestEndsBeforeTheWorkerAccepts(t *testing.T) {
	gh := &fakeGitHub{}
	d, _ := newDaemon(t, gh)
	startup := gh.projectCalls.Load()
	h := serverFor(d)

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	rec := post(cancelled, h, "/v1/queue/rebuild")
	expect(t, rec, http.StatusServiceUnavailable, map[string]string{"error": "unavailable", "message": context.Canceled.Error()})

	timed, stop := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer stop()
	rec = post(timed, h, "/v1/queue/rebuild")
	expect(t, rec, http.StatusServiceUnavailable, map[string]string{"error": "unavailable", "message": context.DeadlineExceeded.Error()})

	running(t, d)
	expect(t, post(context.Background(), h, "/v1/queue/99/retry"), http.StatusNotFound,
		map[string]string{"error": "unknown_issue", "message": "issue #99 is not a user or proposal issue on the queue"})
	if gh.projectCalls.Load() != startup {
		t.Fatalf("an abandoned request was rebuilt later")
	}
}

func TestRetryIssueIsAcceptedAndTheWorkerResumesIt(t *testing.T) {
	gh := &fakeGitHub{items: []github.Item{item(1, "In Progress")}, comments: failedComments(t, 1)}
	d, reviews := newDaemon(t, gh)
	running(t, d)
	h := serverFor(d)

	rec := post(context.Background(), h, "/v1/queue/1/retry")
	expect(t, rec, http.StatusAccepted, map[string]string{"retry": "accepted", "issue": "o/agenda#1"})
	select {
	case j := <-reviews.started:
		if j.Ref != "o/agenda#1" || j.Start != queue.StartResume {
			t.Fatalf("job = %+v, want a resume of o/agenda#1", j)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no review resumed after the 202")
	}

	rec = post(context.Background(), h, "/v1/queue/1/retry")
	expect(t, rec, http.StatusConflict, map[string]string{"error": "conflict", "message": "o/agenda#1 has a live review"})
}

func TestRetryIssueRefusals(t *testing.T) {
	gh := &fakeGitHub{items: []github.Item{item(1, "In Progress"), item(2, "Done")}, comments: failedComments(t, 1)}
	d, reviews := newDaemon(t, gh)
	running(t, d)
	h := serverFor(d)

	for _, tc := range []struct {
		path   string
		status int
		want   map[string]string
	}{
		{"/v1/queue/99/retry", http.StatusNotFound, map[string]string{"error": "unknown_issue", "message": "issue #99 is not a user or proposal issue on the queue"}},
		{"/v1/queue/2/retry", http.StatusConflict, map[string]string{"error": "conflict", "message": "o/agenda#2 is decided; only failed, deliberating or interrupted issues can be retried"}},
		{"/v1/queue/abc/retry", http.StatusBadRequest, map[string]string{"error": "invalid_request", "message": "issue number must be a positive integer"}},
		{"/v1/queue/0/retry", http.StatusBadRequest, map[string]string{"error": "invalid_request", "message": "issue number must be a positive integer"}},
		{"/v1/queue/-3/retry", http.StatusBadRequest, map[string]string{"error": "invalid_request", "message": "issue number must be a positive integer"}},
		{"/v1/queue/1.5/retry", http.StatusBadRequest, map[string]string{"error": "invalid_request", "message": "issue number must be a positive integer"}},
	} {
		t.Run(tc.path, func(t *testing.T) {
			expect(t, post(context.Background(), h, tc.path), tc.status, tc.want)
		})
	}
	select {
	case j := <-reviews.started:
		t.Fatalf("a refused retry started a review for %s", j.Ref)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestRetryIssueIsUnavailableWhenTheDaemonStoppedOrTheRequestEnds(t *testing.T) {
	gh := &fakeGitHub{items: []github.Item{item(1, "In Progress")}, comments: failedComments(t, 1)}
	d, reviews := newDaemon(t, gh)
	h := serverFor(d)

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	expect(t, post(cancelled, h, "/v1/queue/1/retry"), http.StatusServiceUnavailable,
		map[string]string{"error": "unavailable", "message": context.Canceled.Error()})

	stop := running(t, d)
	stop()
	expect(t, post(context.Background(), h, "/v1/queue/1/retry"), http.StatusServiceUnavailable,
		map[string]string{"error": "unavailable", "message": daemon.ErrStopped.Error()})
	select {
	case j := <-reviews.started:
		t.Fatalf("a retry of a stopped daemon started a review for %s", j.Ref)
	default:
	}
}
