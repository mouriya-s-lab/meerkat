package ompauth

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	fakeEnv       = "OMPAUTH_FAKE_OMP"
	fakeDirEnv    = "OMPAUTH_FAKE_DIR"
	fakeStepsEnv  = "OMPAUTH_FAKE_STEPS"
	fakeRPCEnv    = "OMPAUTH_FAKE_RPC_STEPS"
	fakeMarkerEnv = "OMPAUTH_FAKE_MARKER"
	markerValue   = "marker-value"
	inheritedDir  = "/inherited/agent-dir"
)

type obj = map[string]any

type step struct {
	Op    string         `json:"op"`
	Frame obj            `json:"frame,omitempty"`
	Text  string         `json:"text,omitempty"`
	MS    int            `json:"ms,omitempty"`
	Code  int            `json:"code,omitempty"`
	Hold  bool           `json:"hold,omitempty"`
	Pad   int            `json:"pad,omitempty"`
	Table map[string]obj `json:"table,omitempty"`
}

func serve(table map[string]obj) step { return step{Op: "serve", Table: table} }

func accountsOf(accounts ...obj) obj {
	if accounts == nil {
		accounts = []obj{}
	}
	return okResponse("get_logout_accounts", obj{"accounts": accounts})
}

func modelsOf(providers ...string) obj {
	models := make([]obj, 0, len(providers))
	for i, p := range providers {
		models = append(models, obj{"id": "model-" + strconv.Itoa(i), "provider": p, "name": "Model"})
	}
	return okResponse("get_available_models", obj{"models": models})
}

func ready() step {
	return emit(obj{"type": "ready", "protocolVersion": 1, "maxFrameBytes": 1048576, "maxReassembledFrameBytes": 67108864})
}
func emit(frame obj) step               { return step{Op: "emit", Frame: frame} }
func reply(frame obj) step              { return step{Op: "reply", Frame: frame} }
func command() step                     { return step{Op: "command"} }
func read() step                        { return step{Op: "read"} }
func eof() step                         { return step{Op: "eof"} }
func hang() step                        { return step{Op: "hang"} }
func ignoreTerm() step                  { return step{Op: "ignoreterm"} }
func exit(code int) step                { return step{Op: "exit", Code: code} }
func stderrLine(text string) step       { return step{Op: "stderr", Text: text} }
func gate(ms int) step                  { return step{Op: "gate", MS: ms} }
func spawn(hold bool) step              { return step{Op: "spawn", Hold: hold} }
func slurpStdin() step                  { return step{Op: "stdin"} }
func echoStdin() step                   { return step{Op: "echo"} }
func paddedReply(frame obj, n int) step { return step{Op: "reply", Frame: frame, Pad: n} }
func paddedEmit(frame obj, n int) step  { return step{Op: "emit", Frame: frame, Pad: n} }
func okResponse(cmd string, data any) obj {
	return obj{"type": "response", "command": cmd, "success": true, "data": data}
}
func failResponse(cmd, text string) obj {
	return obj{"type": "response", "command": cmd, "success": false, "error": text}
}
func openURL(url, launch, instructions string) step {
	f := obj{"type": "extension_ui_request", "id": "open-1", "method": "open_url", "url": url}
	if launch != "" {
		f["launchUrl"] = launch
	}
	if instructions != "" {
		f["instructions"] = instructions
	}
	return emit(f)
}
func notify(msg string) step {
	return emit(obj{"type": "extension_ui_request", "id": "n-1", "method": "notify", "message": msg, "notifyType": "info"})
}
func inputRequest(id, title, placeholder string) step {
	f := obj{"type": "extension_ui_request", "id": id, "method": "input", "title": title, "timeout": 600000}
	if placeholder != "" {
		f["placeholder"] = placeholder
	}
	return emit(f)
}

func TestMain(m *testing.M) {
	if os.Getenv(fakeEnv) != "" {
		os.Exit(runFake())
	}
	os.Exit(m.Run())
}

func runFake() int {
	dir := os.Getenv(fakeDirEnv)
	if len(os.Args) > 1 && os.Args[1] == "sleeper" {
		return runSleeper(dir)
	}
	raw := os.Getenv(fakeStepsEnv)
	prefix := ""
	if rpc := os.Getenv(fakeRPCEnv); rpc != "" && !(len(os.Args) > 1 && os.Args[1] == "auth") {
		raw = rpc
		prefix = "rpc-"
	}
	var steps []step
	if err := json.Unmarshal([]byte(raw), &steps); err != nil {
		return 9
	}
	argv, _ := json.Marshal(os.Args[1:])
	_ = os.WriteFile(filepath.Join(dir, prefix+"argv.json"), argv, 0o600)
	env, _ := json.Marshal(map[string]string{
		"PI_CODING_AGENT_DIR": os.Getenv("PI_CODING_AGENT_DIR"),
		"MARKER":              os.Getenv(fakeMarkerEnv),
	})
	_ = os.WriteFile(filepath.Join(dir, prefix+"env.json"), env, 0o600)
	_ = os.WriteFile(filepath.Join(dir, prefix+"pid"), []byte(strconv.Itoa(os.Getpid())), 0o600)

	run := &fakeRun{dir: dir, lines: make(chan string, 64)}
	if len(os.Args) > 1 && os.Args[1] != "auth" {
		go run.pumpLines()
	}
	return run.execute(steps)
}

type fakeRun struct {
	dir   string
	lines chan string
	cmdID string
	stdin []byte
}

func (r *fakeRun) pumpLines() {
	defer close(r.lines)
	logf, err := os.OpenFile(filepath.Join(r.dir, "frames.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer logf.Close()
	br := bufio.NewReader(os.Stdin)
	for {
		line, err := br.ReadString('\n')
		if line != "" {
			_, _ = logf.WriteString(line)
			r.lines <- strings.TrimRight(line, "\n")
		}
		if err != nil {
			return
		}
	}
}

func (r *fakeRun) write(frame obj, pad int) {
	if pad > 0 {
		frame["pad"] = strings.Repeat("p", pad)
	}
	data, _ := json.Marshal(frame)
	_, _ = os.Stdout.Write(append(data, '\n'))
}

func (r *fakeRun) execute(steps []step) int {
	for _, s := range steps {
		switch s.Op {
		case "emit":
			r.write(s.Frame, s.Pad)
		case "reply":
			frame := obj{}
			for k, v := range s.Frame {
				frame[k] = v
			}
			frame["id"] = r.cmdID
			r.write(frame, s.Pad)
		case "command":
			line, ok := <-r.lines
			if !ok {
				return 7
			}
			var c struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal([]byte(line), &c)
			r.cmdID = c.ID
		case "read":
			if _, ok := <-r.lines; !ok {
				return 7
			}
		case "eof":
			for range r.lines {
			}
			_ = os.WriteFile(filepath.Join(r.dir, "eof"), nil, 0o600)
		case "gate":
			select {
			case <-r.lines:
				_ = os.WriteFile(filepath.Join(r.dir, "early"), nil, 0o600)
				return 5
			case <-time.After(time.Duration(s.MS) * time.Millisecond):
			}
		case "stderr":
			_, _ = os.Stderr.WriteString(s.Text + "\n")
		case "exit":
			return s.Code
		case "ignoreterm":
			signal.Ignore(syscall.SIGTERM)
		case "hang":
			time.Sleep(time.Hour)
		case "spawn":
			cmd := exec.Command(os.Args[0], "sleeper")
			if s.Hold {
				cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			}
			if err := cmd.Start(); err != nil {
				return 8
			}
			deadline := time.Now().Add(10 * time.Second)
			for time.Now().Before(deadline) {
				if data, err := os.ReadFile(filepath.Join(r.dir, "sleeper.pid")); err == nil {
					if _, err := strconv.Atoi(string(data)); err == nil {
						break
					}
				}
				time.Sleep(5 * time.Millisecond)
			}
		case "stdin":
			r.stdin, _ = io.ReadAll(os.Stdin)
			_ = os.WriteFile(filepath.Join(r.dir, "stdin"), r.stdin, 0o600)
		case "echo":
			_, _ = os.Stderr.Write(r.stdin)
		case "serve":
			for line := range r.lines {
				var c struct {
					ID         string `json:"id"`
					Type       string `json:"type"`
					ProviderID string `json:"providerId"`
				}
				_ = json.Unmarshal([]byte(line), &c)
				key := c.Type
				if c.ProviderID != "" {
					key += ":" + c.ProviderID
				}
				answer, ok := s.Table[key]
				if !ok {
					answer = failResponse(c.Type, "unhandled request "+key)
				}
				frame := obj{}
				pad := 0
				for k, v := range answer {
					if k == "padBytes" {
						n, _ := v.(float64)
						pad = int(n)
						continue
					}
					frame[k] = v
				}
				frame["id"] = c.ID
				r.write(frame, pad)
			}
			_ = os.WriteFile(filepath.Join(r.dir, "eof"), nil, 0o600)
		}
	}
	return 0
}

func runSleeper(dir string) int {
	hb, err := os.OpenFile(filepath.Join(dir, "heartbeat"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return 1
	}
	_ = os.WriteFile(filepath.Join(dir, "sleeper.pid"), []byte(strconv.Itoa(os.Getpid())), 0o600)
	for {
		_, _ = hb.WriteString("x")
		time.Sleep(10 * time.Millisecond)
	}
}

type fake struct {
	t   *testing.T
	dir string
	cfg Config
}

func newFake(t *testing.T, steps ...step) *fake {
	t.Helper()
	return newFakeWith(t, "", steps)
}

func newImportFake(t *testing.T, importSteps []step, rpcSteps ...step) *fake {
	t.Helper()
	rpc, err := json.Marshal(rpcSteps)
	if err != nil {
		t.Fatal(err)
	}
	return newFakeWith(t, string(rpc), importSteps)
}

func newFakeWith(t *testing.T, rpcSteps string, steps []step) *fake {
	t.Helper()
	dir := t.TempDir()
	agent := t.TempDir()
	data, err := json.Marshal(steps)
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(fakeEnv, "1")
	t.Setenv(fakeDirEnv, dir)
	t.Setenv(fakeStepsEnv, string(data))
	t.Setenv(fakeRPCEnv, rpcSteps)
	t.Setenv(fakeMarkerEnv, markerValue)
	t.Setenv("GORACE", strings.TrimSpace(os.Getenv("GORACE")+" atexit_sleep_ms=0"))
	t.Setenv("PI_CODING_AGENT_DIR", inheritedDir)
	f := &fake{t: t, dir: dir, cfg: Config{Bin: exe, AgentDir: agent}}
	t.Cleanup(f.killSleeper)
	return f
}

func (f *fake) killSleeper() {
	if pid, ok := f.sleeperPID(); ok {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

func (f *fake) sleeperPID() (int, bool) {
	data, err := os.ReadFile(filepath.Join(f.dir, "sleeper.pid"))
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(string(data))
	return pid, err == nil
}

func (f *fake) pid() int {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.dir, "pid"))
	if err != nil {
		f.t.Fatalf("fake pid: %v", err)
	}
	pid, err := strconv.Atoi(string(data))
	if err != nil {
		f.t.Fatalf("fake pid: %v", err)
	}
	return pid
}

func (f *fake) exists(name string) bool {
	_, err := os.Stat(filepath.Join(f.dir, name))
	return err == nil
}

func (f *fake) file(name string) []byte {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.dir, name))
	if err != nil {
		f.t.Fatalf("read %s: %v", name, err)
	}
	return data
}

func (f *fake) frames() []string {
	f.t.Helper()
	text := strings.TrimRight(string(f.file("frames.log")), "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

func (f *fake) argv() []string {
	f.t.Helper()
	var argv []string
	if err := json.Unmarshal(f.file("argv.json"), &argv); err != nil {
		f.t.Fatal(err)
	}
	return argv
}

func (f *fake) env() map[string]string {
	f.t.Helper()
	env := map[string]string{}
	if err := json.Unmarshal(f.file("env.json"), &env); err != nil {
		f.t.Fatal(err)
	}
	return env
}

func (f *fake) heartbeat() int {
	info, err := os.Stat(filepath.Join(f.dir, "heartbeat"))
	if err != nil {
		return 0
	}
	return int(info.Size())
}

func testCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func nextPrompt(t *testing.T, l *Login) Prompt {
	t.Helper()
	select {
	case p, ok := <-l.Prompts():
		if !ok {
			t.Fatal("prompts closed before the expected prompt")
		}
		return p
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for a prompt")
	}
	return nil
}

func expectPromptsClosed(t *testing.T, l *Login) {
	t.Helper()
	select {
	case p, ok := <-l.Prompts():
		if ok {
			t.Fatalf("unexpected extra prompt %#v", p)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for prompts to close")
	}
}

func waitDone(t *testing.T, l *Login) {
	t.Helper()
	select {
	case <-l.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for the login to finish")
	}
}

func processGone(pid int) bool {
	return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

func shortGraces(t *testing.T) {
	t.Helper()
	old := defaultLimits
	defaultLimits.drain, defaultLimits.exit, defaultLimits.kill = 200*time.Millisecond, 2*time.Second, 200*time.Millisecond
	t.Cleanup(func() { defaultLimits = old })
}
