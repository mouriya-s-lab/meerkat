package agyauth

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	maxLineLen       = 1 << 20
	maxErrLineLen    = 512
	readerDrainGrace = 2 * time.Second
)

var urlPattern = regexp.MustCompile(`https://accounts\.google\.com/o/oauth2/[^\s\x00-\x1f\x7f]*\?[^\s\x00-\x1f\x7f]+`)

var loginEnv = []string{
	"SSH_TTY=meerkat-agy-file-auth",
	"AGY_ACP_FORCE_FILE_STORAGE=1",
	"AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1",
	"AGY_CLI_DISABLE_AUTO_UPDATE=1",
}

var errCancelled = errors.New("agy login cancelled")

type Login struct {
	cmd     *exec.Cmd
	dataDir string
	authURL string
	state   string

	urlCh   chan string
	readers sync.WaitGroup
	done    chan struct{}
	err     error

	cancelled atomic.Bool

	lineMu  sync.Mutex
	last    string
	urlSeen bool

	stdinMu     sync.Mutex
	stdin       *os.File
	stdinClosed bool
	submitted   bool
}

func Start(ctx context.Context, cfg Config) (*Login, error) {
	if cfg.DataDir == "" {
		return nil, errors.New("agyauth: data dir is required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	bin := cfg.Bin
	if bin == "" {
		bin = "agy"
	}

	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("agyauth: create stdin pipe: %w", err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		closeAll(stdinR, stdinW)
		return nil, fmt.Errorf("agyauth: create stdout pipe: %w", err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		closeAll(stdinR, stdinW, outR, outW)
		return nil, fmt.Errorf("agyauth: create stderr pipe: %w", err)
	}

	cmd := exec.Command(bin, "acp", "--login", "--gemini-dir", cfg.DataDir, "--app-data-dir", cliAppDir)
	cmd.Env = append(os.Environ(), loginEnv...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdinR, outW, errW
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		closeAll(stdinR, stdinW, outR, outW, errR, errW)
		return nil, fmt.Errorf("agyauth: start %s: %w", bin, err)
	}
	closeAll(stdinR, outW, errW)

	l := &Login{
		cmd:     cmd,
		dataDir: cfg.DataDir,
		stdin:   stdinW,
		urlCh:   make(chan string, 1),
		done:    make(chan struct{}),
	}
	l.readers.Add(2)
	go l.scan(outR)
	go l.scan(errR)
	go l.wait(outR, errR)

	select {
	case raw := <-l.urlCh:
		return l.adopt(raw)
	case <-l.done:
		select {
		case raw := <-l.urlCh:
			return l.adopt(raw)
		default:
		}
		return nil, fmt.Errorf("agyauth: login exited before printing a sign-in URL: %w", l.err)
	case <-ctx.Done():
		l.Cancel()
		return nil, ctx.Err()
	}
}

func (l *Login) adopt(raw string) (*Login, error) {
	u, err := url.Parse(raw)
	if err != nil {
		l.Cancel()
		return nil, errors.New("agyauth: login printed an unparseable sign-in URL")
	}
	state := u.Query().Get("state")
	if state == "" {
		l.Cancel()
		return nil, errors.New("agyauth: sign-in URL carries no state parameter")
	}
	l.authURL = raw
	l.state = state
	return l, nil
}

func closeAll(files ...*os.File) {
	for _, f := range files {
		_ = f.Close()
	}
}

func (l *Login) scan(f *os.File) {
	defer l.readers.Done()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), maxLineLen)
	for sc.Scan() {
		l.observe(sc.Text())
	}
	_, _ = io.Copy(io.Discard, f)
}

func (l *Login) observe(line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	l.lineMu.Lock()
	defer l.lineMu.Unlock()
	l.last = printable(line)
	if !l.urlSeen {
		if raw := urlPattern.FindString(line); raw != "" {
			l.urlSeen = true
			l.urlCh <- raw
		}
	}
}

func printable(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	if len(s) > maxErrLineLen {
		s = s[:maxErrLineLen]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return s
}

func (l *Login) lastLine() string {
	l.lineMu.Lock()
	defer l.lineMu.Unlock()
	return l.last
}

func (l *Login) wait(outR, errR *os.File) {
	werr := l.cmd.Wait()
	drained := make(chan struct{})
	go func() {
		l.readers.Wait()
		close(drained)
	}()
	grace := time.NewTimer(readerDrainGrace)
	select {
	case <-drained:
	case <-grace.C:
	}
	grace.Stop()
	closeAll(outR, errR)
	<-drained

	l.stdinMu.Lock()
	l.stdinClosed = true
	_ = l.stdin.Close()
	l.stdinMu.Unlock()

	l.err = l.outcome(werr)
	close(l.done)
}

func (l *Login) outcome(werr error) error {
	if werr != nil {
		if l.cancelled.Load() {
			return errCancelled
		}
		if last := l.lastLine(); last != "" {
			return fmt.Errorf("agy login failed: %s", last)
		}
		return fmt.Errorf("agy login failed: %v", werr)
	}
	doc, present, err := readTokenDoc(tokenPath(l.dataDir))
	if err != nil {
		return fmt.Errorf("agy login finished without a usable token: %w", err)
	}
	if !present {
		return errors.New("agy login finished without writing a token file")
	}
	if !doc.hasRefreshToken() {
		return errors.New("agy login finished with a token file that has no refresh token")
	}
	if err := os.Remove(loggedOutPath(l.dataDir)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("agy login succeeded but the logged-out marker could not be removed: %w", err)
	}
	return nil
}

func (l *Login) AuthURL() string { return l.authURL }

func (l *Login) State() string { return l.state }

func (l *Login) SubmitCode(code string) error {
	if code == "" {
		return errors.New("agyauth: authorization code is empty")
	}
	if len(code) > maxCodeLen {
		return errors.New("agyauth: authorization code is too long")
	}
	if strings.ContainsAny(code, "\r\n") {
		return errors.New("agyauth: authorization code contains a line break")
	}
	l.stdinMu.Lock()
	defer l.stdinMu.Unlock()
	if l.stdinClosed {
		return errors.New("agyauth: login has already finished")
	}
	if l.submitted {
		return errors.New("agyauth: authorization code was already submitted")
	}
	if _, err := io.WriteString(l.stdin, code+"\n"); err != nil {
		return fmt.Errorf("agyauth: write authorization code: %w", err)
	}
	l.submitted = true
	return nil
}

func (l *Login) Done() <-chan struct{} { return l.done }

func (l *Login) Err() error {
	select {
	case <-l.done:
		return l.err
	default:
		return nil
	}
}

func (l *Login) Cancel() {
	select {
	case <-l.done:
		return
	default:
	}
	l.cancelled.Store(true)
	if err := syscall.Kill(-l.cmd.Process.Pid, syscall.SIGKILL); err != nil {
		_ = l.cmd.Process.Kill()
	}
	<-l.done
}
