package agyauth

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestStartRunsAgyInItsOwnProcessGroupWithLoginEnv(t *testing.T) {
	f := setupFake(t, "stdout", "readblock", "")
	startLogin(t, f)

	rec := f.record(t)
	wantArgs := []string{"acp", "--login", "--gemini-dir", f.cfg.DataDir, "--app-data-dir", "antigravity-cli"}
	if !reflect.DeepEqual(rec.Args, wantArgs) {
		t.Fatalf("argv = %q, want %q", rec.Args, wantArgs)
	}
	wantEnv := map[string]string{
		"SSH_TTY":                          "meerkat-agy-file-auth",
		"AGY_ACP_FORCE_FILE_STORAGE":       "1",
		"AGY_CLI_FORCE_FILE_TOKEN_STORAGE": "1",
		"AGY_CLI_DISABLE_AUTO_UPDATE":      "1",
		markerEnv:                          "inherited",
	}
	if !reflect.DeepEqual(rec.Env, wantEnv) {
		t.Fatalf("child env = %v, want %v", rec.Env, wantEnv)
	}
	if rec.PGID != rec.PID {
		t.Fatalf("child pgid %d != pid %d: not a process group leader", rec.PGID, rec.PID)
	}
	if rec.PGID == syscall.Getpgrp() {
		t.Fatal("child shares the parent's process group")
	}
}

func TestStartOverridesInheritedLoginEnv(t *testing.T) {
	t.Setenv("SSH_TTY", "")
	t.Setenv("AGY_CLI_DISABLE_AUTO_UPDATE", "0")
	f := setupFake(t, "stdout", "readblock", "")
	startLogin(t, f)

	env := f.record(t).Env
	if env["SSH_TTY"] != "meerkat-agy-file-auth" || env["AGY_CLI_DISABLE_AUTO_UPDATE"] != "1" {
		t.Fatalf("inherited values leaked into the child: %v", env)
	}
}

func TestStartExtractsAuthURLAndState(t *testing.T) {
	for _, banner := range []string{"stdout", "stderr"} {
		t.Run(banner, func(t *testing.T) {
			f := setupFake(t, banner, "readblock", "")
			l := startLogin(t, f)

			if want := fakeURLPrefix + "&state=" + fakeState; l.AuthURL() != want {
				t.Fatalf("AuthURL = %q, want %q", l.AuthURL(), want)
			}
			if l.State() != fakeState {
				t.Fatalf("State = %q, want %q", l.State(), fakeState)
			}
			if err := l.Err(); err != nil {
				t.Fatalf("Err before completion = %v, want nil", err)
			}
			select {
			case <-l.Done():
				t.Fatal("Done closed while the child is still waiting for a code")
			default:
			}
		})
	}
}

func TestStartRejectsURLWithoutState(t *testing.T) {
	for _, banner := range []string{"nostate", "emptystate"} {
		t.Run(banner, func(t *testing.T) {
			f := setupFake(t, banner, "readblock", "")
			l, err := Start(context.Background(), f.cfg)
			if err == nil {
				l.Cancel()
				t.Fatal("Start succeeded for a URL without a state")
			}
			if !strings.Contains(err.Error(), "state") {
				t.Fatalf("error %q does not mention state", err)
			}
			if pid := f.record(t).PID; !processGone(pid) {
				t.Fatalf("child %d still running after Start failed", pid)
			}
		})
	}
}

func TestStartFailsWhenChildExitsBeforePrintingURL(t *testing.T) {
	f := setupFake(t, "none", "exit_early", "")
	l, err := Start(context.Background(), f.cfg)
	if err == nil {
		l.Cancel()
		t.Fatal("Start succeeded although the child exited without a URL")
	}
	if !strings.Contains(err.Error(), "couldn't log in: boom") {
		t.Fatalf("error %q does not carry the child's last line", err)
	}
}

func TestStartRejectsBadConfig(t *testing.T) {
	if _, err := Start(context.Background(), Config{Bin: "x"}); err == nil {
		t.Error("Start accepted an empty DataDir")
	}
	if _, err := Start(context.Background(), Config{Bin: filepath.Join(t.TempDir(), "missing-agy"), DataDir: t.TempDir()}); err == nil {
		t.Error("Start accepted a binary that does not exist")
	}
}

func TestStartAlreadyCancelledContextSpawnsNothing(t *testing.T) {
	f := setupFake(t, "stdout", "readblock", "")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Start(ctx, f.cfg); !errors.Is(err, context.Canceled) {
		t.Fatalf("Start error = %v, want context.Canceled", err)
	}
	if _, err := os.Stat(filepath.Join(f.rec, "start.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("child was spawned (stat err = %v)", err)
	}
}

func TestStartContextCancelKillsChild(t *testing.T) {
	f := setupFake(t, "none", "block", "group")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		_, err := Start(ctx, f.cfg)
		errCh <- err
	}()

	heartbeat := filepath.Join(f.rec, "heartbeat")
	eventually(t, "grandchild heartbeat", func() bool { return fileSize(heartbeat) > 0 })
	cancel()

	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Start error = %v, want context.Canceled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Start did not return after the context was cancelled")
	}
	if pid := f.record(t).PID; !processGone(pid) {
		t.Fatalf("child %d still running after Start returned", pid)
	}
	assertHeartbeatStopped(t, heartbeat)
}

func TestStartContextDoesNotBoundLoginLifetime(t *testing.T) {
	f := setupFake(t, "stdout", "readblock", "")
	ctx, cancel := context.WithCancel(context.Background())
	l, err := Start(ctx, f.cfg)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(l.Cancel)
	cancel()
	select {
	case <-l.Done():
		t.Fatal("login ended when the Start context was cancelled")
	case <-time.After(150 * time.Millisecond):
	}
	if err := l.SubmitCode("still-works"); err != nil {
		t.Fatalf("SubmitCode after Start context cancel: %v", err)
	}
}

func TestStartReturnsLoginWhenChildExitsRightAfterURL(t *testing.T) {
	for range 30 {
		f := setupFake(t, "stdout", "exit_after_url", "")
		l, err := Start(context.Background(), f.cfg)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		if l.State() != fakeState {
			t.Fatalf("State = %q", l.State())
		}
		go l.Cancel()
		l.Cancel()
		waitDone(t, l)
		if l.Err() == nil {
			t.Fatal("Err = nil for a login that never wrote a token")
		}
	}
}

func TestSubmitCodeWritesExactlyCodeAndNewline(t *testing.T) {
	f := setupFake(t, "stdout", "readblock", "")
	l := startLogin(t, f)

	if err := l.SubmitCode("4/0Aabc-DEF_123"); err != nil {
		t.Fatalf("SubmitCode: %v", err)
	}
	eventually(t, "recorded code", func() bool { return f.code(t) != "" })
	if got := f.code(t); got != "4/0Aabc-DEF_123\n" {
		t.Fatalf("child read %q, want %q", got, "4/0Aabc-DEF_123\n")
	}
}

func TestSubmitCodeRejectsLineBreaksAndStaysUsable(t *testing.T) {
	f := setupFake(t, "stdout", "readblock", "")
	l := startLogin(t, f)

	for _, bad := range []string{"a\nb", "a\rb", "a\r\nb", "abc\n", "\n", ""} {
		if err := l.SubmitCode(bad); err == nil {
			t.Fatalf("SubmitCode(%q) accepted", bad)
		}
	}
	if err := l.SubmitCode(strings.Repeat("a", maxCodeLen+1)); err == nil {
		t.Fatal("SubmitCode accepted an over-long code")
	}
	if got := f.code(t); got != "" {
		t.Fatalf("rejected input reached the child: %q", got)
	}
	if err := l.SubmitCode("good"); err != nil {
		t.Fatalf("SubmitCode(good): %v", err)
	}
	eventually(t, "recorded code", func() bool { return f.code(t) != "" })
	if got := f.code(t); got != "good\n" {
		t.Fatalf("child read %q, want %q", got, "good\n")
	}
}

func TestSubmitCodeWritesOnlyOnce(t *testing.T) {
	f := setupFake(t, "stdout", "readblock", "")
	l := startLogin(t, f)

	if err := l.SubmitCode("first"); err != nil {
		t.Fatalf("first SubmitCode: %v", err)
	}
	if err := l.SubmitCode("second"); err == nil {
		t.Fatal("second SubmitCode accepted")
	}
	eventually(t, "recorded code", func() bool { return f.code(t) != "" })
	l.Cancel()
	if got := f.code(t); got != "first\n" {
		t.Fatalf("child read %q, want only the first code", got)
	}
}

func TestSubmitCodeAfterExitFails(t *testing.T) {
	f := setupFake(t, "stdout", "exit_after_url", "")
	l := startLogin(t, f)
	waitDone(t, l)
	if err := l.SubmitCode("late"); err == nil {
		t.Fatal("SubmitCode succeeded after the child exited")
	}
}

func TestLoginSuccessClearsLoggedOutMarker(t *testing.T) {
	f := setupFake(t, "stdout", "success", "")
	marker := filepath.Join(f.cfg.DataDir, "antigravity-acp", "logged-out")
	if err := os.MkdirAll(filepath.Dir(marker), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	l := startLogin(t, f)

	if err := l.SubmitCode("good-code"); err != nil {
		t.Fatalf("SubmitCode: %v", err)
	}
	waitDone(t, l)
	if err := l.Err(); err != nil {
		t.Fatalf("Err = %v, want nil", err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("logged-out marker still present (stat err = %v)", err)
	}
	st, err := ReadStatus(f.cfg.DataDir)
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	if st != (Status{LoggedIn: true, Email: fakeEmail}) {
		t.Fatalf("status = %+v", st)
	}
}

func TestLoginFailureCarriesAgyLineAndKeepsState(t *testing.T) {
	f := setupFake(t, "stdout", "invalid_grant", "")
	marker := filepath.Join(f.cfg.DataDir, "antigravity-acp", "logged-out")
	if err := os.MkdirAll(filepath.Dir(marker), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	writeTokenFile(t, f.cfg.DataDir, `{"token":{"refresh_token":"`+fakeRefresh+`"}}`)
	l := startLogin(t, f)

	if err := l.SubmitCode("bad-code"); err != nil {
		t.Fatalf("SubmitCode: %v", err)
	}
	waitDone(t, l)
	err := l.Err()
	if err == nil {
		t.Fatal("Err = nil although agy exited 1")
	}
	if !strings.Contains(err.Error(), invalidGrant) {
		t.Fatalf("Err = %q, want it to carry %q", err, invalidGrant)
	}
	if strings.Contains(err.Error(), fakeRefresh) {
		t.Fatalf("Err leaks a token value: %q", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("logged-out marker removed by a failed login: %v", err)
	}
}

func TestLoginExitZeroWithoutTokenFileFails(t *testing.T) {
	f := setupFake(t, "stdout", "nofile", "")
	marker := filepath.Join(f.cfg.DataDir, "antigravity-acp", "logged-out")
	if err := os.MkdirAll(filepath.Dir(marker), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	l := startLogin(t, f)

	if err := l.SubmitCode("code"); err != nil {
		t.Fatalf("SubmitCode: %v", err)
	}
	waitDone(t, l)
	err := l.Err()
	if err == nil || !strings.Contains(err.Error(), "token file") {
		t.Fatalf("Err = %v, want a missing token file error", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("logged-out marker removed without a token: %v", err)
	}
}

func TestLoginExitZeroWithEmptyRefreshTokenFails(t *testing.T) {
	f := setupFake(t, "stdout", "emptyrefresh", "")
	l := startLogin(t, f)

	if err := l.SubmitCode("code"); err != nil {
		t.Fatalf("SubmitCode: %v", err)
	}
	waitDone(t, l)
	err := l.Err()
	if err == nil || !strings.Contains(err.Error(), "refresh token") {
		t.Fatalf("Err = %v, want a missing refresh token error", err)
	}
	if strings.Contains(err.Error(), fakeAccess) {
		t.Fatalf("Err leaks a token value: %q", err)
	}
}

func TestLoginExitZeroWithGarbledTokenFileFails(t *testing.T) {
	f := setupFake(t, "stdout", "nofile", "")
	writeTokenFile(t, f.cfg.DataDir, `{"token":{"refresh_token":"`+fakeRefresh)
	l := startLogin(t, f)

	if err := l.SubmitCode("code"); err != nil {
		t.Fatalf("SubmitCode: %v", err)
	}
	waitDone(t, l)
	err := l.Err()
	if err == nil {
		t.Fatal("Err = nil for a garbled token file")
	}
	if strings.Contains(err.Error(), fakeRefresh) {
		t.Fatalf("Err leaks a token value: %q", err)
	}
}

func TestCancelKillsProcessGroupAndClosesDone(t *testing.T) {
	f := setupFake(t, "stdout", "block", "group")
	l := startLogin(t, f)

	heartbeat := filepath.Join(f.rec, "heartbeat")
	eventually(t, "grandchild heartbeat", func() bool { return fileSize(heartbeat) > 0 })

	l.Cancel()
	select {
	case <-l.Done():
	default:
		t.Fatal("Done not closed when Cancel returned")
	}
	if err := l.Err(); err == nil || !strings.Contains(err.Error(), "cancelled") {
		t.Fatalf("Err = %v, want a cancellation error", err)
	}
	if pid := f.record(t).PID; !processGone(pid) {
		t.Fatalf("child %d still running after Cancel", pid)
	}
	assertHeartbeatStopped(t, heartbeat)

	l.Cancel()
	if err := l.SubmitCode("late"); err == nil {
		t.Fatal("SubmitCode succeeded after Cancel")
	}
}

func TestCancelIsIdempotentAndConcurrencySafe(t *testing.T) {
	f := setupFake(t, "stdout", "block", "")
	l := startLogin(t, f)

	done := make(chan struct{})
	for range 4 {
		go func() {
			l.Cancel()
			done <- struct{}{}
		}()
	}
	for range 4 {
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("Cancel did not return")
		}
	}
	waitDone(t, l)
}

func TestDoneClosesWhenGrandchildKeepsPipesOpen(t *testing.T) {
	f := setupFake(t, "stdout", "leak", "leak")
	l := startLogin(t, f)

	if err := l.SubmitCode("code"); err != nil {
		t.Fatalf("SubmitCode: %v", err)
	}
	waitDone(t, l)
	if err := l.Err(); err == nil || !strings.Contains(err.Error(), invalidGrant) {
		t.Fatalf("Err = %v, want agy's failure line", err)
	}
}

func assertHeartbeatStopped(t *testing.T, path string) {
	t.Helper()
	before := fileSize(path)
	time.Sleep(200 * time.Millisecond)
	if after := fileSize(path); after != before {
		t.Fatalf("grandchild still alive after the process group was killed (heartbeat %d -> %d)", before, after)
	}
}

func writeTokenFile(t *testing.T, dataDir, content string) {
	t.Helper()
	dir := filepath.Join(dataDir, "antigravity-cli")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "antigravity-oauth-token"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
