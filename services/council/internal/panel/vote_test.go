package panel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mouriya-s-lab/meerkat/packages/acprpc"
	"github.com/mouriya-s-lab/meerkat/packages/acprpc/fakeacp"
	"github.com/mouriya-s-lab/meerkat/packages/agentrpc"
	"github.com/mouriya-s-lab/meerkat/packages/omprpc/fakeomp"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/github"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/markers"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/mcptools"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/queue"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/sessions"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/tally"
)

const fakeSeatDirEnv = "PANEL_VOTE_TEST_DIR"

func TestMain(m *testing.M) {
	if os.Getenv("FAKE_ACP") == "1" {
		os.Exit(fakeacp.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	if dir := os.Getenv(fakeSeatDirEnv); dir != "" {
		os.Exit(fakeSeat(dir, os.Args[1:]))
	}
	os.Exit(m.Run())
}

func fakeSeat(dir string, args []string) int {
	var model string
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--model" {
			model = args[i+1]
		}
	}
	var stdin io.Reader = os.Stdin
	switch {
	case model == "fails":
		touch(filepath.Join(dir, "failed"), "")
		fmt.Fprintln(os.Stderr, "seat cannot start")
		return 3
	case strings.HasPrefix(model, "healthy-"):
		if !awaitPath(filepath.Join(dir, "failed"), 10*time.Second) {
			fmt.Fprintln(os.Stderr, "the failing seat never started")
			return 2
		}
		os.Setenv("FAKE_OMP_PLAN", "goal")
		os.Setenv("FAKE_OMP_DELAY_MS", "500")
		os.Setenv("FAKE_OMP_ARGS", filepath.Join(dir, "ballot-"+model+".json"))
	case strings.HasPrefix(model, "stall-"):
		os.Setenv("FAKE_OMP_PLAN", "stall")
		stdin = &promptMark{r: os.Stdin, path: filepath.Join(dir, "prompted-"+model)}
	default:
		fmt.Fprintf(os.Stderr, "unknown model %q\n", model)
		return 2
	}
	return fakeomp.Main(args, stdin, os.Stdout, os.Stderr)
}

func touch(path, content string) {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if err := os.Rename(tmp, path); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
}

func awaitPath(path string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

type promptMark struct {
	r    io.Reader
	path string
	seen []byte
	done bool
}

func (m *promptMark) Read(p []byte) (int, error) {
	n, err := m.r.Read(p)
	if !m.done {
		m.seen = append(m.seen, p[:n]...)
		if bytes.Contains(m.seen, []byte(`"type":"prompt"`)) {
			m.done = true
			m.seen = nil
			touch(m.path, strconv.Itoa(os.Getpid()))
		}
	}
	return n, err
}

type voteRecorder struct {
	mu    sync.Mutex
	votes map[string][]markers.VoteRow
}

func (v *voteRecorder) RecordVote(_ context.Context, _ queue.Ref, seat string, _ int, rows []markers.VoteRow) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.votes == nil {
		v.votes = map[string][]markers.VoteRow{}
	}
	v.votes[seat] = rows
	return nil
}

func (v *voteRecorder) RecordRuling(context.Context, queue.Ref, string, int, []markers.RulingRow) error {
	return nil
}

func (v *voteRecorder) Publish(context.Context, tally.Publication) error { return nil }

func (v *voteRecorder) recorded() map[string][]markers.VoteRow {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := make(map[string][]markers.VoteRow, len(v.votes))
	for seat, rows := range v.votes {
		out[seat] = rows
	}
	return out
}

func voteRun(t *testing.T, dir string, rec *voteRecorder, models map[string]string) (*run, Step) {
	t.Helper()
	cfg, err := config.Load(filepath.Join("..", "..", "..", "..", "config.example"))
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Seats = nil
	var pending []string
	for _, id := range []string{"A", "B", "C"} {
		if model, ok := models[id]; ok {
			cfg.Seats = append(cfg.Seats, config.Seat{ID: id, Model: model, Rights: []config.Right{config.RightVote}})
			pending = append(pending, id)
		}
	}
	cfg.Runtime.SessionsDir = filepath.Join(dir, "sessions")
	cfg.Runtime.OMP = config.OMP{Executable: exe, AgentDir: dir, Extension: "unused", ReadyTimeoutSeconds: 30, ExitGraceSeconds: 5}
	cfg.Runtime.MaxContinuePrompts = 0
	cfg.Runtime.SessionTimeoutSeconds = 120
	r := New(cfg, &draftGitHub{}, github.Project{}, sessions.NewRegistry(sessions.Runners{OMP: sessions.OMPRunner(cfg.Runtime.OMP)}), rec)
	p := &run{Runner: r, job: Job{Ref: "o/agenda#7", Agenda: "D7"}, repo: "o/agenda", number: 7, cwd: t.TempDir()}
	draft := markers.Draft{Version: 1, Rows: []markers.Row{{ID: "S1-01", What: "w", Where: "x", How: "h", Tradeoff: "t", Category: "c"}}, Supersedes: []string{}}
	return p, Step{Kind: StepVote, Round: 1, Version: 1, Draft: &draft, Pending: pending}
}

func TestAgySeatVotesThroughTheGoMCPTools(t *testing.T) {
	t.Setenv("FAKE_ACP", "1")
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	t.Setenv("FAKE_ACP_PLAN", "mcp:meerkat_vote")
	t.Setenv("FAKE_ACP_GOALS", "meerkat_vote")
	t.Setenv("FAKE_ACP_ARGS", `{"rows":[{"row":"S1-01","choice":"oppose","counterexample":"double counts","citation":null,"classification":null}]}`)
	dir := t.TempDir()
	rec := &voteRecorder{}
	p, st := voteRun(t, dir, rec, map[string]string{"A": "agy/gemini-4-neon:high"})
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	agy, err := acprpc.NewRunner(acprpc.Config{Bin: exe, DataDir: t.TempDir(), ReadyTimeout: 30 * time.Second, ExitGrace: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer agy.Close()
	deps := mcptools.Deps{GuardiansURL: p.cfg.Runtime.GuardiansURL}
	p.sessions = sessions.NewRegistry(sessions.Runners{Agy: agy, Tools: func(kind config.SessionKind, file string) (agentrpc.Toolset, error) {
		return mcptools.FromContextFile(kind, file, deps)
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	open, err := p.vote(ctx, st, issue{title: "t"}, nil)
	files, _ := filepath.Glob(filepath.Join(p.cfg.Runtime.SessionsDir, "7", "*.jsonl"))
	if len(files) != 1 {
		t.Fatalf("vote: %v; session files %v", err, files)
	}
	b, rerr := os.ReadFile(files[0])
	if rerr != nil {
		t.Fatal(rerr)
	}
	if err != nil {
		t.Fatalf("vote: %v\n%s", err, b)
	}
	counterexample := "double counts"
	want := map[string][]markers.VoteRow{"A": {{Row: "S1-01", Choice: markers.ChoiceOppose, Counterexample: &counterexample}}}
	if got := rec.recorded(); !reflect.DeepEqual(got, want) || len(open) != 0 {
		t.Fatalf("recorded %+v open %+v, want %+v", got, open, want)
	}
	if !bytes.Contains(b, []byte(`"customType":"meerkat-meta","data":{"kind":"vote","seat":"A","model":"agy/gemini-4-neon:high"`)) ||
		!bytes.Contains(b, []byte(`"toolName":"meerkat_vote"`)) || !bytes.Contains(b, []byte(`"model":"gemini-4-neon"`)) {
		t.Fatalf("agy session file lacks the vote meta, the tool result or the selected model:\n%s", b)
	}
}

func TestAgySeatWithAnInvalidBallotFailsWithTheToolError(t *testing.T) {
	t.Setenv("FAKE_ACP", "1")
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	t.Setenv("FAKE_ACP_PLAN", "mcp:meerkat_vote")
	t.Setenv("FAKE_ACP_ARGS", `{"rows":[{"row":"S9-99","choice":"approve","counterexample":null,"citation":null,"classification":null}]}`)
	dir := t.TempDir()
	rec := &voteRecorder{}
	p, st := voteRun(t, dir, rec, map[string]string{"A": "agy/gemini-4-neon"})
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	agy, err := acprpc.NewRunner(acprpc.Config{Bin: exe, DataDir: t.TempDir(), ReadyTimeout: 30 * time.Second, ExitGrace: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer agy.Close()
	deps := mcptools.Deps{GuardiansURL: p.cfg.Runtime.GuardiansURL}
	p.sessions = sessions.NewRegistry(sessions.Runners{Agy: agy, Tools: func(kind config.SessionKind, file string) (agentrpc.Toolset, error) {
		return mcptools.FromContextFile(kind, file, deps)
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	_, err = p.vote(ctx, st, issue{title: "t"}, nil)
	var failure *sessions.Failure
	if !errors.As(err, &failure) || failure.Reason != "continue limit reached" {
		t.Fatalf("vote error = %v, want the session to run out of continues after the rejected ballot", err)
	}
	if got := rec.recorded(); len(got) != 0 {
		t.Fatalf("a rejected ballot was recorded: %+v", got)
	}
	files, _ := filepath.Glob(filepath.Join(p.cfg.Runtime.SessionsDir, "7", "*.jsonl"))
	b, _ := os.ReadFile(files[0])
	if !bytes.Contains(b, []byte(`"toolName":"meerkat_vote"`)) || !bytes.Contains(b, []byte(`"isError":true`)) || !bytes.Contains(b, []byte("S9-99")) {
		t.Fatalf("the rejected ballot is not in the session file as a tool error naming the row:\n%s", b)
	}
}

func TestVoteRecordsHealthySeatsWhenOneSeatFails(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(fakeSeatDirEnv, dir)
	ballots := map[string]string{
		"healthy-1": `{"rows":[{"row":"S1-01","choice":"approve"}]}`,
		"healthy-2": `{"rows":[{"row":"S1-01","choice":"oppose","counterexample":"breaks the count"}]}`,
	}
	for model, ballot := range ballots {
		if err := os.WriteFile(filepath.Join(dir, "ballot-"+model+".json"), []byte(ballot), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	rec := &voteRecorder{}
	p, st := voteRun(t, dir, rec, map[string]string{"A": "fails", "B": "healthy-1", "C": "healthy-2"})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	open, err := p.vote(ctx, st, issue{title: "t"}, nil)

	var failure *sessions.Failure
	if !errors.As(err, &failure) || !strings.Contains(failure.Reason, "seat cannot start") {
		t.Fatalf("vote error = %v, want the failing seat's session failure", err)
	}
	counterexample := "breaks the count"
	want := map[string][]markers.VoteRow{
		"B": {{Row: "S1-01", Choice: markers.ChoiceApprove}},
		"C": {{Row: "S1-01", Choice: markers.ChoiceOppose, Counterexample: &counterexample}},
	}
	if got := rec.recorded(); !reflect.DeepEqual(got, want) {
		t.Errorf("ballots recorded when vote returned = %+v, want %+v", got, want)
	}
	if len(open) != 0 {
		t.Errorf("open sessions = %+v, want none: the healthy seats finished and the failing seat never started", open)
	}
}

func TestVoteStopsEverySeatWhenTheContextIsCancelled(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(fakeSeatDirEnv, dir)
	rec := &voteRecorder{}
	models := map[string]string{"A": "stall-1", "B": "stall-2", "C": "stall-3"}
	p, st := voteRun(t, dir, rec, models)
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)

	type outcome struct {
		open []markers.PanelSession
		err  error
	}
	done := make(chan outcome, 1)
	go func() {
		open, err := p.vote(ctx, st, issue{title: "t"}, nil)
		done <- outcome{open, err}
	}()

	var pids []int
	for _, id := range []string{"A", "B", "C"} {
		path := filepath.Join(dir, "prompted-"+models[id])
		if !awaitPath(path, 30*time.Second) {
			t.Fatalf("seat %s never received its prompt", id)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		pid, err := strconv.Atoi(string(raw))
		if err != nil {
			t.Fatalf("seat %s pid file %q: %v", id, raw, err)
		}
		pids = append(pids, pid)
	}

	cancel(ErrInterrupted)
	var got outcome
	select {
	case got = <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("vote still running 15s after its context was cancelled")
	}

	if !errors.Is(got.err, ErrInterrupted) {
		t.Errorf("vote error = %v, want the cancel cause %v", got.err, ErrInterrupted)
	}
	if len(got.open) != 3 {
		t.Fatalf("open sessions = %+v, want one per seat", got.open)
	}
	for i, id := range []string{"A", "B", "C"} {
		if got.open[i].Seat != id {
			t.Errorf("open[%d].Seat = %q, want %q", i, got.open[i].Seat, id)
		}
	}
	if recorded := rec.recorded(); len(recorded) != 0 {
		t.Errorf("ballots recorded = %+v, want none", recorded)
	}
	for i, pid := range pids {
		proc, err := os.FindProcess(pid)
		if err != nil {
			t.Fatal(err)
		}
		if err := proc.Signal(syscall.Signal(0)); err == nil {
			t.Errorf("seat %s (pid %d) is still running after vote returned", []string{"A", "B", "C"}[i], pid)
		}
	}
}
