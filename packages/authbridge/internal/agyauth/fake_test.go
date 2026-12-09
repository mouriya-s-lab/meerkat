package agyauth

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	fakeEnv       = "AGYAUTH_FAKE_AGY"
	fakeRecEnv    = "FAKE_AGY_DIR"
	fakeBannerEnv = "FAKE_AGY_BANNER"
	fakeModeEnv   = "FAKE_AGY_MODE"
	fakeGrandEnv  = "FAKE_AGY_GRANDCHILD"
	markerEnv     = "AGYAUTH_TEST_MARKER"

	fakeState     = "c3RhdGUtMTIzNDU2Nzg5MA"
	fakeAccess    = "ya29.fake-access-token-SECRET"
	fakeRefresh   = "1//fake-refresh-token-SECRET"
	fakeEmail     = "x@example.com"
	invalidGrant  = `couldn't log in: token exchange failed: oauth2: "invalid_grant" "Malformed auth code."`
	fakeURLPrefix = "https://accounts.google.com/o/oauth2/auth?access_type=offline&client_id=1071006060591-tmhssin2h21lcre235vtolojh4g403ep.apps.googleusercontent.com&code_challenge=E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM&code_challenge_method=S256&prompt=consent&redirect_uri=https%3A%2F%2Fantigravity.google%2Foauth-callback&response_type=code&scope=https%3A%2F%2Fwww.googleapis.com%2Fauth%2Fcloud-platform+https%3A%2F%2Fwww.googleapis.com%2Fauth%2Fuserinfo.email+openid"
)

type fakeRecord struct {
	Args []string
	Env  map[string]string
	PID  int
	PGID int
}

func TestMain(m *testing.M) {
	if os.Getenv(fakeEnv) != "" {
		os.Exit(runFakeAgy())
	}
	os.Exit(m.Run())
}

func fakeBanner(url string) string {
	return "Open this link in a browser to log in with Google:\n\n  " + url + "\n\nThen paste the authorization code, or the full URL of the page you land on, and press Enter:\n"
}

func runFakeAgy() int {
	if len(os.Args) > 2 && os.Args[1] == "heartbeat" {
		return runHeartbeat(os.Args[2])
	}
	rec := os.Getenv(fakeRecEnv)
	env := map[string]string{}
	for _, k := range []string{"SSH_TTY", "AGY_ACP_FORCE_FILE_STORAGE", "AGY_CLI_FORCE_FILE_TOKEN_STORAGE", "AGY_CLI_DISABLE_AUTO_UPDATE", markerEnv} {
		if v, ok := os.LookupEnv(k); ok {
			env[k] = v
		}
	}
	data, _ := json.Marshal(fakeRecord{Args: os.Args[1:], Env: env, PID: os.Getpid(), PGID: syscall.Getpgrp()})
	_ = os.WriteFile(filepath.Join(rec, "start.json"), data, 0o600)

	mode := os.Getenv(fakeModeEnv)
	switch os.Getenv(fakeGrandEnv) {
	case "group":
		spawnHeartbeat(rec, false)
	case "leak":
		spawnHeartbeat(rec, true)
	}

	switch os.Getenv(fakeBannerEnv) {
	case "stdout":
		_, _ = os.Stdout.WriteString(fakeBanner(fakeURLPrefix + "&state=" + fakeState))
	case "stderr":
		_, _ = os.Stderr.WriteString(fakeBanner(fakeURLPrefix + "&state=" + fakeState))
	case "nostate":
		_, _ = os.Stdout.WriteString(fakeBanner(fakeURLPrefix))
	case "emptystate":
		_, _ = os.Stdout.WriteString(fakeBanner(fakeURLPrefix + "&state="))
	case "none":
	}

	switch mode {
	case "exit_early":
		_, _ = os.Stdout.WriteString("\ncouldn't log in: boom\n")
		return 1
	case "exit_after_url":
		return 0
	case "block":
		time.Sleep(time.Hour)
		return 0
	}

	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	_ = os.WriteFile(filepath.Join(rec, "code"), []byte(line), 0o600)
	if err != nil {
		_, _ = os.Stdout.WriteString("\nlogin cancelled: no authorization code was entered\n")
		return 1
	}

	switch mode {
	case "readblock":
		time.Sleep(time.Hour)
		return 0
	case "invalid_grant", "leak":
		_, _ = os.Stdout.WriteString("\n" + invalidGrant + "\n")
		return 1
	case "nofile":
		_, _ = os.Stdout.WriteString("Logged in as x.\n")
		return 0
	case "emptyrefresh":
		writeFakeToken(os.Args, "")
		_, _ = os.Stdout.WriteString("Logged in as x.\n")
		return 0
	case "success":
		writeFakeToken(os.Args, fakeRefresh)
		_, _ = os.Stdout.WriteString("Logged in as x.\n")
		return 0
	}
	return 2
}

func writeFakeToken(args []string, refresh string) {
	dir := ""
	for i := range len(args) - 1 {
		if args[i] == "--gemini-dir" {
			dir = args[i+1]
		}
	}
	appDir := filepath.Join(dir, "antigravity-cli")
	_ = os.MkdirAll(appDir, 0o700)
	doc, _ := json.Marshal(map[string]any{
		"token": map[string]any{
			"access_token":  fakeAccess,
			"token_type":    "Bearer",
			"refresh_token": refresh,
			"expiry":        "2099-01-01T00:00:00.000000+00:00",
			"expires_in":    3599,
		},
		"auth_method":    "consumer",
		"id_token_email": fakeEmail,
	})
	_ = os.WriteFile(filepath.Join(appDir, "antigravity-oauth-token"), doc, 0o600)
}

func spawnHeartbeat(rec string, holdPipes bool) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	cmd := exec.Command(exe, "heartbeat", filepath.Join(rec, "heartbeat"))
	if holdPipes {
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	}
	if err := cmd.Start(); err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(rec, "grandchild.pid"), []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
}

func runHeartbeat(path string) int {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return 1
	}
	for range 6000 {
		_, _ = f.Write([]byte{'.'})
		time.Sleep(10 * time.Millisecond)
	}
	return 0
}

type fakeAgy struct {
	rec string
	cfg Config
}

func setupFake(t *testing.T, banner, mode, grandchild string) fakeAgy {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	rec := t.TempDir()
	t.Setenv(fakeEnv, "1")
	t.Setenv(fakeRecEnv, rec)
	t.Setenv(fakeBannerEnv, banner)
	t.Setenv(fakeModeEnv, mode)
	t.Setenv(fakeGrandEnv, grandchild)
	t.Setenv(markerEnv, "inherited")
	if race := os.Getenv("GORACE"); !strings.Contains(race, "atexit_sleep_ms") {
		t.Setenv("GORACE", strings.TrimSpace(race+" atexit_sleep_ms=0"))
	}
	t.Cleanup(func() {
		if pid, ok := readPID(filepath.Join(rec, "grandchild.pid")); ok {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	return fakeAgy{rec: rec, cfg: Config{Bin: exe, DataDir: t.TempDir()}}
}

func readPID(path string) (int, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(string(raw))
	return pid, err == nil
}

func (f fakeAgy) record(t *testing.T) fakeRecord {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.rec, "start.json"))
	if err != nil {
		t.Fatalf("fake start record: %v", err)
	}
	var r fakeRecord
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatalf("decode fake start record: %v", err)
	}
	return r
}

func (f fakeAgy) code(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.rec, "code"))
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatalf("read recorded code: %v", err)
	}
	return string(raw)
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func startLogin(t *testing.T, f fakeAgy) *Login {
	t.Helper()
	l, err := Start(context.Background(), f.cfg)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(l.Cancel)
	return l
}

func waitDone(t *testing.T, l *Login) {
	t.Helper()
	select {
	case <-l.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for Done")
	}
}

func processGone(pid int) bool {
	return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

func fileSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}
