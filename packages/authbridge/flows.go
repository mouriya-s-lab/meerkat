package authbridge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"sync"
	"time"
)

const (
	agyProvider = "google"
	agyPrompt   = "Open authUrl, sign in, then paste the code shown (or the URL of the page you land on)."
)

type flowState string

const (
	flowPending   flowState = "pending"
	flowSucceeded flowState = "succeeded"
	flowFailed    flowState = "failed"
	flowCancelled flowState = "cancelled"
	flowExpired   flowState = "expired"
)

func (s flowState) terminal() bool { return s != flowPending }

type flowHandle interface{ child() flowChild }

type ompHandle struct{ login ompLogin }

type agyHandle struct{ login agyLogin }

func (h ompHandle) child() flowChild { return h.login }
func (h agyHandle) child() flowChild { return h.login }

type flow struct {
	id           string
	runtime      Runtime
	provider     string
	createdAt    time.Time
	expiresAt    time.Time
	endedAt      time.Time
	state        flowState
	kind         flowKind
	errMsg       string
	pendingInput string
	handle       flowHandle
	ctx          context.Context
	cancelCtx    context.CancelFunc
	ready        chan struct{}
	readyClosed  bool
	finished     chan struct{}
}

type flowJSON struct {
	ID              string    `json:"id"`
	Runtime         Runtime   `json:"runtime"`
	Provider        string    `json:"provider"`
	State           flowState `json:"state"`
	Kind            string    `json:"kind,omitempty"`
	AuthURL         string    `json:"authUrl,omitempty"`
	VerificationURI string    `json:"verificationUri,omitempty"`
	UserCode        string    `json:"userCode,omitempty"`
	Prompt          string    `json:"prompt,omitempty"`
	Error           string    `json:"error,omitempty"`
	CreatedAt       string    `json:"createdAt"`
	ExpiresAt       string    `json:"expiresAt"`
}

type flowSnapshot struct {
	state        flowState
	kind         flowKind
	handle       flowHandle
	pendingInput string
}

type flowManager struct {
	mu        sync.Mutex
	flows     map[string]*flow
	busy      map[Runtime]int
	closed    bool
	wg        sync.WaitGroup
	ttl       time.Duration
	retention time.Duration
}

func newFlowManager(t timing) *flowManager {
	return &flowManager{
		flows:     make(map[string]*flow),
		busy:      make(map[Runtime]int),
		ttl:       t.flowTTL,
		retention: t.retention,
	}
}

func randomHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("authbridge: random id: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

func (m *flowManager) pruneLocked(now time.Time) {
	for id, f := range m.flows {
		if f.state.terminal() && now.Sub(f.endedAt) > m.retention {
			delete(m.flows, id)
		}
	}
}

func (m *flowManager) register(parent context.Context, rt Runtime, provider string) (*flow, *apiError) {
	id, err := randomHex(16)
	if err != nil {
		return nil, internalError(err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, errShuttingDown()
	}
	now := time.Now()
	m.pruneLocked(now)
	if m.busy[rt] > 0 {
		return nil, newAPIError(http.StatusConflict, "conflict", fmt.Sprintf("a %s logout is in progress", rt))
	}
	for _, f := range m.flows {
		if f.runtime == rt && f.provider == provider && f.state == flowPending {
			return nil, newAPIError(http.StatusConflict, "flow_active", fmt.Sprintf("a login flow for %s/%s is already active", rt, provider))
		}
	}
	ctx, cancel := context.WithCancel(parent)
	f := &flow{
		id:        id,
		runtime:   rt,
		provider:  provider,
		createdAt: now,
		expiresAt: now.Add(m.ttl),
		state:     flowPending,
		ctx:       ctx,
		cancelCtx: cancel,
		ready:     make(chan struct{}),
		finished:  make(chan struct{}),
	}
	m.flows[id] = f
	m.wg.Add(1)
	return f, nil
}

func (m *flowManager) markReadyLocked(f *flow) {
	if !f.readyClosed {
		f.readyClosed = true
		close(f.ready)
	}
}

func (m *flowManager) finishLocked(f *flow, st flowState, msg string) bool {
	if f.state.terminal() {
		return false
	}
	f.state = st
	f.errMsg = msg
	f.endedAt = time.Now()
	f.pendingInput = ""
	m.markReadyLocked(f)
	return true
}

func (m *flowManager) finish(f *flow, st flowState, msg string) {
	m.mu.Lock()
	changed := m.finishLocked(f, st, msg)
	m.mu.Unlock()
	if changed {
		slog.Info("authbridge flow ended", "flowId", f.id, "runtime", f.runtime, "provider", f.provider, "state", st)
	}
}

func (m *flowManager) finishFromChild(f *flow, err error) {
	if err != nil {
		m.finish(f, flowFailed, capMessage(err.Error(), 512))
		return
	}
	m.finish(f, flowSucceeded, "")
}

func (m *flowManager) end(f *flow) {
	f.cancelCtx()
	close(f.finished)
	m.wg.Done()
}

func (m *flowManager) discard(f *flow, st flowState, msg string) {
	m.mu.Lock()
	m.finishLocked(f, st, msg)
	delete(m.flows, f.id)
	m.mu.Unlock()
	m.end(f)
}

func (m *flowManager) attach(f *flow, h flowHandle, initial flowKind) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if f.state.terminal() {
		return false
	}
	f.handle = h
	if initial != nil {
		f.kind = initial
		m.markReadyLocked(f)
	}
	return true
}

func (m *flowManager) applyPrompt(f *flow, p ompPrompt) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if f.state.terminal() {
		return
	}
	f.kind = classifyOmpPrompt(f.kind, p)
	if in, ok := p.(ompInput); ok {
		f.pendingInput = in.ID
	}
	m.markReadyLocked(f)
}

func (m *flowManager) abort(f *flow, st flowState, msg string) {
	m.mu.Lock()
	changed := m.finishLocked(f, st, msg)
	handle := f.handle
	m.mu.Unlock()
	if changed {
		slog.Info("authbridge flow ended", "flowId", f.id, "runtime", f.runtime, "provider", f.provider, "state", st)
	}
	f.cancelCtx()
	if handle != nil {
		handle.child().Cancel()
	}
}

func (m *flowManager) closeAll() {
	m.mu.Lock()
	m.closed = true
	var pending []*flow
	for _, f := range m.flows {
		if !f.state.terminal() {
			pending = append(pending, f)
		}
	}
	m.mu.Unlock()
	for _, f := range pending {
		m.abort(f, flowCancelled, "authbridge is shutting down")
	}
}

func (m *flowManager) get(id string) (*flow, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLocked(time.Now())
	f, ok := m.flows[id]
	return f, ok
}

func (m *flowManager) hasPendingLocked(rt Runtime) bool {
	for _, f := range m.flows {
		if f.runtime == rt && f.state == flowPending {
			return true
		}
	}
	return false
}

func (m *flowManager) beginMutation(rt Runtime) (func(), *apiError) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, errShuttingDown()
	}
	m.pruneLocked(time.Now())
	if m.hasPendingLocked(rt) {
		return nil, newAPIError(http.StatusConflict, "conflict", fmt.Sprintf("a %s login flow is pending", rt))
	}
	m.busy[rt]++
	var once sync.Once
	return func() {
		once.Do(func() {
			m.mu.Lock()
			m.busy[rt]--
			m.mu.Unlock()
		})
	}, nil
}

func (m *flowManager) snapshot(f *flow) flowSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return flowSnapshot{state: f.state, kind: f.kind, handle: f.handle, pendingInput: f.pendingInput}
}

func (m *flowManager) claimInput(f *flow) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if f.state.terminal() || f.pendingInput == "" {
		return "", false
	}
	id := f.pendingInput
	f.pendingInput = ""
	return id, true
}

func (m *flowManager) restoreInput(f *flow, id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !f.state.terminal() && f.pendingInput == "" {
		f.pendingInput = id
	}
}

func (m *flowManager) view(f *flow) flowJSON {
	m.mu.Lock()
	defer m.mu.Unlock()
	return viewLocked(f)
}

func (m *flowManager) active() []flowJSON {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLocked(time.Now())
	pending := make([]*flow, 0, len(m.flows))
	for _, f := range m.flows {
		if f.state == flowPending {
			pending = append(pending, f)
		}
	}
	sort.Slice(pending, func(i, j int) bool {
		if !pending[i].createdAt.Equal(pending[j].createdAt) {
			return pending[i].createdAt.Before(pending[j].createdAt)
		}
		return pending[i].id < pending[j].id
	})
	out := make([]flowJSON, 0, len(pending))
	for _, f := range pending {
		out = append(out, viewLocked(f))
	}
	return out
}

func viewLocked(f *flow) flowJSON {
	j := flowJSON{
		ID:        f.id,
		Runtime:   f.runtime,
		Provider:  f.provider,
		State:     f.state,
		Error:     f.errMsg,
		CreatedAt: f.createdAt.UTC().Format(time.RFC3339),
		ExpiresAt: f.expiresAt.UTC().Format(time.RFC3339),
	}
	if f.kind != nil {
		j.Kind = f.kind.name()
		f.kind.fill(&j)
	}
	return j
}

type startedChild struct {
	handle  flowHandle
	prompts <-chan ompPrompt
	initial flowKind
}

func (b *Bridge) startChild(f *flow) (startedChild, error) {
	switch f.runtime {
	case RuntimeOMP:
		login, err := b.omp.StartLogin(f.ctx, f.provider)
		if err != nil {
			return startedChild{}, err
		}
		return startedChild{handle: ompHandle{login: login}, prompts: login.Prompts()}, nil
	case RuntimeAgy:
		login, err := b.agy.Start(f.ctx)
		if err != nil {
			return startedChild{}, err
		}
		kind := manualCodeKind{prompt: agyPrompt, authURL: login.AuthURL(), state: login.State()}
		return startedChild{handle: agyHandle{login: login}, initial: kind}, nil
	}
	return startedChild{}, fmt.Errorf("unknown runtime %q", f.runtime)
}

func (b *Bridge) startFlow(ctx context.Context, rt Runtime, provider string) (flowJSON, *apiError) {
	f, aerr := b.flows.register(b.ctx, rt, provider)
	if aerr != nil {
		return flowJSON{}, aerr
	}
	release, err := b.lock.acquire(f.ctx)
	if err != nil {
		b.flows.discard(f, flowFailed, "auth store unavailable")
		return flowJSON{}, lockError(err)
	}
	promptBy := time.Now().Add(b.timing.firstPrompt)
	deadline := time.AfterFunc(b.timing.firstPrompt, f.cancelCtx)
	started, err := b.startChild(f)
	deadline.Stop()
	if err != nil {
		release()
		cancelled := b.flows.snapshot(f).state == flowCancelled
		timedOut := f.ctx.Err() != nil
		b.flows.discard(f, flowFailed, capMessage(err.Error(), 512))
		switch {
		case b.ctx.Err() != nil:
			return flowJSON{}, errShuttingDown()
		case cancelled:
			return flowJSON{}, newAPIError(http.StatusConflict, "flow_not_pending", "the flow was cancelled while starting")
		case timedOut:
			return flowJSON{}, newAPIError(http.StatusGatewayTimeout, "timeout", "the login did not produce a prompt in time")
		}
		return flowJSON{}, newAPIError(http.StatusBadGateway, "login_failed", capMessage(err.Error(), 512))
	}
	if !b.flows.attach(f, started.handle, started.initial) {
		started.handle.child().Cancel()
		release()
		b.flows.end(f)
		if b.ctx.Err() != nil {
			return flowJSON{}, errShuttingDown()
		}
		return flowJSON{}, newAPIError(http.StatusConflict, "flow_not_pending", "the flow was cancelled while starting")
	}
	slog.Info("authbridge flow started", "flowId", f.id, "runtime", rt, "provider", provider)
	go b.runFlow(f, started, release)

	wait := time.NewTimer(time.Until(promptBy))
	defer wait.Stop()
	select {
	case <-f.ready:
	case <-wait.C:
		b.flows.abort(f, flowCancelled, "timed out waiting for the first prompt")
		<-f.finished
		return flowJSON{}, newAPIError(http.StatusGatewayTimeout, "timeout", "the login did not produce a prompt in time")
	case <-ctx.Done():
		b.flows.abort(f, flowCancelled, "request cancelled before the first prompt")
		<-f.finished
		return flowJSON{}, newAPIError(statusClientClosed, "request_cancelled", "the request was cancelled")
	}
	return b.flows.view(f), nil
}

func (b *Bridge) runFlow(f *flow, started startedChild, release func()) {
	defer b.flows.wg.Done()
	defer close(f.finished)
	defer f.cancelCtx()
	defer release()

	child := started.handle.child()
	prompts := started.prompts
	timer := time.NewTimer(time.Until(f.expiresAt))
	defer timer.Stop()
	for {
		select {
		case p, ok := <-prompts:
			if !ok {
				prompts = nil
				continue
			}
			b.flows.applyPrompt(f, p)
		case <-child.Done():
			b.drainPrompts(f, prompts)
			b.flows.finishFromChild(f, child.Err())
			return
		case <-timer.C:
			b.flows.finish(f, flowExpired, "the flow expired")
			f.cancelCtx()
			child.Cancel()
			return
		}
	}
}

func (b *Bridge) drainPrompts(f *flow, prompts <-chan ompPrompt) {
	for prompts != nil {
		select {
		case p, ok := <-prompts:
			if !ok {
				return
			}
			b.flows.applyPrompt(f, p)
		default:
			return
		}
	}
}

func (b *Bridge) cancelFlow(ctx context.Context, f *flow) {
	b.flows.abort(f, flowCancelled, "")
	select {
	case <-f.finished:
	case <-ctx.Done():
	}
}

func lockError(err error) *apiError {
	switch {
	case errors.Is(err, errAuthBusy):
		return newAPIError(http.StatusConflict, "auth_busy", "another authentication operation holds the auth store lock")
	case errors.Is(err, errLockClosed), errors.Is(err, context.Canceled):
		return errShuttingDown()
	case errors.Is(err, context.DeadlineExceeded):
		return newAPIError(http.StatusGatewayTimeout, "timeout", "timed out waiting for the auth store lock")
	}
	return internalError(err)
}
