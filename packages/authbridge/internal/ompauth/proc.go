package ompauth

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	maxErrLineLen   = 512
	errLineCapBytes = 4 * maxErrLineLen
)

type limits struct {
	maxFrame          int
	drain, exit, kill time.Duration
}

var defaultLimits = limits{maxFrame: 64 << 20, drain: 2 * time.Second, exit: 5 * time.Second, kill: 2 * time.Second}

var errFrameTooLarge = errors.New("omp sent a frame larger than the allowed size")

type frame struct {
	Type         string          `json:"type"`
	ID           string          `json:"id"`
	Command      string          `json:"command"`
	Success      bool            `json:"success"`
	Data         json.RawMessage `json:"data"`
	Error        string          `json:"error"`
	Method       string          `json:"method"`
	URL          string          `json:"url"`
	LaunchURL    string          `json:"launchUrl"`
	Instructions string          `json:"instructions"`
	Title        string          `json:"title"`
	Placeholder  string          `json:"placeholder"`
}

type header struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

type listProvidersCommand struct{ header }

type listModelsCommand struct{ header }

type providerCommand struct {
	header
	ProviderID string `json:"providerId"`
}

type logoutCommand struct {
	header
	ProviderID   string `json:"providerId"`
	CredentialID int64  `json:"credentialId"`
}

type uiResponse struct {
	Type  string `json:"type"`
	ID    string `json:"id"`
	Value string `json:"value"`
}

type proc struct {
	cmd *exec.Cmd
	pid int
	lim limits

	stdin     *os.File
	stdinOnce sync.Once
	stdinDone atomic.Bool

	outR, errR *os.File
	readers    sync.WaitGroup

	frames      chan frame
	discard     chan struct{}
	discardOnce sync.Once

	lineMu  sync.Mutex
	last    string
	readErr error

	waitErr error
	reaped  chan struct{}
	exited  chan struct{}

	seq int
}

func openRPC(ctx context.Context, cfg Config) (*proc, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p, err := startProc(cfg, "--mode", "rpc", "--no-ui", "--model", bootstrapModel)
	if err != nil {
		return nil, err
	}
	if err := p.awaitReady(ctx); err != nil {
		p.abort()
		return nil, err
	}
	return p, nil
}

func startProc(cfg Config, args ...string) (*proc, error) {
	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("ompauth: create stdin pipe: %w", err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		closeAll(stdinR, stdinW)
		return nil, fmt.Errorf("ompauth: create stdout pipe: %w", err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		closeAll(stdinR, stdinW, outR, outW)
		return nil, fmt.Errorf("ompauth: create stderr pipe: %w", err)
	}

	bin := cfg.bin()
	cmd := exec.Command(bin, args...)
	cmd.Env = cfg.env()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdinR, outW, errW
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		closeAll(stdinR, stdinW, outR, outW, errR, errW)
		return nil, fmt.Errorf("ompauth: start %s: %w", bin, err)
	}
	closeAll(stdinR, outW, errW)

	p := &proc{
		cmd:     cmd,
		pid:     cmd.Process.Pid,
		lim:     defaultLimits,
		stdin:   stdinW,
		outR:    outR,
		errR:    errR,
		frames:  make(chan frame),
		discard: make(chan struct{}),
		reaped:  make(chan struct{}),
		exited:  make(chan struct{}),
	}
	p.readers.Add(2)
	go p.readFrames()
	go p.drainStderr()
	go p.reap()
	return p, nil
}

func closeAll(files ...*os.File) {
	for _, f := range files {
		_ = f.Close()
	}
}

func (p *proc) reap() {
	p.waitErr = p.cmd.Wait()
	close(p.reaped)

	drained := make(chan struct{})
	go func() {
		p.readers.Wait()
		close(drained)
	}()
	grace := time.NewTimer(p.lim.drain)
	select {
	case <-drained:
	case <-grace.C:
	}
	grace.Stop()
	closeAll(p.outR, p.errR)
	<-drained

	p.closeStdin()
	close(p.exited)
}

func (p *proc) readFrames() {
	defer p.readers.Done()
	defer close(p.frames)
	r := bufio.NewReaderSize(p.outR, 64<<10)
	for {
		line, err := readLine(r, p.lim.maxFrame)
		if errors.Is(err, errFrameTooLarge) {
			p.lineMu.Lock()
			p.readErr = err
			p.lineMu.Unlock()
			p.signalGroup(syscall.SIGKILL)
			return
		}
		if len(bytes.TrimSpace(line)) > 0 {
			var f frame
			if json.Unmarshal(line, &f) == nil {
				select {
				case p.frames <- f:
				case <-p.discard:
				}
			}
		}
		if err != nil {
			return
		}
	}
}

func readLine(r *bufio.Reader, maxFrame int) ([]byte, error) {
	var line []byte
	for {
		chunk, err := r.ReadSlice('\n')
		if len(line)+len(chunk) > maxFrame {
			return nil, errFrameTooLarge
		}
		line = append(line, chunk...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return line, err
	}
}

func (p *proc) drainStderr() {
	defer p.readers.Done()
	r := bufio.NewReaderSize(p.errR, 4<<10)
	var cur []byte
	for {
		chunk, err := r.ReadSlice('\n')
		if room := errLineCapBytes - len(cur); room > 0 {
			cur = append(cur, chunk[:min(room, len(chunk))]...)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if line := printable(strings.TrimSpace(string(cur))); line != "" {
			p.lineMu.Lock()
			p.last = line
			p.lineMu.Unlock()
		}
		cur = cur[:0]
		if err != nil {
			return
		}
	}
}

func printable(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	if len(s) > maxErrLineLen {
		cut := maxErrLineLen
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut]
	}
	return s
}

func (p *proc) failure() string {
	p.lineMu.Lock()
	readErr, last := p.readErr, p.last
	p.lineMu.Unlock()
	switch {
	case readErr != nil:
		return readErr.Error()
	case last != "":
		return last
	case p.waitErr != nil:
		return p.waitErr.Error()
	}
	return "no diagnostic output"
}

func (p *proc) nextID() string {
	p.seq++
	return strconv.Itoa(p.seq)
}

func (p *proc) send(v any) error {
	if p.stdinDone.Load() {
		return errStdinClosed
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return fmt.Errorf("ompauth: encode frame: %w", err)
	}
	if _, err := p.stdin.Write(buf.Bytes()); err != nil {
		return fmt.Errorf("ompauth: write to omp: %w", err)
	}
	return nil
}

var errStdinClosed = errors.New("ompauth: omp is no longer accepting input")

func (p *proc) closeStdin() {
	p.stdinOnce.Do(func() {
		p.stdinDone.Store(true)
		_ = p.stdin.Close()
	})
}

func (p *proc) discardFrames() {
	p.discardOnce.Do(func() { close(p.discard) })
}

func (p *proc) signalGroup(sig syscall.Signal) {
	select {
	case <-p.reaped:
		return
	default:
	}
	_ = syscall.Kill(-p.pid, sig)
}

func (p *proc) terminate() {
	p.signalGroup(syscall.SIGTERM)
	grace := p.lim.kill
	go func() {
		t := time.NewTimer(grace)
		defer t.Stop()
		select {
		case <-p.reaped:
		case <-t.C:
			p.signalGroup(syscall.SIGKILL)
		}
	}()
}

func (p *proc) abort() {
	p.discardFrames()
	p.signalGroup(syscall.SIGKILL)
	<-p.exited
}

func (p *proc) finish(ctx context.Context) {
	p.discardFrames()
	p.closeStdin()
	timer := time.NewTimer(p.lim.exit)
	defer timer.Stop()
	select {
	case <-p.exited:
		return
	case <-ctx.Done():
	case <-timer.C:
	}
	p.signalGroup(syscall.SIGKILL)
	<-p.exited
}

func (p *proc) awaitReady(ctx context.Context) error {
	for {
		select {
		case f, ok := <-p.frames:
			if !ok {
				return p.streamEnded(ctx, "ready")
			}
			if f.Type == "ready" {
				return nil
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (p *proc) streamEnded(ctx context.Context, what string) error {
	select {
	case <-p.exited:
	case <-ctx.Done():
		return ctx.Err()
	}
	return fmt.Errorf("ompauth: omp exited before %s: %s", what, p.failure())
}

func (p *proc) call(ctx context.Context, typ string, build func(header) any) (json.RawMessage, error) {
	out, err := p.callAll(ctx, []request{{typ: typ, build: build}})
	if err != nil {
		return nil, err
	}
	return out[0], nil
}

type request struct {
	typ   string
	build func(header) any
}

func (p *proc) callAll(ctx context.Context, requests []request) ([]json.RawMessage, error) {
	pending := make(map[string]int, len(requests))
	outgoing := make([]any, len(requests))
	for i, r := range requests {
		id := p.nextID()
		pending[id] = i
		outgoing[i] = r.build(header{ID: id, Type: r.typ})
	}
	sent := make(chan error, 1)
	go func() {
		for _, frame := range outgoing {
			if err := p.send(frame); err != nil {
				sent <- err
				return
			}
		}
		sent <- nil
	}()

	answers := make([]json.RawMessage, len(requests))
	for len(pending) > 0 {
		select {
		case f, ok := <-p.frames:
			if !ok {
				return nil, p.streamEnded(ctx, "answering "+requests[0].typ)
			}
			i, known := pending[f.ID]
			if f.Type != "response" || !known {
				continue
			}
			delete(pending, f.ID)
			if !f.Success {
				return nil, responseError(f)
			}
			answers[i] = f.Data
		case err := <-sent:
			if err != nil {
				return nil, p.sendFailed(ctx, err)
			}
			sent = nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return answers, nil
}

func (p *proc) sendFailed(ctx context.Context, err error) error {
	t := time.NewTimer(p.lim.drain)
	defer t.Stop()
	select {
	case <-p.exited:
		return fmt.Errorf("%w: %s", err, p.failure())
	case <-ctx.Done():
	case <-t.C:
	}
	return err
}

func responseError(f frame) error {
	if f.Error == "" {
		return fmt.Errorf("ompauth: omp %s failed", f.Command)
	}
	return errors.New(f.Error)
}
