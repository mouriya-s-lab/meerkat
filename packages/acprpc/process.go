package acprpc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

const AppDataDir = "antigravity-cli"

var proxyVars = []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"}

var loopbackHosts = []string{"localhost", "127.0.0.1", "::1"}

func LaunchArgs(dataDir string) []string {
	return []string{"acp", "--gemini-dir", dataDir, "--app-data-dir", AppDataDir, "--dangerously-skip-permissions"}
}

func LaunchEnv(base, extra []string) []string {
	env := slices.Concat(base, []string{
		"SSH_TTY=meerkat-agy-file-auth",
		"AGY_ACP_FORCE_FILE_STORAGE=1",
		"AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1",
		"AGY_CLI_DISABLE_AUTO_UPDATE=1",
	}, extra)
	if !slices.ContainsFunc(proxyVars, func(k string) bool { return lookup(env, k) != "" }) {
		return env
	}
	for _, k := range []string{"NO_PROXY", "no_proxy"} {
		env = append(env, k+"="+withLoopback(lookup(env, k)))
	}
	return env
}

func lookup(env []string, key string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(env[i], key+"="); ok {
			return v
		}
	}
	return ""
}

func withLoopback(v string) string {
	var hosts []string
	for h := range strings.SplitSeq(v, ",") {
		if h = strings.TrimSpace(h); h != "" {
			hosts = append(hosts, h)
		}
	}
	for _, h := range loopbackHosts {
		if !slices.Contains(hosts, h) {
			hosts = append(hosts, h)
		}
	}
	return strings.Join(hosts, ",")
}

type process struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	conn    *conn
	stderr  *tail
	drained chan struct{}
	exited  chan struct{}
	err     error
}

func start(bin string, args []string, dir string, env []string) (*process, error) {
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		stdoutR.Close()
		stdoutW.Close()
		return nil, err
	}
	cmd.Stdout, cmd.Stderr = stdoutW, stderrW
	p := &process{cmd: cmd, stdin: stdin, stderr: &tail{max: 64 << 10}, drained: make(chan struct{}), exited: make(chan struct{})}
	err = cmd.Start()
	stdoutW.Close()
	stderrW.Close()
	if err != nil {
		stdoutR.Close()
		stderrR.Close()
		return nil, fmt.Errorf("start %s: %w", bin, err)
	}
	go func() {
		_, _ = io.Copy(p.stderr, stderrR)
		stderrR.Close()
		close(p.drained)
	}()
	p.conn = newConn(stdoutR, stdin)
	go func() {
		<-p.conn.Closed()
		stdoutR.Close()
	}()
	go func() {
		p.err = cmd.Wait()
		p.kill()
		close(p.exited)
	}()
	return p, nil
}

func (p *process) closeStdin() { _ = p.stdin.Close() }

func (p *process) kill() {
	if p.cmd.Process != nil {
		_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
	}
}

func (p *process) stop(grace time.Duration) error {
	p.closeStdin()
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-p.exited:
	case <-timer.C:
		p.kill()
		<-p.exited
	}
	p.conn.Stop()
	var exit *exec.ExitError
	if errors.As(p.err, &exit) {
		return nil
	}
	return p.err
}

func (p *process) stderrTail() string {
	select {
	case <-p.drained:
	case <-time.After(2 * time.Second):
	}
	return p.stderr.String()
}
func (p *process) abort() {
	p.kill()
	<-p.exited
	p.conn.Stop()
}

type tail struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (t *tail) Write(b []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, b...)
	if over := len(t.buf) - t.max; over > 0 {
		t.buf = slices.Clone(t.buf[over:])
	}
	return len(b), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.buf))
}

func AgentVersion(ctx context.Context, bin string) (string, error) {
	out, err := exec.CommandContext(ctx, bin, "--version").Output()
	if err != nil {
		return "", fmt.Errorf("%s --version: %w", bin, err)
	}
	v := strings.TrimSpace(string(out))
	if v == "" {
		return "", fmt.Errorf("%s --version printed nothing", bin)
	}
	return strings.Fields(v)[len(strings.Fields(v))-1], nil
}
