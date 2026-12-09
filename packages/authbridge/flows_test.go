package authbridge

import (
	"errors"
	"net/http"
	"reflect"
	"testing"
	"time"
)

func flowIDs(resp response) []string {
	items, _ := resp.json["flows"].([]any)
	ids := make([]string, 0, len(items))
	for _, item := range items {
		if m, ok := item.(map[string]any); ok {
			id, _ := m["id"].(string)
			ids = append(ids, id)
		}
	}
	return ids
}

func TestFlowActiveConflictIsPerRuntimeAndProvider(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	h.omp.setPrompts(devicePrompt())

	first := h.mustStart("omp", "anthropic")
	if got := h.startFlow("omp", "anthropic"); got.status != http.StatusConflict || got.str("error") != "flow_active" {
		t.Fatalf("second flow on the same provider = %d %s", got.status, got.raw)
	}
	if got := h.startFlow("omp", "openai"); got.status != http.StatusCreated {
		t.Fatalf("flow on another provider = %d %s", got.status, got.raw)
	}
	if got := h.mustStart("agy", ""); got.str("provider") != "google" {
		t.Fatalf("agy provider = %q, want google", got.str("provider"))
	}
	if got := h.startFlow("agy", "google"); got.status != http.StatusConflict || got.str("error") != "flow_active" {
		t.Fatalf("second agy flow = %d %s", got.status, got.raw)
	}
	if h.omp.loginCount() != 2 || len(h.agy.logins) != 1 {
		t.Fatalf("children started: omp=%d agy=%d, want 2 and 1", h.omp.loginCount(), len(h.agy.logins))
	}

	h.cancelFlow(first.str("id"))
	if got := h.startFlow("omp", "anthropic"); got.status != http.StatusCreated {
		t.Fatalf("flow after the previous one ended = %d %s", got.status, got.raw)
	}
}

func TestFlowShapeAndStatusListing(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	h.omp.setPrompts(devicePrompt())
	h.omp.status = ompStatus{
		Providers: []ompProvider{
			{ID: "anthropic", Name: "Anthropic", Available: true, Authenticated: true},
			{ID: "zai", Name: "Z.AI", Available: true},
		},
		Accounts: []ompAccount{
			{CredentialID: 7, Provider: "anthropic", Label: "me@example.com", Type: "oauth", Active: true},
			{CredentialID: 2, Provider: "openai", Label: "API key #2", Detail: "stored API key #2", Type: "api_key", Active: true},
		},
	}
	h.agy.status = agyStatus{LoggedIn: true, Email: "me@example.com"}

	flow := h.mustStart("omp", "anthropic")
	allowed := map[string]bool{"id": true, "runtime": true, "provider": true, "state": true, "kind": true, "authUrl": true, "verificationUri": true, "userCode": true, "prompt": true, "error": true, "createdAt": true, "expiresAt": true}
	for key := range flow.json {
		if !allowed[key] {
			t.Fatalf("flow JSON carries unexpected key %q: %s", key, flow.raw)
		}
	}
	if flow.str("state") != "pending" || flow.str("kind") != "device_code" || flow.str("runtime") != "omp" {
		t.Fatalf("flow = %s", flow.raw)
	}
	if flow.str("verificationUri") != "https://device.example.com/verify" || flow.str("userCode") != "ABCD-1234" {
		t.Fatalf("device flow = %s", flow.raw)
	}
	created, err := time.Parse(time.RFC3339, flow.str("createdAt"))
	if err != nil {
		t.Fatalf("createdAt: %v", err)
	}
	expires, err := time.Parse(time.RFC3339, flow.str("expiresAt"))
	if err != nil {
		t.Fatalf("expiresAt: %v", err)
	}
	if ttl := expires.Sub(created); ttl < 9*time.Minute || ttl > 11*time.Minute {
		t.Fatalf("flow ttl = %v, want about 10m", ttl)
	}
	if len(flow.str("id")) != 32 {
		t.Fatalf("flow id %q is not 128-bit hex", flow.str("id"))
	}

	status := h.call(http.MethodGet, "/v1/auth/status", nil)
	if status.status != http.StatusOK {
		t.Fatalf("status = %d %s", status.status, status.raw)
	}
	if ids := flowIDs(status); len(ids) != 1 || ids[0] != flow.str("id") {
		t.Fatalf("status flows = %v, want [%s]", ids, flow.str("id"))
	}
	omp, _ := status.json["omp"].(map[string]any)
	wantProviders := []any{
		map[string]any{"id": "anthropic", "name": "Anthropic", "available": true, "authenticated": true},
		map[string]any{"id": "zai", "name": "Z.AI", "available": true, "authenticated": false},
	}
	if got := omp["providers"]; !reflect.DeepEqual(got, wantProviders) {
		t.Fatalf("providers = %v, want %v", got, wantProviders)
	}
	wantAccounts := []any{
		map[string]any{"credentialId": float64(7), "provider": "anthropic", "label": "me@example.com", "type": "oauth", "active": true},
		map[string]any{"credentialId": float64(2), "provider": "openai", "label": "API key #2", "detail": "stored API key #2", "type": "api_key", "active": true},
	}
	if got := omp["accounts"]; !reflect.DeepEqual(got, wantAccounts) {
		t.Fatalf("accounts = %v, want %v", got, wantAccounts)
	}
	agy, _ := status.json["agy"].(map[string]any)
	if agy["loggedIn"] != true || agy["email"] != "me@example.com" {
		t.Fatalf("agy status = %v", agy)
	}

	h.cancelFlow(flow.str("id"))
	if ids := flowIDs(h.call(http.MethodGet, "/v1/auth/status", nil)); len(ids) != 0 {
		t.Fatalf("a cancelled flow is still listed as active: %v", ids)
	}
}

func TestFlowExpiresAndKillsChild(t *testing.T) {
	shorten(t, func() { flowTTL = 150 * time.Millisecond })
	h := newHarness(t, harnessOpts{})
	h.omp.setPrompts(devicePrompt())
	flow := h.mustStart("omp", "anthropic")
	id := flow.str("id")

	eventually(t, 3*time.Second, "flow to expire", func() bool {
		return h.getFlow(id).str("state") == "expired"
	})
	login := h.omp.login(0)
	eventually(t, 3*time.Second, "child to be killed", func() bool { return login.exited() })
	if login.cancelCount() < 1 {
		t.Fatal("expiry did not cancel the child")
	}
	if ids := flowIDs(h.call(http.MethodGet, "/v1/auth/status", nil)); len(ids) != 0 {
		t.Fatalf("expired flow still active: %v", ids)
	}
	if got := h.startFlow("omp", "anthropic"); got.status != http.StatusCreated {
		t.Fatalf("flow after expiry = %d %s", got.status, got.raw)
	}
}

func TestTerminalFlowsArePrunedAfterRetention(t *testing.T) {
	shorten(t, func() { terminalRetention = 150 * time.Millisecond })
	h := newHarness(t, harnessOpts{})
	h.omp.setPrompts(devicePrompt())
	flow := h.mustStart("omp", "anthropic")
	id := flow.str("id")
	h.cancelFlow(id)

	if got := h.getFlow(id); got.status != http.StatusOK || got.str("state") != "cancelled" {
		t.Fatalf("terminal flow right after ending = %d %s", got.status, got.raw)
	}
	eventually(t, 3*time.Second, "terminal flow to be pruned", func() bool {
		return h.getFlow(id).status == http.StatusNotFound
	})
}

func TestPendingFlowsAreNeverPruned(t *testing.T) {
	shorten(t, func() { terminalRetention = 10 * time.Millisecond })
	h := newHarness(t, harnessOpts{})
	h.omp.setPrompts(devicePrompt())
	id := h.mustStart("omp", "anthropic").str("id")
	time.Sleep(60 * time.Millisecond)
	if got := h.getFlow(id); got.status != http.StatusOK || got.str("state") != "pending" {
		t.Fatalf("pending flow = %d %s", got.status, got.raw)
	}
}

func TestFlowOutcomeFollowsChildExit(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	h.omp.setPrompts(devicePrompt())

	ok := h.mustStart("omp", "anthropic")
	h.omp.login(0).finish(nil)
	eventually(t, 3*time.Second, "success", func() bool { return h.getFlow(ok.str("id")).str("state") == "succeeded" })
	if got := h.getFlow(ok.str("id")); got.str("error") != "" {
		t.Fatalf("succeeded flow carries an error: %s", got.raw)
	}

	bad := h.mustStart("omp", "openai")
	h.omp.login(1).finish(errors.New("provider said no"))
	eventually(t, 3*time.Second, "failure", func() bool { return h.getFlow(bad.str("id")).str("state") == "failed" })
	if got := h.getFlow(bad.str("id")); got.str("error") != "provider said no" {
		t.Fatalf("failed flow error = %q", got.str("error"))
	}

	agy := h.mustStart("agy", "")
	h.agy.login(0).finish(errors.New("couldn't log in: token exchange failed"))
	eventually(t, 3*time.Second, "agy failure", func() bool { return h.getFlow(agy.str("id")).str("state") == "failed" })
	if got := h.getFlow(agy.str("id")); got.str("error") != "couldn't log in: token exchange failed" {
		t.Fatalf("agy error = %q", got.str("error"))
	}
}

func TestFlowEndingBeforeAnyPromptIsReportedAsTerminal(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	h.omp.onStart = func(l *fakeOmpLogin) { l.finish(errors.New("provider rejected the login")) }

	resp := h.startFlow("omp", "anthropic")
	if resp.status != http.StatusCreated || resp.str("state") != "failed" || resp.str("error") != "provider rejected the login" {
		t.Fatalf("promptless failure = %d %s", resp.status, resp.raw)
	}
	if _, has := resp.json["kind"]; has {
		t.Fatalf("a flow that never prompted must not claim a kind: %s", resp.raw)
	}

	h.omp.onStart = func(l *fakeOmpLogin) { l.finish(nil) }
	resp = h.startFlow("omp", "openai")
	if resp.status != http.StatusCreated || resp.str("state") != "succeeded" {
		t.Fatalf("promptless success = %d %s", resp.status, resp.raw)
	}
}

func TestFirstPromptTimeoutCancelsTheChild(t *testing.T) {
	shorten(t, func() { firstPromptTimeout = 150 * time.Millisecond })
	h := newHarness(t, harnessOpts{})

	resp := h.startFlow("omp", "anthropic")
	if resp.status != http.StatusGatewayTimeout || resp.str("error") != "timeout" {
		t.Fatalf("silent child = %d %s", resp.status, resp.raw)
	}
	login := h.omp.login(0)
	if !login.exited() || login.cancelCount() < 1 {
		t.Fatal("the silent child was not cancelled")
	}
	if ids := flowIDs(h.call(http.MethodGet, "/v1/auth/status", nil)); len(ids) != 0 {
		t.Fatalf("timed-out flow still active: %v", ids)
	}
	h.omp.setPrompts(devicePrompt())
	if got := h.startFlow("omp", "anthropic"); got.status != http.StatusCreated {
		t.Fatalf("retry after timeout = %d %s", got.status, got.raw)
	}
}

func TestChildStartFailureLeavesNoFlowAndFreesTheLock(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	h.agy.startErr = errors.New("couldn't log in: no browser")

	resp := h.startFlow("agy", "")
	if resp.status != http.StatusBadGateway || resp.str("error") != "login_failed" {
		t.Fatalf("agy start failure = %d %s", resp.status, resp.raw)
	}
	if ids := flowIDs(h.call(http.MethodGet, "/v1/auth/status", nil)); len(ids) != 0 {
		t.Fatalf("failed start left flows: %v", ids)
	}

	h.omp.startErr = errors.New("spawn omp: not found")
	if got := h.startFlow("omp", "anthropic"); got.status != http.StatusBadGateway || got.str("error") != "login_failed" {
		t.Fatalf("omp start failure = %d %s", got.status, got.raw)
	}

	h.agy.mu.Lock()
	h.agy.startErr = nil
	h.agy.mu.Unlock()
	if got := h.startFlow("agy", ""); got.status != http.StatusCreated {
		t.Fatalf("agy retry = %d %s", got.status, got.raw)
	}
}

func TestDeleteCancelsFlowAndChild(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	h.omp.setPrompts(devicePrompt())
	id := h.mustStart("omp", "anthropic").str("id")

	resp := h.cancelFlow(id)
	if resp.status != http.StatusOK || resp.str("state") != "cancelled" {
		t.Fatalf("DELETE = %d %s", resp.status, resp.raw)
	}
	login := h.omp.login(0)
	if !login.exited() || login.cancelCount() < 1 {
		t.Fatal("DELETE did not kill the child")
	}
	if got := h.getFlow(id); got.str("state") != "cancelled" {
		t.Fatalf("GET after DELETE = %s", got.raw)
	}
	if again := h.cancelFlow(id); again.status != http.StatusOK || again.str("state") != "cancelled" {
		t.Fatalf("repeat DELETE = %d %s", again.status, again.raw)
	}
	missing := h.cancelFlow("0123456789abcdef0123456789abcdef")
	if missing.status != http.StatusNotFound || missing.str("error") != "unknown_flow" {
		t.Fatalf("DELETE unknown = %d %s", missing.status, missing.raw)
	}
}

func TestDeleteDoesNotOverwriteAnOutcome(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	h.omp.setPrompts(devicePrompt())
	id := h.mustStart("omp", "anthropic").str("id")
	h.omp.login(0).finish(nil)
	eventually(t, 3*time.Second, "success", func() bool { return h.getFlow(id).str("state") == "succeeded" })
	if resp := h.cancelFlow(id); resp.status != http.StatusOK || resp.str("state") != "succeeded" {
		t.Fatalf("DELETE of a finished flow = %d %s", resp.status, resp.raw)
	}
}

func TestCloseKillsPendingFlowsAndReleasesTheLock(t *testing.T) {
	dir := t.TempDir()
	h := newHarness(t, harnessOpts{dir: dir})
	h.omp.setPrompts(devicePrompt())
	h.mustStart("omp", "anthropic")
	h.mustStart("agy", "")

	h.bridge.Close()
	omp, agy := h.omp.login(0), h.agy.login(0)
	for name, child := range map[string]*fakeChild{"omp": omp.fakeChild, "agy": agy.fakeChild} {
		if !child.exited() || child.cancelCount() < 1 {
			t.Fatalf("%s child survived Close", name)
		}
	}
	h.bridge.Close()

	if got := h.startFlow("omp", "openai"); got.status != http.StatusServiceUnavailable {
		t.Fatalf("flow start after Close = %d %s", got.status, got.raw)
	}

	other := newHarness(t, harnessOpts{dir: dir})
	if got := other.importKey("zai", "k"); got.status != http.StatusNoContent {
		t.Fatalf("a second bridge could not take the lock after Close: %d %s", got.status, got.raw)
	}
}

func TestStartFlowRequestValidation(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	h.omp.setPrompts(devicePrompt())
	cases := []struct {
		name string
		body string
		want int
		code string
	}{
		{"unknown runtime", `{"runtime":"codex","provider":"x"}`, http.StatusBadRequest, "invalid_request"},
		{"missing runtime", `{"provider":"x"}`, http.StatusBadRequest, "invalid_request"},
		{"omp without provider", `{"runtime":"omp"}`, http.StatusBadRequest, "invalid_request"},
		{"agy foreign provider", `{"runtime":"agy","provider":"anthropic"}`, http.StatusBadRequest, "invalid_request"},
		{"unknown field", `{"runtime":"omp","provider":"x","extra":1}`, http.StatusBadRequest, "invalid_request"},
		{"two values", `{"runtime":"omp","provider":"x"}{"runtime":"omp"}`, http.StatusBadRequest, "invalid_request"},
		{"empty body", ``, http.StatusBadRequest, "invalid_request"},
		{"not json", `runtime=omp`, http.StatusBadRequest, "invalid_request"},
		{"control character in provider", `{"runtime":"omp","provider":"a\nb"}`, http.StatusBadRequest, "invalid_request"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := h.request(http.MethodPost, "/v1/auth/flows", tc.body, true)
			if resp.status != tc.want || resp.str("error") != tc.code {
				t.Fatalf("= %d %s, want %d %s", resp.status, resp.raw, tc.want, tc.code)
			}
		})
	}
	if h.omp.loginCount() != 0 {
		t.Fatalf("invalid requests started %d children", h.omp.loginCount())
	}
}

func TestLaterPromptsReplaceTheFlowKind(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	h.omp.setPrompts(riskPrompt("ack1"))
	id := h.mustStart("omp", "qwen-portal").str("id")
	if got := h.getFlow(id); got.str("kind") != "risk_ack" {
		t.Fatalf("first kind = %s", got.raw)
	}
	h.omp.login(0).prompts <- ompOpenURL{URL: "https://device.example.com/verify", Instructions: "Enter code: WXYZ-9999"}
	eventually(t, 3*time.Second, "kind to change", func() bool { return h.getFlow(id).str("kind") == "device_code" })
	got := h.getFlow(id)
	if got.str("userCode") != "WXYZ-9999" || got.str("verificationUri") != "https://device.example.com/verify" {
		t.Fatalf("device flow = %s", got.raw)
	}
}

func TestCloseAbortsAFlowStartWaitingForTheLock(t *testing.T) {
	shorten(t, func() {
		lockDeadline = 30 * time.Second
		lockPoll = 10 * time.Millisecond
	})
	dir := t.TempDir()
	a := newHarness(t, harnessOpts{dir: dir})
	a.omp.setPrompts(devicePrompt())
	a.mustStart("omp", "anthropic")
	b := newHarness(t, harnessOpts{dir: dir})

	done := make(chan response, 1)
	go func() {
		done <- b.request(http.MethodPost, "/v1/auth/flows", `{"runtime":"omp","provider":"openai"}`, true)
	}()
	eventually(t, 3*time.Second, "B's flow to be registered", func() bool {
		b.bridge.flows.mu.Lock()
		defer b.bridge.flows.mu.Unlock()
		return len(b.bridge.flows.flows) == 1
	})
	b.bridge.Close()
	select {
	case resp := <-done:
		if resp.status != http.StatusServiceUnavailable || resp.str("error") != "shutting_down" {
			t.Fatalf("start interrupted by Close = %d %s", resp.status, resp.raw)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not abort the flow start blocked on the lock")
	}
	if b.omp.loginCount() != 0 {
		t.Fatal("a child was started without the lock")
	}
}
