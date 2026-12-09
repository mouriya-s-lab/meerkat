package authbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeChild struct {
	done   chan struct{}
	mu     sync.Mutex
	err    error
	cancel int
	once   sync.Once
}

func newFakeChild() *fakeChild { return &fakeChild{done: make(chan struct{})} }

func (c *fakeChild) Done() <-chan struct{} { return c.done }

func (c *fakeChild) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func (c *fakeChild) Cancel() {
	c.mu.Lock()
	c.cancel++
	c.mu.Unlock()
	c.finish(errors.New("killed"))
}

func (c *fakeChild) finish(err error) {
	c.once.Do(func() {
		c.mu.Lock()
		c.err = err
		c.mu.Unlock()
		close(c.done)
	})
}

func (c *fakeChild) cancelCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cancel
}

func (c *fakeChild) exited() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

type fakeAnswer struct{ id, value string }

type fakeLogout struct {
	provider     string
	credentialID int64
}

type fakeOmpLogin struct {
	*fakeChild
	prompts   chan ompPrompt
	mu        sync.Mutex
	answers   []fakeAnswer
	answerErr error
}

func (l *fakeOmpLogin) Prompts() <-chan ompPrompt { return l.prompts }

func (l *fakeOmpLogin) Answer(id, value string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.answerErr != nil {
		return l.answerErr
	}
	l.answers = append(l.answers, fakeAnswer{id: id, value: value})
	return nil
}

func (l *fakeOmpLogin) recorded() []fakeAnswer {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]fakeAnswer(nil), l.answers...)
}

type fakeOMP struct {
	mu           sync.Mutex
	status       ompStatus
	statusErr    error
	startPrompts []ompPrompt
	startErr     error
	onStart      func(*fakeOmpLogin)
	logins       []*fakeOmpLogin
	logouts      []fakeLogout
	logoutErr    error
	imports      [][2]string
	importErr    func(key string) error
}

func (o *fakeOMP) Status(context.Context) (ompStatus, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.status, o.statusErr
}

func (o *fakeOMP) StartLogin(_ context.Context, providerID string) (ompLogin, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.startErr != nil {
		return nil, o.startErr
	}
	login := &fakeOmpLogin{fakeChild: newFakeChild(), prompts: make(chan ompPrompt, 16)}
	for _, p := range o.startPrompts {
		login.prompts <- p
	}
	o.logins = append(o.logins, login)
	if o.onStart != nil {
		o.onStart(login)
	}
	return login, nil
}

func (o *fakeOMP) Logout(_ context.Context, providerID string, credentialID int64) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.logouts = append(o.logouts, fakeLogout{provider: providerID, credentialID: credentialID})
	return o.logoutErr
}

func (o *fakeOMP) ImportAPIKey(_ context.Context, providerID, apiKey string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.imports = append(o.imports, [2]string{providerID, apiKey})
	if o.importErr != nil {
		return o.importErr(apiKey)
	}
	return nil
}

func (o *fakeOMP) importList() [][2]string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([][2]string(nil), o.imports...)
}

func (o *fakeOMP) logoutList() []fakeLogout {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]fakeLogout(nil), o.logouts...)
}

func (o *fakeOMP) login(i int) *fakeOmpLogin {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.logins[i]
}

func (o *fakeOMP) loginCount() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.logins)
}

func (o *fakeOMP) setPrompts(p ...ompPrompt) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.startPrompts = p
}

type fakeAgyLogin struct {
	*fakeChild
	authURL   string
	state     string
	mu        sync.Mutex
	submitted []string
	submitErr error
}

func (l *fakeAgyLogin) AuthURL() string { return l.authURL }
func (l *fakeAgyLogin) State() string   { return l.state }

func (l *fakeAgyLogin) SubmitCode(code string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.submitErr != nil {
		return l.submitErr
	}
	if l.exited() {
		return errors.New("login has exited")
	}
	l.submitted = append(l.submitted, code)
	return nil
}

func (l *fakeAgyLogin) codes() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.submitted...)
}

type fakeAgy struct {
	mu        sync.Mutex
	status    agyStatus
	statusErr error
	startErr  error
	state     string
	logins    []*fakeAgyLogin
	logouts   int
	logoutErr error
}

func (a *fakeAgy) Status() (agyStatus, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.status, a.statusErr
}

func (a *fakeAgy) Start(context.Context) (agyLogin, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.startErr != nil {
		return nil, a.startErr
	}
	state := a.state
	if state == "" {
		state = "agy-state-1"
	}
	login := &fakeAgyLogin{
		fakeChild: newFakeChild(),
		authURL:   "https://accounts.google.com/o/oauth2/auth?client_id=x&state=" + state,
		state:     state,
	}
	a.logins = append(a.logins, login)
	return login, nil
}

func (a *fakeAgy) Logout() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.logouts++
	return a.logoutErr
}

func (a *fakeAgy) login(i int) *fakeAgyLogin {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.logins[i]
}

func (a *fakeAgy) logoutCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.logouts
}

type harnessOpts struct {
	dir         string
	noOMP       bool
	noAgy       bool
	token       string
	hasActive   func(Runtime) bool
	onAgyLogout func()
}

type harness struct {
	t      *testing.T
	dir    string
	bridge *Bridge
	srv    *httptest.Server
	omp    *fakeOMP
	agy    *fakeAgy
	token  string
}

func newHarness(t *testing.T, opts harnessOpts) *harness {
	t.Helper()
	if opts.dir == "" {
		opts.dir = t.TempDir()
	}
	h := &harness{t: t, dir: opts.dir, token: opts.token}
	var omp ompDriver
	var agy agyDriver
	if !opts.noOMP {
		h.omp = &fakeOMP{}
		omp = h.omp
	}
	if !opts.noAgy {
		h.agy = &fakeAgy{}
		agy = h.agy
	}
	bridge, err := newBridge(Config{
		AuthDir:           opts.dir,
		HasActiveSessions: opts.hasActive,
		OnAgyLogout:       opts.onAgyLogout,
		OperatorToken:     opts.token,
	}, omp, agy)
	if err != nil {
		t.Fatalf("newBridge: %v", err)
	}
	h.bridge = bridge
	mux := http.NewServeMux()
	bridge.Register(mux)
	h.srv = httptest.NewServer(mux)
	t.Cleanup(func() {
		h.srv.Close()
		bridge.Close()
	})
	return h
}

type response struct {
	status int
	header http.Header
	raw    string
	json   map[string]any
}

func (r response) str(key string) string {
	v, _ := r.json[key].(string)
	return v
}

func (h *harness) request(method, path, body string, authorize bool) response {
	h.t.Helper()
	req, err := http.NewRequest(method, h.srv.URL+path, strings.NewReader(body))
	if err != nil {
		h.t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if authorize && h.token != "" {
		req.Header.Set("Authorization", "Bearer "+h.token)
	}
	return h.send(req)
}

func (h *harness) send(req *http.Request) response {
	h.t.Helper()
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		h.t.Fatalf("%s %s: %v", req.Method, req.URL.Path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		h.t.Fatal(err)
	}
	out := response{status: resp.StatusCode, header: resp.Header, raw: string(raw)}
	if len(bytes.TrimSpace(raw)) > 0 {
		var decoded map[string]any
		if err := json.Unmarshal(raw, &decoded); err == nil {
			out.json = decoded
		}
	}
	return out
}

func (h *harness) call(method, path string, body any) response {
	h.t.Helper()
	payload := ""
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			h.t.Fatal(err)
		}
		payload = string(raw)
	}
	return h.request(method, path, payload, true)
}

func (h *harness) startFlow(runtime, provider string) response {
	h.t.Helper()
	body := map[string]any{"runtime": runtime}
	if provider != "" {
		body["provider"] = provider
	}
	return h.call(http.MethodPost, "/v1/auth/flows", body)
}

func (h *harness) mustStart(runtime, provider string) response {
	h.t.Helper()
	resp := h.startFlow(runtime, provider)
	if resp.status != http.StatusCreated {
		h.t.Fatalf("start %s/%s = %d %s", runtime, provider, resp.status, resp.raw)
	}
	return resp
}

func (h *harness) getFlow(id string) response {
	h.t.Helper()
	return h.call(http.MethodGet, "/v1/auth/flows/"+id, nil)
}

func (h *harness) cancelFlow(id string) response {
	h.t.Helper()
	return h.call(http.MethodDelete, "/v1/auth/flows/"+id, nil)
}

func (h *harness) importKey(provider, key string) response {
	h.t.Helper()
	return h.call(http.MethodPost, "/v1/auth/omp/api-key", map[string]string{"provider": provider, "apiKey": key})
}

func eventually(t *testing.T, within time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func shorten(t *testing.T, set func()) {
	t.Helper()
	prev := []time.Duration{lockDeadline, lockPoll, flowTTL, terminalRetention, firstPromptTimeout, callbackTimeout, opTimeout}
	t.Cleanup(func() {
		lockDeadline, lockPoll, flowTTL, terminalRetention, firstPromptTimeout, callbackTimeout, opTimeout =
			prev[0], prev[1], prev[2], prev[3], prev[4], prev[5], prev[6]
	})
	set()
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func captureLogs(t *testing.T) *syncBuffer {
	t.Helper()
	buf := &syncBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

func loopbackAuthURL(port, state, redirectHost, path string) string {
	redirect := fmt.Sprintf("http://%s:%s%s", redirectHost, port, path)
	return "https://auth.example.com/authorize?client_id=x&response_type=code&state=" + state + "&redirect_uri=" + url.QueryEscape(redirect)
}

type loopbackReceiver struct {
	srv  *httptest.Server
	mu   sync.Mutex
	reqs []string
	port string
	code int
	loc  string
}

func newLoopbackReceiver(t *testing.T) *loopbackReceiver {
	t.Helper()
	r := &loopbackReceiver{code: http.StatusOK}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		r.reqs = append(r.reqs, req.Method+" "+req.URL.RequestURI())
		code, loc := r.code, r.loc
		r.mu.Unlock()
		if loc != "" {
			w.Header().Set("Location", loc)
		}
		w.WriteHeader(code)
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(r.srv.Close)
	u, err := url.Parse(r.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	r.port = u.Port()
	return r
}

func (r *loopbackReceiver) requests() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.reqs...)
}
