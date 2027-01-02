package authbridge

import (
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func TestAPIKeyImportNeverLeaksTheKey(t *testing.T) {
	logs := captureLogs(t)
	h := newHarness(t, harnessOpts{})
	const key = "sk-live-SUPER-secret-key-0123456789"

	if got := h.importKey("openai", key); got.status != http.StatusNoContent || got.raw != "" {
		t.Fatalf("import = %d %q", got.status, got.raw)
	}
	if imports := h.omp.importList(); !reflect.DeepEqual(imports, [][2]string{{"openai", key}}) {
		t.Fatalf("driver imports = %v", imports)
	}

	h.omp.importErr = func(k string) error { return errors.New("omp exited 1: bad credential " + k + " (again: " + k + ")") }
	got := h.importKey("openai", key)
	if got.status != http.StatusBadGateway || got.str("error") != "import_failed" {
		t.Fatalf("failing import = %d %s", got.status, got.raw)
	}
	if strings.Contains(got.raw, key) {
		t.Fatalf("error response leaks the key: %s", got.raw)
	}
	if !strings.Contains(got.raw, "[redacted]") {
		t.Fatalf("error response does not show redaction: %s", got.raw)
	}

	h.omp.importErr = func(k string) error { return errors.New(`stdin: {"key":"` + k + `"}`) }
	if again := h.importKey("openai", key); strings.Contains(again.raw, key) {
		t.Fatalf("error response leaks the key: %s", again.raw)
	}

	if out := logs.String(); strings.Contains(out, key) {
		t.Fatalf("slog output leaks the key:\n%s", out)
	}
	if out := logs.String(); !strings.Contains(out, "openai") {
		t.Fatalf("expected the import to be logged without the key:\n%s", out)
	}
}

func TestAPIKeyImportOfAnAliasIsRefusedWithoutTheKey(t *testing.T) {
	logs := captureLogs(t)
	h := newHarness(t, harnessOpts{})
	const key = "sk-live-ALIAS-secret-0123456789"
	h.omp.importErr = func(string) error { return fmt.Errorf("verify: %w", errProviderNotStored) }

	got := h.importKey("zai-coding-plan", key)
	want := `omp stored no usable credential under "zai-coding-plan": it is an alias or unknown provider id; an unusable row may remain in agent.db`
	if got.status != http.StatusUnprocessableEntity || got.str("error") != "provider_not_stored" || got.str("message") != want {
		t.Fatalf("alias import = %d %s", got.status, got.raw)
	}
	if strings.Contains(got.raw, key) || strings.Contains(logs.String(), key) {
		t.Fatalf("the key leaked: response %s, logs %s", got.raw, logs.String())
	}
	if imports := h.omp.importList(); len(imports) != 1 {
		t.Fatalf("driver imports = %v", imports)
	}
}

func TestAPIKeyImportValidation(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	for name, body := range map[string]string{
		"missing key":      `{"provider":"openai"}`,
		"empty key":        `{"provider":"openai","apiKey":""}`,
		"missing provider": `{"apiKey":"k"}`,
		"newline provider": `{"provider":"a\nb","apiKey":"k"}`,
		"unknown field":    `{"provider":"openai","apiKey":"k","extra":1}`,
		"array":            `[]`,
	} {
		resp := h.request(http.MethodPost, "/v1/auth/omp/api-key", body)
		if resp.status != http.StatusBadRequest || resp.str("error") != "invalid_request" {
			t.Fatalf("%s = %d %s", name, resp.status, resp.raw)
		}
	}
	if imports := h.omp.importList(); len(imports) != 0 {
		t.Fatalf("invalid requests reached the driver: %v", imports)
	}
}

func TestBodyLimitAndStrictDecoding(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	huge := `{"provider":"openai","apiKey":"` + strings.Repeat("k", 70<<10) + `"}`
	resp := h.request(http.MethodPost, "/v1/auth/omp/api-key", huge)
	if resp.status != http.StatusBadRequest || resp.str("error") != "invalid_request" {
		t.Fatalf("oversized body = %d %.200s", resp.status, resp.raw)
	}
	if strings.Contains(resp.raw, "kkkk") {
		t.Fatalf("error echoes the body: %.200s", resp.raw)
	}
	atLimit := `{"provider":"openai","apiKey":"` + strings.Repeat("k", 60<<10) + `"}`
	if got := h.request(http.MethodPost, "/v1/auth/omp/api-key", atLimit); got.status != http.StatusNoContent {
		t.Fatalf("a 60 KiB body = %d %.200s", got.status, got.raw)
	}
	padded := `{"runtime":"omp","provider":"x"}` + strings.Repeat(" ", 70<<10) + `{}`
	if got := h.request(http.MethodPost, "/v1/auth/flows", padded); got.status != http.StatusBadRequest {
		t.Fatalf("trailing junk past the limit = %d %.200s", got.status, got.raw)
	}
	for _, path := range []string{"/v1/auth/flows", "/v1/auth/omp/logout"} {
		resp := h.request(http.MethodPost, path, `{"runtime":"omp","provider":"x","bogus":true}`)
		if resp.status != http.StatusBadRequest {
			t.Fatalf("%s with an unknown field = %d %s", path, resp.status, resp.raw)
		}
	}
}

func TestErrorBodyShape(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	for name, resp := range map[string]response{
		"unknown flow":    h.getFlow("0123456789abcdef0123456789abcdef"),
		"invalid request": h.request(http.MethodPost, "/v1/auth/flows", `{`),
	} {
		if len(resp.json) != 2 || resp.str("error") == "" || resp.str("message") == "" {
			t.Fatalf("%s error body = %s, want exactly {error, message}", name, resp.raw)
		}
		if resp.header.Get("Content-Type") != "application/json" {
			t.Fatalf("%s content type = %q", name, resp.header.Get("Content-Type"))
		}
	}
}

func TestDisabledRuntimesAnswer404(t *testing.T) {
	h := newHarness(t, harnessOpts{noOMP: true, noAgy: true})
	status := h.call(http.MethodGet, "/v1/auth/status", nil)
	if status.status != http.StatusOK {
		t.Fatalf("status = %d %s", status.status, status.raw)
	}
	for _, key := range []string{"omp", "agy"} {
		v, present := status.json[key]
		if !present || v != nil {
			t.Fatalf("status %q = %v (present=%v), want null", key, v, present)
		}
	}
	if flows, ok := status.json["flows"].([]any); !ok || len(flows) != 0 {
		t.Fatalf("flows = %v, want an empty array", status.json["flows"])
	}

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/v1/auth/flows", `{"runtime":"omp","provider":"x"}`},
		{http.MethodPost, "/v1/auth/flows", `{"runtime":"agy"}`},
		{http.MethodPost, "/v1/auth/omp/api-key", `{"provider":"openai","apiKey":"k"}`},
		{http.MethodPost, "/v1/auth/omp/logout", `{"provider":"openai","credentialId":1}`},
		{http.MethodPost, "/v1/auth/agy/logout", ``},
	} {
		resp := h.request(tc.method, tc.path, tc.body)
		if resp.status != http.StatusNotFound || resp.str("error") != "runtime_disabled" {
			t.Fatalf("%s %s = %d %s", tc.method, tc.path, resp.status, resp.raw)
		}
	}

	only := newHarness(t, harnessOpts{noAgy: true})
	got := only.call(http.MethodGet, "/v1/auth/status", nil)
	if v, present := got.json["agy"]; !present || v != nil {
		t.Fatalf("agy = %v, want null", v)
	}
	v, ok := got.json["omp"].(map[string]any)
	if !ok {
		t.Fatalf("omp = %v, want an object", got.json["omp"])
	}
	for _, key := range []string{"providers", "accounts"} {
		if list, isList := v[key].([]any); !isList || len(list) != 0 {
			t.Fatalf("omp.%s = %v, want an empty array", key, v[key])
		}
	}
}

func TestStatusReportsDriverErrors(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	h.omp.statusErr = errors.New("omp exited 1")
	if got := h.call(http.MethodGet, "/v1/auth/status", nil); got.status != http.StatusBadGateway || got.str("error") != "runtime_error" {
		t.Fatalf("omp failure = %d %s", got.status, got.raw)
	}
	h.omp.statusErr = nil
	h.agy.statusErr = errors.New("token file is garbled")
	if got := h.call(http.MethodGet, "/v1/auth/status", nil); got.status != http.StatusBadGateway || got.str("error") != "runtime_error" {
		t.Fatalf("agy failure = %d %s", got.status, got.raw)
	}
}

func TestLogoutConflictsWithPendingFlowsAndLiveSessions(t *testing.T) {
	var active atomic.Bool
	var agyLogouts atomic.Int32
	h := newHarness(t, harnessOpts{
		hasActive:   func(rt Runtime) bool { return rt == RuntimeAgy && active.Load() },
		onAgyLogout: func() { agyLogouts.Add(1) },
	})
	omp := func() response {
		return h.call(http.MethodPost, "/v1/auth/omp/logout", map[string]any{"provider": "anthropic", "credentialId": 4})
	}
	agy := func() response { return h.request(http.MethodPost, "/v1/auth/agy/logout", ``) }

	h.omp.setPrompts(devicePrompt())
	flow := h.mustStart("omp", "openai")
	if got := omp(); got.status != http.StatusConflict || got.str("error") != "conflict" {
		t.Fatalf("omp logout with a pending omp flow = %d %s", got.status, got.raw)
	}
	if len(h.omp.logoutList()) != 0 {
		t.Fatal("logout ran despite the pending flow")
	}
	if got := agy(); got.status != http.StatusNoContent {
		t.Fatalf("agy logout while only an omp flow is pending = %d %s", got.status, got.raw)
	}
	h.cancelFlow(flow.str("id"))

	if got := omp(); got.status != http.StatusNoContent {
		t.Fatalf("omp logout = %d %s", got.status, got.raw)
	}
	if got := h.omp.logoutList(); !reflect.DeepEqual(got, []fakeLogout{{provider: "anthropic", credentialID: 4}}) {
		t.Fatalf("omp logouts = %v", got)
	}

	agyFlow := h.mustStart("agy", "")
	if got := agy(); got.status != http.StatusConflict || got.str("error") != "conflict" {
		t.Fatalf("agy logout with a pending agy flow = %d %s", got.status, got.raw)
	}
	h.cancelFlow(agyFlow.str("id"))

	before := h.agy.logoutCount()
	active.Store(true)
	if got := agy(); got.status != http.StatusConflict || got.str("error") != "conflict" {
		t.Fatalf("agy logout with live sessions = %d %s", got.status, got.raw)
	}
	if h.agy.logoutCount() != before {
		t.Fatal("agy logout ran despite live sessions")
	}
	if got := omp(); got.status != http.StatusNoContent {
		t.Fatalf("live agy sessions blocked an omp logout: %d %s", got.status, got.raw)
	}
	active.Store(false)

	calls := agyLogouts.Load()
	if got := agy(); got.status != http.StatusNoContent {
		t.Fatalf("agy logout = %d %s", got.status, got.raw)
	}
	if agyLogouts.Load() != calls+1 {
		t.Fatalf("OnAgyLogout called %d times for one logout", agyLogouts.Load()-calls)
	}
	if got := h.request(http.MethodPost, "/v1/auth/agy/logout", `{}`); got.status != http.StatusNoContent {
		t.Fatalf("agy logout with {} = %d %s", got.status, got.raw)
	}
}

func TestOMPLiveSessionsBlockOMPLogout(t *testing.T) {
	h := newHarness(t, harnessOpts{hasActive: func(rt Runtime) bool { return rt == RuntimeOMP }})
	got := h.call(http.MethodPost, "/v1/auth/omp/logout", map[string]any{"provider": "anthropic", "credentialId": 1})
	if got.status != http.StatusConflict || got.str("error") != "conflict" {
		t.Fatalf("omp logout with live sessions = %d %s", got.status, got.raw)
	}
	if len(h.omp.logoutList()) != 0 {
		t.Fatal("logout ran despite live sessions")
	}
}

func TestLogoutFailuresAreReportedAndAgyCallbackStillRuns(t *testing.T) {
	var agyLogouts atomic.Int32
	h := newHarness(t, harnessOpts{onAgyLogout: func() { agyLogouts.Add(1) }})
	h.omp.logoutErr = errors.New("Credential 9 is not stored for anthropic")
	got := h.call(http.MethodPost, "/v1/auth/omp/logout", map[string]any{"provider": "anthropic", "credentialId": 9})
	if got.status != http.StatusBadGateway || got.str("error") != "logout_failed" || !strings.Contains(got.str("message"), "Credential 9 is not stored") {
		t.Fatalf("omp logout failure = %d %s", got.status, got.raw)
	}
	h.agy.logoutErr = errors.New("remove token: permission denied")
	if got := h.request(http.MethodPost, "/v1/auth/agy/logout", ``); got.status != http.StatusBadGateway || got.str("error") != "logout_failed" {
		t.Fatalf("agy logout failure = %d %s", got.status, got.raw)
	}
	if agyLogouts.Load() != 1 {
		t.Fatalf("OnAgyLogout calls after a partial agy logout = %d, want 1", agyLogouts.Load())
	}
}

func TestOMPLogoutRequestValidation(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	for name, body := range map[string]string{
		"string id":      `{"provider":"anthropic","credentialId":"1"}`,
		"fractional id":  `{"provider":"anthropic","credentialId":1.5}`,
		"negative id":    `{"provider":"anthropic","credentialId":-1}`,
		"missing id":     `{"provider":"anthropic"}`,
		"missing prov":   `{"credentialId":1}`,
		"unknown field":  `{"provider":"anthropic","credentialId":1,"x":1}`,
		"empty body":     ``,
		"zero is a real": `{"provider":"anthropic","credentialId":0}`,
	} {
		resp := h.request(http.MethodPost, "/v1/auth/omp/logout", body)
		want := http.StatusBadRequest
		if name == "zero is a real" {
			want = http.StatusNoContent
		}
		if resp.status != want {
			t.Fatalf("%s = %d %s, want %d", name, resp.status, resp.raw, want)
		}
	}
	if got := h.omp.logoutList(); !reflect.DeepEqual(got, []fakeLogout{{provider: "anthropic", credentialID: 0}}) {
		t.Fatalf("driver logouts = %v", got)
	}
}

func TestAgyLogoutRejectsBodiesThatAreNotObjects(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	for _, body := range []string{`{"x":1}`, `[]`, `"x"`, `{}{}`} {
		if got := h.request(http.MethodPost, "/v1/auth/agy/logout", body); got.status != http.StatusBadRequest {
			t.Fatalf("body %q = %d %s", body, got.status, got.raw)
		}
	}
	if h.agy.logoutCount() != 0 {
		t.Fatal("a malformed body triggered a logout")
	}
}
