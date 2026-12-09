package authbridge

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

type realOpts struct {
	token       string
	hasActive   func(Runtime) bool
	onAgyLogout func()
}

type realHarness struct {
	*harness
	rec      string
	agentDir string
	dataDir  string
	logs     *syncBuffer
}

func newRealHarness(t *testing.T, opts realOpts) *realHarness {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	rec := t.TempDir()
	t.Setenv(fakeCLIEnv, "1")
	t.Setenv(fakeDirEnv, rec)
	t.Setenv("GORACE", strings.TrimSpace(os.Getenv("GORACE")+" atexit_sleep_ms=0"))
	logs := captureLogs(t)

	authDir := t.TempDir()
	agentDir := t.TempDir()
	dataDir := t.TempDir()
	bridge, err := New(Config{
		AuthDir:           authDir,
		OMP:               &OMPConfig{Bin: exe, AgentDir: agentDir},
		Agy:               &AgyConfig{Bin: exe, DataDir: dataDir},
		HasActiveSessions: opts.hasActive,
		OnAgyLogout:       opts.onAgyLogout,
		OperatorToken:     opts.token,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	mux := http.NewServeMux()
	bridge.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(func() {
		srv.Close()
		bridge.Close()
	})
	return &realHarness{
		harness:  &harness{t: t, dir: authDir, bridge: bridge, srv: srv, token: opts.token},
		rec:      rec,
		agentDir: agentDir,
		dataDir:  dataDir,
		logs:     logs,
	}
}

func (r *realHarness) record(name string) (string, bool) {
	raw, err := os.ReadFile(filepath.Join(r.rec, name))
	if err != nil {
		return "", false
	}
	return string(raw), true
}

func (r *realHarness) mustRecord(name string) string {
	r.t.Helper()
	var text string
	eventually(r.t, 10*time.Second, "record "+name, func() bool {
		var ok bool
		text, ok = r.record(name)
		return ok && text != ""
	})
	return text
}

func (r *realHarness) pid(name string) int {
	r.t.Helper()
	pid, err := strconv.Atoi(strings.TrimSpace(r.mustRecord(name)))
	if err != nil {
		r.t.Fatalf("record %s is not a pid: %v", name, err)
	}
	return pid
}

func processGone(pid int) bool {
	return syscall.Kill(pid, 0) == syscall.ESRCH
}

func (r *realHarness) requireProcessGone(pid int, what string) {
	r.t.Helper()
	eventually(r.t, 10*time.Second, what+" to be gone", func() bool { return processGone(pid) })
}

func (r *realHarness) waitState(id, want string) response {
	r.t.Helper()
	var last response
	eventually(r.t, 15*time.Second, "flow "+id+" to reach "+want, func() bool {
		last = r.getFlow(id)
		return last.str("state") == want
	})
	return last
}

func queryParam(t *testing.T, raw, key string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	return u.Query().Get(key)
}

func (r *realHarness) status() map[string]any {
	r.t.Helper()
	resp := r.call(http.MethodGet, "/v1/auth/status", nil)
	if resp.status != http.StatusOK {
		r.t.Fatalf("status = %d %s", resp.status, resp.raw)
	}
	return resp.json
}

func ompAccountsOf(status map[string]any) []map[string]any {
	omp, _ := status["omp"].(map[string]any)
	list, _ := omp["accounts"].([]any)
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		account, _ := item.(map[string]any)
		out = append(out, account)
	}
	return out
}

func accountsOfProvider(status map[string]any, provider string) []map[string]any {
	var out []map[string]any
	for _, account := range ompAccountsOf(status) {
		if account["provider"] == provider {
			out = append(out, account)
		}
	}
	return out
}

func TestRealOmpStatusListsProvidersAndAccounts(t *testing.T) {
	h := newRealHarness(t, realOpts{})
	status := h.status()
	if id, _ := status["storeId"].(string); id == "" {
		t.Fatalf("status without storeId: %v", status)
	}
	omp, _ := status["omp"].(map[string]any)
	wantProviders := []any{
		map[string]any{"id": "anthropic", "name": "Anthropic", "available": true, "authenticated": true},
		map[string]any{"id": "anthropic-long-lived", "name": "Anthropic (long-lived)", "available": true, "authenticated": true},
		map[string]any{"id": "zai-coding-plan", "name": "Z.AI (GLM Coding Plan)", "available": true, "authenticated": false},
		map[string]any{"id": "openai-codex", "name": "OpenAI Codex", "available": true, "authenticated": false},
	}
	if got := omp["providers"]; !reflect.DeepEqual(got, wantProviders) {
		t.Fatalf("omp providers = %#v, want %#v", got, wantProviders)
	}
	wantAccounts := []any{
		map[string]any{"credentialId": float64(3), "provider": "anthropic", "label": "me@example.com", "detail": "max plan", "type": "oauth", "active": true},
	}
	if got := omp["accounts"]; !reflect.DeepEqual(got, wantAccounts) {
		t.Fatalf("omp accounts = %#v, want exactly one row for the account that two login ids resolve to: %#v", got, wantAccounts)
	}
	agy, _ := status["agy"].(map[string]any)
	if agy["loggedIn"] != false {
		t.Fatalf("agy status = %v", status["agy"])
	}
	if flows, _ := status["flows"].([]any); len(flows) != 0 {
		t.Fatalf("flows = %v", status["flows"])
	}
	if dir, _ := h.record("omp-argv"); dir != "--mode rpc --no-ui --model openai/gpt-5.2" {
		t.Fatalf("omp argv = %q", dir)
	}
	frames := h.mustRecord("omp-frames.log")
	for _, want := range []string{`"type":"get_login_providers"`, `"type":"get_available_models"`, `"providerId":"anthropic"`, `"providerId":"anthropic-long-lived"`} {
		if !strings.Contains(frames, want) {
			t.Fatalf("status frames lack %s: %s", want, frames)
		}
	}
}

func TestRealOmpStatusListsAnAPIKeyAccountOfAProviderOnlyInTheModelCatalog(t *testing.T) {
	const key = "sk-live-CATALOG-secret-777"
	h := newRealHarness(t, realOpts{})
	if got := accountsOfProvider(h.status(), "openai"); len(got) != 0 {
		t.Fatalf("openai account before the import: %v", got)
	}
	if resp := h.importKey("openai", key); resp.status != http.StatusNoContent {
		t.Fatalf("import = %d %s", resp.status, resp.raw)
	}

	status := h.status()
	omp, _ := status["omp"].(map[string]any)
	providers, _ := omp["providers"].([]any)
	for _, item := range providers {
		if p, _ := item.(map[string]any); p["id"] == "openai" {
			t.Fatalf("openai is a login provider in this fixture: %v", p)
		}
	}
	got := accountsOfProvider(status, "openai")
	want := []map[string]any{{"credentialId": float64(4), "provider": "openai", "label": "API key #4", "detail": "stored API key #4", "type": "api_key", "active": true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("openai accounts = %v, want %v", got, want)
	}
	raw, _ := json.Marshal(status)
	if strings.Contains(string(raw), key) || strings.Contains(h.logs.String(), key) {
		t.Fatal("the api key leaked into status or logs")
	}
	frames := h.mustRecord("omp-frames.log")
	if !strings.Contains(frames, `"providerId":"openai"`) || strings.Contains(frames, key) {
		t.Fatalf("frames = %s", frames)
	}
}

func TestRealOmpStatusDedupesAnAliasThatResolvesToTheSameStoreRow(t *testing.T) {
	h := newRealHarness(t, realOpts{})
	if resp := h.importKey("zai", "sk-live-zai-secret"); resp.status != http.StatusNoContent {
		t.Fatalf("import = %d %s", resp.status, resp.raw)
	}
	status := h.status()
	got := accountsOfProvider(status, "zai")
	if len(got) != 1 || got[0]["credentialId"] != float64(4) || got[0]["type"] != "api_key" {
		t.Fatalf("zai accounts = %v, want exactly one (queried through zai-coding-plan and the model catalog)", got)
	}
	for _, account := range ompAccountsOf(status) {
		if account["provider"] == "zai-coding-plan" {
			t.Fatalf("an account carries the queried alias id: %v", account)
		}
	}
	if total := len(ompAccountsOf(status)); total != 2 {
		t.Fatalf("accounts = %v, want the anthropic and the zai row", ompAccountsOf(status))
	}
}

func TestRealAPIKeyImportOfAnAliasIdIsRefused(t *testing.T) {
	const key = "sk-live-ALIAS-secret-888"
	h := newRealHarness(t, realOpts{})
	resp := h.importKey("zai-coding-plan", key)
	want := `omp stored no usable credential under "zai-coding-plan": it is an alias or unknown provider id; an unusable row may remain in agent.db`
	if resp.status != http.StatusUnprocessableEntity || resp.str("error") != "provider_not_stored" || resp.str("message") != want {
		t.Fatalf("import = %d %s", resp.status, resp.raw)
	}
	if strings.Contains(resp.raw, key) || strings.Contains(h.logs.String(), key) {
		t.Fatal("the api key leaked into the response or the logs")
	}
	if got := h.mustRecord("import-stdin"); !strings.Contains(got, `"provider":"zai-coding-plan"`) {
		t.Fatalf("omp auth import did not run for the alias: %s", got)
	}
	if got := accountsOfProvider(h.status(), "zai"); len(got) != 0 {
		t.Fatalf("a stranded alias row is visible in status: %v", got)
	}
	if frames := h.mustRecord("omp-frames.log"); strings.Contains(frames, key) {
		t.Fatalf("frames contain the key: %s", frames)
	}
}

func TestRealOmpLoopbackFlowCompletesThroughTheCallback(t *testing.T) {
	h := newRealHarness(t, realOpts{})
	flow := h.mustStart("omp", "anthropic")
	id := flow.str("id")
	if flow.str("kind") != "oauth_loopback" || flow.str("state") != "pending" {
		t.Fatalf("flow = %s", flow.raw)
	}
	state := queryParam(t, flow.str("authUrl"), "state")
	if state != fakeLoginState {
		t.Fatalf("authUrl state = %q", state)
	}
	pid := h.pid("login-pid")

	time.Sleep(300 * time.Millisecond)
	if got := h.getFlow(id); got.str("state") != "pending" || processGone(pid) {
		t.Fatalf("flow did not stay pending after the start request returned: %s", got.raw)
	}
	listed, _ := h.status()["flows"].([]any)
	if len(listed) != 1 {
		t.Fatalf("status flows = %v", listed)
	}

	resp := h.callback(id, "https://app.example.net:8443/elsewhere?code=real-code&state="+state)
	if resp.status != http.StatusAccepted {
		t.Fatalf("callback = %d %s", resp.status, resp.raw)
	}
	done := h.waitState(id, "succeeded")
	if done.str("error") != "" {
		t.Fatalf("succeeded flow carries an error: %s", done.raw)
	}
	if got := h.mustRecord("login-code"); got != "real-code" {
		t.Fatalf("login code = %q", got)
	}
	if got := h.mustRecord("callback-requests"); got != "GET /callback?code=real-code&state="+state+"\n" {
		t.Fatalf("listener requests = %q", got)
	}
	h.requireProcessGone(pid, "finished login process")
	if listed, _ := h.status()["flows"].([]any); len(listed) != 0 {
		t.Fatalf("status still lists a finished flow: %v", listed)
	}
}

func TestRealOmpOAuthErrorCallbackFailsTheLoginWithOmpsText(t *testing.T) {
	h := newRealHarness(t, realOpts{})
	flow := h.mustStart("omp", "anthropic")
	id := flow.str("id")
	state := queryParam(t, flow.str("authUrl"), "state")

	resp := h.callback(id, "https://app.example.net/cb?error=access_denied&state="+state)
	if resp.status != http.StatusAccepted {
		t.Fatalf("callback = %d %s", resp.status, resp.raw)
	}
	failed := h.waitState(id, "failed")
	if failed.str("error") != "OAuth error: access_denied" {
		t.Fatalf("failed flow = %s", failed.raw)
	}
	if got := h.mustRecord("callback-requests"); got != "GET /callback?error=access_denied&state="+state+"\n" {
		t.Fatalf("listener requests = %q", got)
	}
	if _, ok := h.record("login-code"); ok {
		t.Fatal("a code was recorded for a failed login")
	}
}

func TestRealOmpForeignStateNeverReachesTheListener(t *testing.T) {
	h := newRealHarness(t, realOpts{})
	flow := h.mustStart("omp", "anthropic")
	id := flow.str("id")
	for _, landing := range []string{
		"https://app.example.net/cb?code=stolen&state=other",
		"https://app.example.net/cb?code=stolen",
	} {
		resp := h.callback(id, landing)
		if resp.status != http.StatusBadRequest || resp.str("error") != "state_mismatch" {
			t.Fatalf("callback %q = %d %s", landing, resp.status, resp.raw)
		}
	}
	if got, ok := h.record("callback-requests"); ok {
		t.Fatalf("listener was contacted: %q", got)
	}
	if got := h.getFlow(id); got.str("state") != "pending" {
		t.Fatalf("flow = %s", got.raw)
	}
}

func TestRealOmpPastedCodeCompletesTheLogin(t *testing.T) {
	h := newRealHarness(t, realOpts{})
	flow := h.mustStart("omp", "anthropic")
	id := flow.str("id")
	state := queryParam(t, flow.str("authUrl"), "state")

	var resp response
	eventually(t, 10*time.Second, "the paste request to be pending", func() bool {
		resp = h.input(id, "https://app.example.net/cb?code=pasted-code&state="+state)
		return resp.status != http.StatusConflict
	})
	if resp.status != http.StatusAccepted {
		t.Fatalf("input = %d %s", resp.status, resp.raw)
	}
	h.waitState(id, "succeeded")
	if got := h.mustRecord("login-code"); got != "pasted-code" {
		t.Fatalf("login code = %q", got)
	}
	frames := h.mustRecord("omp-frames.log")
	if !strings.Contains(frames, `"type":"extension_ui_response"`) || !strings.Contains(frames, `"id":"paste-1"`) {
		t.Fatalf("omp frames = %s", frames)
	}
}

func TestRealOmpDeviceCodeFlow(t *testing.T) {
	h := newRealHarness(t, realOpts{})
	flow := h.mustStart("omp", "github-copilot")
	id := flow.str("id")
	if flow.str("kind") != "device_code" || flow.str("verificationUri") != "https://github.com/login/device" || flow.str("userCode") != "WXYZ-5678" {
		t.Fatalf("flow = %s", flow.raw)
	}
	if err := os.WriteFile(filepath.Join(h.rec, "device-approve"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h.waitState(id, "succeeded")
}

func TestRealOmpPromptsEmittedJustBeforeTheLoginEndsAreNotLost(t *testing.T) {
	h := newRealHarness(t, realOpts{})
	for range 5 {
		resp := h.startFlow("omp", "instant-fail")
		if resp.status != http.StatusCreated {
			t.Fatalf("start = %d %s", resp.status, resp.raw)
		}
		id := resp.str("id")
		failed := h.waitState(id, "failed")
		if failed.str("error") != "denied by provider" || failed.str("kind") != "device_code" || failed.str("userCode") != "QQQQ-0000" || failed.str("verificationUri") != "https://github.com/login/device" {
			t.Fatalf("finished flow lost its prompt: %s", failed.raw)
		}
	}
}

func TestRealOmpDeleteKillsTheLoginProcess(t *testing.T) {
	h := newRealHarness(t, realOpts{})
	flow := h.mustStart("omp", "anthropic")
	id := flow.str("id")
	pid := h.pid("login-pid")

	resp := h.cancelFlow(id)
	if resp.status != http.StatusOK || resp.str("state") != "cancelled" {
		t.Fatalf("DELETE = %d %s", resp.status, resp.raw)
	}
	h.requireProcessGone(pid, "cancelled login process")

	again := h.mustStart("omp", "anthropic")
	if again.str("id") == id || again.str("state") != "pending" {
		t.Fatalf("restart after cancel = %s", again.raw)
	}
}

func TestRealCloseKillsPendingLoginProcesses(t *testing.T) {
	h := newRealHarness(t, realOpts{})
	h.mustStart("omp", "anthropic")
	ompPID := h.pid("login-pid")
	h.mustStart("agy", "")
	agyPID := h.pid("agy-pid")

	h.bridge.Close()
	h.requireProcessGone(ompPID, "omp login process")
	h.requireProcessGone(agyPID, "agy login process")
}

func TestRealAPIKeyImportSendsTheDocumentOnStdinOnly(t *testing.T) {
	const key = "sk-live-SECRET-123/abc+def"
	h := newRealHarness(t, realOpts{})
	resp := h.importKey("openai", key)
	if resp.status != http.StatusNoContent || resp.raw != "" {
		t.Fatalf("import = %d %q", resp.status, resp.raw)
	}
	want := `{"version":1,"credentials":[{"provider":"openai","credential":{"type":"api_key","key":"` + key + `"}}]}`
	if got := h.mustRecord("import-stdin"); got != want {
		t.Fatalf("stdin = %s\nwant    %s", got, want)
	}
	if got := h.mustRecord("import-argv"); got != `["auth","import","-"]` {
		t.Fatalf("argv = %s", got)
	}
	if got := h.mustRecord("import-agentdir"); got != h.agentDir {
		t.Fatalf("PI_CODING_AGENT_DIR = %q, want %q", got, h.agentDir)
	}
	if strings.Contains(h.logs.String(), key) {
		t.Fatalf("api key reached the logs: %s", h.logs.String())
	}
}

func TestRealAPIKeyImportFailureNeverEchoesTheKey(t *testing.T) {
	const key = "sk-live-SECRET-456"
	h := newRealHarness(t, realOpts{})
	t.Setenv(fakeImportFailEnv, "1")
	resp := h.importKey("openai", key)
	if resp.status != http.StatusBadGateway || resp.str("error") != "import_failed" {
		t.Fatalf("import = %d %s", resp.status, resp.raw)
	}
	if strings.Contains(resp.raw, key) || !strings.Contains(resp.raw, "[redacted]") {
		t.Fatalf("response leaks or lacks redaction: %s", resp.raw)
	}
	if strings.Contains(h.logs.String(), key) {
		t.Fatalf("api key reached the logs: %s", h.logs.String())
	}
}

func TestRealOmpLogout(t *testing.T) {
	h := newRealHarness(t, realOpts{})
	resp := h.call(http.MethodPost, "/v1/auth/omp/logout", map[string]any{"provider": "anthropic", "credentialId": 3})
	if resp.status != http.StatusNoContent {
		t.Fatalf("logout = %d %s", resp.status, resp.raw)
	}
	frames := h.mustRecord("omp-frames.log")
	if !strings.Contains(frames, `"type":"logout"`) || !strings.Contains(frames, `"providerId":"anthropic"`) || !strings.Contains(frames, `"credentialId":3`) {
		t.Fatalf("omp frames = %s", frames)
	}
	if got := accountsOfProvider(h.status(), "anthropic"); len(got) != 0 {
		t.Fatalf("account still listed after logout: %v", got)
	}

	resp = h.call(http.MethodPost, "/v1/auth/omp/logout", map[string]any{"provider": "anthropic", "credentialId": 99})
	if resp.status != http.StatusBadGateway || resp.str("error") != "logout_failed" || !strings.Contains(resp.str("message"), "Credential 99 is not stored for anthropic") {
		t.Fatalf("failing logout = %d %s", resp.status, resp.raw)
	}
}

func TestRealOmpLogoutRemovesAnAPIKeyAccountDiscoveredFromStatus(t *testing.T) {
	h := newRealHarness(t, realOpts{})
	if resp := h.importKey("openai", "sk-live-logout-secret"); resp.status != http.StatusNoContent {
		t.Fatalf("import = %d %s", resp.status, resp.raw)
	}
	accounts := accountsOfProvider(h.status(), "openai")
	if len(accounts) != 1 {
		t.Fatalf("openai accounts = %v", accounts)
	}
	resp := h.call(http.MethodPost, "/v1/auth/omp/logout", map[string]any{"provider": accounts[0]["provider"], "credentialId": accounts[0]["credentialId"]})
	if resp.status != http.StatusNoContent {
		t.Fatalf("logout = %d %s", resp.status, resp.raw)
	}
	if got := accountsOfProvider(h.status(), "openai"); len(got) != 0 {
		t.Fatalf("openai account after logout: %v", got)
	}
}

func TestRealOmpLogoutIsRefusedWhileSessionsAreLive(t *testing.T) {
	h := newRealHarness(t, realOpts{hasActive: func(rt Runtime) bool { return rt == RuntimeOMP }})
	resp := h.call(http.MethodPost, "/v1/auth/omp/logout", map[string]any{"provider": "anthropic", "credentialId": 3})
	if resp.status != http.StatusConflict || resp.str("error") != "conflict" {
		t.Fatalf("logout = %d %s", resp.status, resp.raw)
	}
	if _, ok := h.record("omp-argv"); ok {
		t.Fatal("omp was started for a refused logout")
	}
}

func TestRealAgyFlowSucceedsThroughTheLandingPageURL(t *testing.T) {
	h := newRealHarness(t, realOpts{})
	flow := h.mustStart("agy", "")
	id := flow.str("id")
	if flow.str("kind") != "manual_code" || flow.str("provider") != "google" || !strings.HasPrefix(flow.str("authUrl"), "https://accounts.google.com/o/oauth2/auth?") {
		t.Fatalf("flow = %s", flow.raw)
	}
	if strings.Contains(flow.raw, fakeAgyState) && !strings.Contains(flow.str("authUrl"), fakeAgyState) {
		t.Fatalf("flow leaks the captured state outside authUrl: %s", flow.raw)
	}
	pid := h.pid("agy-pid")
	time.Sleep(300 * time.Millisecond)
	if got := h.getFlow(id); got.str("state") != "pending" || processGone(pid) {
		t.Fatalf("flow did not stay pending after the start request returned: %s", got.raw)
	}

	resp := h.callback(id, "https://antigravity.google/oauth-callback?code=4%2F0real-code&state="+fakeAgyState)
	if resp.status != http.StatusAccepted {
		t.Fatalf("callback = %d %s", resp.status, resp.raw)
	}
	h.waitState(id, "succeeded")
	if got := h.mustRecord("agy-code"); got != "4/0real-code\n" {
		t.Fatalf("code on stdin = %q", got)
	}
	argv := h.mustRecord("agy-argv")
	wantArgv, _ := json.Marshal([]string{"acp", "--login", "--gemini-dir", h.dataDir, "--app-data-dir", "antigravity-cli"})
	if argv != string(wantArgv) {
		t.Fatalf("argv = %s, want %s", argv, wantArgv)
	}
	if got := h.mustRecord("agy-env"); got != "meerkat-agy-file-auth|1" {
		t.Fatalf("agy env = %q", got)
	}
	agy, _ := h.status()["agy"].(map[string]any)
	if agy["loggedIn"] != true || agy["email"] != fakeAgyEmail {
		t.Fatalf("agy status after login = %v", agy)
	}
}

func TestRealAgyRejectedCodeFailsTheFlowWithAgysText(t *testing.T) {
	h := newRealHarness(t, realOpts{})
	id := h.mustStart("agy", "").str("id")
	resp := h.input(id, fakeAgyBadCode)
	if resp.status != http.StatusAccepted {
		t.Fatalf("input = %d %s", resp.status, resp.raw)
	}
	failed := h.waitState(id, "failed")
	if !strings.Contains(failed.str("error"), "invalid_grant") {
		t.Fatalf("failed flow = %s", failed.raw)
	}
	agy, _ := h.status()["agy"].(map[string]any)
	if agy["loggedIn"] != false {
		t.Fatalf("agy status after failed login = %v", agy)
	}
}

func TestRealAgyOAuthErrorKillsTheChildAndFailsTheFlow(t *testing.T) {
	h := newRealHarness(t, realOpts{})
	id := h.mustStart("agy", "").str("id")
	pid := h.pid("agy-pid")

	resp := h.callback(id, "https://antigravity.google/oauth-callback?error=access_denied&state="+fakeAgyState)
	if resp.status != http.StatusAccepted || resp.str("state") != "failed" || resp.str("error") != "Authorization failed: access_denied" {
		t.Fatalf("callback = %d %s", resp.status, resp.raw)
	}
	h.requireProcessGone(pid, "agy login process")
	if got, ok := h.record("agy-code"); ok {
		t.Fatalf("an OAuth error reached agy's stdin: %q", got)
	}
}

func TestRealAgyDeleteKillsTheLoginProcess(t *testing.T) {
	h := newRealHarness(t, realOpts{})
	id := h.mustStart("agy", "").str("id")
	pid := h.pid("agy-pid")
	resp := h.cancelFlow(id)
	if resp.status != http.StatusOK || resp.str("state") != "cancelled" {
		t.Fatalf("DELETE = %d %s", resp.status, resp.raw)
	}
	h.requireProcessGone(pid, "cancelled agy process")
}

func seedAgyLogin(t *testing.T, dataDir string) {
	t.Helper()
	files := map[string]string{
		"antigravity-cli/antigravity-oauth-token":   `{"token":{"refresh_token":"r","access_token":"a"},"id_token_email":"` + fakeAgyEmail + `"}`,
		"antigravity-cli/acp_token.json":            `{"token":{"refresh_token":"r"}}`,
		"antigravity-cli/cache/acp-auth-state.json": `{}`,
		"antigravity-acp/acp_token.json":            `{"token":{"refresh_token":"r"}}`,
		"antigravity-cli/settings.json":             "{\n  \"theme\": \"dark\",\n  \"auth\": {\"method\": \"oauth\"},\n  \"zeta\": [1, 2]\n}\n",
		"antigravity-cli/conversations/c1.db":       "x",
		"antigravity-cli/conversations/c1.db-wal":   "x",
	}
	for name, body := range files {
		path := filepath.Join(dataDir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRealAgyLogoutRemovesCredentialsAndNotifiesOnce(t *testing.T) {
	var calls int
	h := newRealHarness(t, realOpts{onAgyLogout: func() { calls++ }})
	seedAgyLogin(t, h.dataDir)
	agy, _ := h.status()["agy"].(map[string]any)
	if agy["loggedIn"] != true || agy["email"] != fakeAgyEmail {
		t.Fatalf("seeded agy status = %v", agy)
	}

	resp := h.call(http.MethodPost, "/v1/auth/agy/logout", nil)
	if resp.status != http.StatusNoContent {
		t.Fatalf("logout = %d %s", resp.status, resp.raw)
	}
	if calls != 1 {
		t.Fatalf("OnAgyLogout called %d times", calls)
	}
	for _, gone := range []string{
		"antigravity-cli/antigravity-oauth-token",
		"antigravity-cli/acp_token.json",
		"antigravity-cli/cache/acp-auth-state.json",
		"antigravity-acp/acp_token.json",
		"antigravity-cli/conversations/c1.db",
		"antigravity-cli/conversations/c1.db-wal",
	} {
		if _, err := os.Stat(filepath.Join(h.dataDir, gone)); !os.IsNotExist(err) {
			t.Fatalf("%s still exists (err=%v)", gone, err)
		}
	}
	if _, err := os.Stat(filepath.Join(h.dataDir, "antigravity-acp", "logged-out")); err != nil {
		t.Fatalf("logged-out marker: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(h.dataDir, "antigravity-cli", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	settings := string(raw)
	if strings.Contains(settings, `"auth"`) || !strings.Contains(settings, `"theme": "dark"`) || !strings.Contains(settings, `"zeta"`) ||
		strings.Index(settings, `"theme"`) > strings.Index(settings, `"zeta"`) {
		t.Fatalf("settings after logout = %q", settings)
	}
	agy, _ = h.status()["agy"].(map[string]any)
	if agy["loggedIn"] != false {
		t.Fatalf("agy status after logout = %v", agy)
	}
}

func TestRealAgyLogoutIsRefusedWhileALoginFlowIsPending(t *testing.T) {
	var calls int
	h := newRealHarness(t, realOpts{onAgyLogout: func() { calls++ }})
	seedAgyLogin(t, h.dataDir)
	h.mustStart("agy", "")
	resp := h.call(http.MethodPost, "/v1/auth/agy/logout", nil)
	if resp.status != http.StatusConflict || resp.str("error") != "conflict" {
		t.Fatalf("logout = %d %s", resp.status, resp.raw)
	}
	if calls != 0 {
		t.Fatalf("OnAgyLogout called %d times for a refused logout", calls)
	}
	if _, err := os.Stat(filepath.Join(h.dataDir, "antigravity-cli", "antigravity-oauth-token")); err != nil {
		t.Fatalf("token removed by a refused logout: %v", err)
	}
}

func TestRealStoreLockExcludesASecondBridgeOnTheSameAuthDir(t *testing.T) {
	shorten(t, func() {
		lockDeadline = 300 * time.Millisecond
		lockPoll = 10 * time.Millisecond
	})
	a := newRealHarness(t, realOpts{})
	id := a.mustStart("omp", "anthropic").str("id")

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	other, err := New(Config{AuthDir: a.dir, OMP: &OMPConfig{Bin: exe, AgentDir: a.agentDir}})
	if err != nil {
		t.Fatalf("second New: %v", err)
	}
	mux := http.NewServeMux()
	other.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(func() {
		srv.Close()
		other.Close()
	})
	b := &harness{t: t, dir: a.dir, bridge: other, srv: srv}
	resp := b.importKey("openai", "sk-contended")
	if resp.status != http.StatusConflict || resp.str("error") != "auth_busy" {
		t.Fatalf("import on B while A's flow runs = %d %s", resp.status, resp.raw)
	}
	if _, ok := a.record("import-stdin"); ok {
		t.Fatal("omp import ran without the store lock")
	}

	a.cancelFlow(id)
	eventually(t, 10*time.Second, "B to get the lock after A's flow ended", func() bool {
		return b.importKey("openai", "sk-contended").status == http.StatusNoContent
	})
}
