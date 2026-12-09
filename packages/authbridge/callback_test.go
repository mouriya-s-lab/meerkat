package authbridge

import (
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

func (h *harness) startLoopback(port, state, redirectHost, path string) string {
	h.t.Helper()
	authURL := loopbackAuthURL(port, state, redirectHost, path)
	h.omp.setPrompts(ompOpenURL{URL: authURL})
	resp := h.mustStart("omp", "openai-codex")
	if resp.str("kind") != "oauth_loopback" || resp.str("authUrl") != authURL {
		h.t.Fatalf("loopback flow = %s", resp.raw)
	}
	return resp.str("id")
}

func (h *harness) callback(id, callbackURL string) response {
	h.t.Helper()
	return h.call(http.MethodPost, "/v1/auth/flows/"+id+"/callback", map[string]string{"callbackUrl": callbackURL})
}

func TestCallbackIsBuiltOnlyFromTheCapturedRedirect(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	recv := newLoopbackReceiver(t)
	id := h.startLoopback(recv.port, "S1", "127.0.0.1", "/auth/callback")

	callers := []string{
		"https://evil.example.net:9999/steal/path?code=abc%20def&state=S1&extra=x#frag",
		"http://127.0.0.1:1/zzz?code=abc%20def&state=S1&extra=x",
		"http://user:pw@169.254.169.254/latest/meta-data?code=abc%20def&state=S1&extra=x",
		"/relative/only?code=abc%20def&state=S1&extra=x",
		"?code=abc%20def&state=S1&extra=x",
	}
	want := "GET /auth/callback?code=abc+def&extra=x&state=S1"
	for i, caller := range callers {
		resp := h.callback(id, caller)
		if resp.status != http.StatusAccepted || resp.str("id") != id {
			t.Fatalf("callback %q = %d %s", caller, resp.status, resp.raw)
		}
		reqs := recv.requests()
		if len(reqs) != i+1 || reqs[i] != want {
			t.Fatalf("after callback %q the receiver saw %v, want the %d-th request to be %q", caller, reqs, i+1, want)
		}
	}
}

func TestCallbackTargetsLoopbackForLocalhostRedirects(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	recv := newLoopbackReceiver(t)
	id := h.startLoopback(recv.port, "S1", "localhost", "/cb")
	if resp := h.callback(id, "https://x.example/?code=c1&state=S1"); resp.status != http.StatusAccepted {
		t.Fatalf("callback = %d %s", resp.status, resp.raw)
	}
	if reqs := recv.requests(); !reflect.DeepEqual(reqs, []string{"GET /cb?code=c1&state=S1"}) {
		t.Fatalf("receiver saw %v", reqs)
	}
}

func TestCallbackDoesNotFollowRedirects(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	trap := newLoopbackReceiver(t)
	recv := newLoopbackReceiver(t)
	recv.mu.Lock()
	recv.code = http.StatusFound
	recv.loc = trap.srv.URL + "/stolen"
	recv.mu.Unlock()
	id := h.startLoopback(recv.port, "S1", "127.0.0.1", "/cb")

	resp := h.callback(id, "https://x.example/?code=c1&state=S1")
	if resp.status != http.StatusAccepted {
		t.Fatalf("callback = %d %s", resp.status, resp.raw)
	}
	if got := trap.requests(); len(got) != 0 {
		t.Fatalf("the 302 was followed: %v", got)
	}
	if got := recv.requests(); len(got) != 1 {
		t.Fatalf("receiver saw %v, want exactly one request", got)
	}
}

func TestCallbackStateMismatchForwardsNothing(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	recv := newLoopbackReceiver(t)
	id := h.startLoopback(recv.port, "S1", "127.0.0.1", "/cb")

	for _, caller := range []string{
		"https://x.example/?code=c1&state=WRONG",
		"https://x.example/?code=c1&state=S1x",
		"https://x.example/?code=c1&state=",
		"https://x.example/?code=c1",
		"https://x.example/?code=c1&state=S1&state=S1",
		"https://x.example/?code=c1&State=S1",
		"https://x.example/?state=WRONG",
		"https://x.example/?error=access_denied&state=WRONG",
	} {
		resp := h.callback(id, caller)
		if resp.status != http.StatusBadRequest || resp.str("error") != "state_mismatch" {
			t.Fatalf("callback %q = %d %s, want 400 state_mismatch", caller, resp.status, resp.raw)
		}
	}
	if got := recv.requests(); len(got) != 0 {
		t.Fatalf("a rejected callback reached the listener: %v", got)
	}
}

func TestCallbackForwardsOAuthErrorSoTheChildFailsCleanly(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	recv := newLoopbackReceiver(t)
	id := h.startLoopback(recv.port, "S1", "127.0.0.1", "/cb")

	resp := h.callback(id, "https://x.example/?error=access_denied&state=S1")
	if resp.status != http.StatusAccepted {
		t.Fatalf("callback = %d %s", resp.status, resp.raw)
	}
	if reqs := recv.requests(); !reflect.DeepEqual(reqs, []string{"GET /cb?error=access_denied&state=S1"}) {
		t.Fatalf("receiver saw %v", reqs)
	}
}

func TestCallbackRejectsMalformedQueries(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	recv := newLoopbackReceiver(t)
	id := h.startLoopback(recv.port, "S1", "127.0.0.1", "/cb")

	cases := map[string]string{
		"neither code nor error": "https://x.example/?state=S1",
		"control char in value":  "https://x.example/?code=a%0D%0Ab&state=S1",
		"control char in key":    "https://x.example/?c%0Ad=1&code=x&state=S1",
		"nul in value":           "https://x.example/?code=a%00b&state=S1",
		"del in value":           "https://x.example/?code=a%7Fb&state=S1",
		"bad escape":             "https://x.example/?code=%zz&state=S1",
		"oversized query":        "https://x.example/?code=" + strings.Repeat("a", 9000) + "&state=S1",
		"empty":                  "",
		"unparseable":            "http://[::1",
	}
	for name, caller := range cases {
		resp := h.callback(id, caller)
		if resp.status != http.StatusBadRequest {
			t.Fatalf("%s: callback = %d %s, want 400", name, resp.status, resp.raw)
		}
	}
	if got := recv.requests(); len(got) != 0 {
		t.Fatalf("rejected callbacks reached the listener: %v", got)
	}

	raw := h.request(http.MethodPost, "/v1/auth/flows/"+id+"/callback", `{"callbackUrl":"https://x.example/?code=1&state=S1","extra":true}`, true)
	if raw.status != http.StatusBadRequest {
		t.Fatalf("unknown field = %d %s", raw.status, raw.raw)
	}
}

func TestCallbackListenerFailureDoesNotEchoTheCode(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	recv := newLoopbackReceiver(t)
	id := h.startLoopback(recv.port, "S1", "127.0.0.1", "/cb")
	recv.srv.Close()

	resp := h.callback(id, "https://x.example/?code=sup3rs3cretcode&state=S1")
	if resp.status != http.StatusBadGateway || resp.str("error") != "callback_failed" {
		t.Fatalf("callback to a dead listener = %d %s", resp.status, resp.raw)
	}
	if strings.Contains(resp.raw, "sup3rs3cretcode") || strings.Contains(resp.raw, "127.0.0.1") {
		t.Fatalf("error response leaks the callback target: %s", resp.raw)
	}
}

func TestCallbackRequiresPendingFlowOfTheRightKind(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	h.omp.setPrompts(devicePrompt())
	device := h.mustStart("omp", "qwen-portal").str("id")
	if resp := h.callback(device, "https://x.example/?code=c&state=s"); resp.status != http.StatusConflict || resp.str("error") != "wrong_flow_kind" {
		t.Fatalf("callback on a device flow = %d %s", resp.status, resp.raw)
	}

	recv := newLoopbackReceiver(t)
	loop := h.startLoopback(recv.port, "S1", "127.0.0.1", "/cb")
	h.cancelFlow(loop)
	if resp := h.callback(loop, "https://x.example/?code=c&state=S1"); resp.status != http.StatusConflict || resp.str("error") != "flow_not_pending" {
		t.Fatalf("callback on a cancelled flow = %d %s", resp.status, resp.raw)
	}
	if got := recv.requests(); len(got) != 0 {
		t.Fatalf("callback on a cancelled flow reached the listener: %v", got)
	}
	if resp := h.callback("ffffffffffffffffffffffffffffffff", "https://x.example/?code=c&state=S1"); resp.status != http.StatusNotFound || resp.str("error") != "unknown_flow" {
		t.Fatalf("callback on an unknown flow = %d %s", resp.status, resp.raw)
	}
}

func TestLoopbackFlowJSONHidesCapturedInternals(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	recv := newLoopbackReceiver(t)
	id := h.startLoopback(recv.port, "S1", "127.0.0.1", "/auth/callback")
	resp := h.getFlow(id)
	for key := range resp.json {
		switch key {
		case "id", "runtime", "provider", "state", "kind", "authUrl", "createdAt", "expiresAt":
		default:
			t.Fatalf("oauth_loopback flow exposes %q: %s", key, resp.raw)
		}
	}
	if strings.Contains(resp.raw, `"port"`) || strings.Contains(resp.raw, `"path"`) {
		t.Fatalf("flow exposes redirect internals: %s", resp.raw)
	}
}

func agyAuthState(h *harness) string { return h.agy.login(0).State() }

func TestAgyCallbackSubmitsTheSanitizedCode(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	flow := h.mustStart("agy", "")
	id := flow.str("id")
	if flow.str("kind") != "manual_code" || flow.str("prompt") == "" || !strings.HasPrefix(flow.str("authUrl"), "https://accounts.google.com/o/oauth2/") {
		t.Fatalf("agy flow = %s", flow.raw)
	}
	state := agyAuthState(h)
	login := h.agy.login(0)

	resp := h.callback(id, "https://antigravity.google/oauth-callback?code=4%2F0AbC&state="+state)
	if resp.status != http.StatusAccepted {
		t.Fatalf("callback = %d %s", resp.status, resp.raw)
	}
	resp = h.callback(id, "https://antigravity.google/oauth-callback?code=%20%20padded%20&state="+state)
	if resp.status != http.StatusAccepted {
		t.Fatalf("padded callback = %d %s", resp.status, resp.raw)
	}
	if got := login.codes(); !reflect.DeepEqual(got, []string{"4/0AbC", "padded"}) {
		t.Fatalf("submitted codes = %q", got)
	}
}

func TestAgyCallbackRejectsBadStateAndControlCharacters(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	id := h.mustStart("agy", "").str("id")
	state := agyAuthState(h)
	login := h.agy.login(0)

	for name, caller := range map[string]string{
		"wrong state":   "https://antigravity.google/oauth-callback?code=abc&state=nope",
		"missing state": "https://antigravity.google/oauth-callback?code=abc",
		"CRLF code":     "https://antigravity.google/oauth-callback?code=abc%0D%0Ainjected&state=" + state,
		"LF code":       "https://antigravity.google/oauth-callback?code=abc%0Ainjected&state=" + state,
		"no code":       "https://antigravity.google/oauth-callback?state=" + state,
	} {
		resp := h.callback(id, caller)
		if resp.status != http.StatusBadRequest {
			t.Fatalf("%s = %d %s, want 400", name, resp.status, resp.raw)
		}
	}
	if got := login.codes(); len(got) != 0 {
		t.Fatalf("rejected callbacks submitted %q", got)
	}
}

func TestAgyInputAcceptsCodesAndURLs(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	id := h.mustStart("agy", "").str("id")
	state := agyAuthState(h)
	login := h.agy.login(0)
	input := func(value string) response {
		return h.call(http.MethodPost, "/v1/auth/flows/"+id+"/input", map[string]string{"value": value})
	}

	for _, value := range []string{"  4/0Plain  ", "https://antigravity.google/oauth-callback?code=4%2F0FromURL&state=" + state} {
		if resp := input(value); resp.status != http.StatusAccepted {
			t.Fatalf("input %q = %d %s", value, resp.status, resp.raw)
		}
	}
	if got := login.codes(); !reflect.DeepEqual(got, []string{"4/0Plain", "4/0FromURL"}) {
		t.Fatalf("submitted codes = %q", got)
	}

	before := len(login.codes())
	for name, value := range map[string]string{
		"url with foreign state": "https://antigravity.google/oauth-callback?code=abc&state=nope",
		"url without state":      "https://antigravity.google/oauth-callback?code=abc",
		"empty":                  "   ",
		"newline":                "abc\ndef",
		"carriage return":        "abc\rdef",
		"too long":               strings.Repeat("a", 4097),
	} {
		if resp := input(value); resp.status != http.StatusBadRequest {
			t.Fatalf("%s = %d %s, want 400", name, resp.status, resp.raw)
		}
	}
	if got := len(login.codes()); got != before {
		t.Fatalf("rejected inputs submitted %d extra codes", got-before)
	}
}

func TestAgyInputAfterTheChildExited(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	id := h.mustStart("agy", "").str("id")
	h.agy.login(0).finish(nil)
	eventually(t, 3*time.Second, "success", func() bool { return h.getFlow(id).str("state") == "succeeded" })
	resp := h.call(http.MethodPost, "/v1/auth/flows/"+id+"/input", map[string]string{"value": "abc"})
	if resp.status != http.StatusConflict || resp.str("error") != "flow_not_pending" {
		t.Fatalf("input after exit = %d %s", resp.status, resp.raw)
	}
}

func TestAgySubmitFailureIsReported(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	id := h.mustStart("agy", "").str("id")
	login := h.agy.login(0)
	login.mu.Lock()
	login.submitErr = fmt.Errorf("stdin already used")
	login.mu.Unlock()
	resp := h.call(http.MethodPost, "/v1/auth/flows/"+id+"/input", map[string]string{"value": "abc"})
	if resp.status != http.StatusConflict {
		t.Fatalf("input = %d %s", resp.status, resp.raw)
	}
}

func TestAgyOAuthErrorFailsTheFlowAndKillsTheChild(t *testing.T) {
	for name, deliver := range map[string]func(h *harness, id, landing string) response{
		"callback": func(h *harness, id, landing string) response { return h.callback(id, landing) },
		"input":    func(h *harness, id, landing string) response { return h.input(id, landing) },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, harnessOpts{})
			id := h.mustStart("agy", "").str("id")
			state := agyAuthState(h)
			login := h.agy.login(0)

			resp := deliver(h, id, "https://antigravity.google/oauth-callback?error=access_denied&state="+state)
			if resp.status != http.StatusAccepted || resp.str("state") != "failed" || resp.str("error") != "Authorization failed: access_denied" {
				t.Fatalf("denied = %d %s", resp.status, resp.raw)
			}
			if login.cancelCount() != 1 {
				t.Fatalf("child cancelled %d times, want 1", login.cancelCount())
			}
			if got := login.codes(); len(got) != 0 {
				t.Fatalf("an OAuth error was forwarded as code %q", got)
			}
			if got := h.getFlow(id); got.str("state") != "failed" || got.str("error") != "Authorization failed: access_denied" {
				t.Fatalf("stored flow = %s", got.raw)
			}
			if resp := deliver(h, id, "https://antigravity.google/oauth-callback?code=late&state="+state); resp.status != http.StatusConflict {
				t.Fatalf("delivery after failure = %d %s", resp.status, resp.raw)
			}
		})
	}
}

func TestAgyOAuthErrorNeedsTheCapturedState(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	id := h.mustStart("agy", "").str("id")
	login := h.agy.login(0)
	for _, landing := range []string{
		"https://antigravity.google/oauth-callback?error=access_denied&state=nope",
		"https://antigravity.google/oauth-callback?error=access_denied",
	} {
		if resp := h.callback(id, landing); resp.status != http.StatusBadRequest {
			t.Fatalf("callback %q = %d %s", landing, resp.status, resp.raw)
		}
		if resp := h.input(id, landing); resp.status != http.StatusBadRequest {
			t.Fatalf("input %q = %d %s", landing, resp.status, resp.raw)
		}
	}
	if got := h.getFlow(id); got.str("state") != "pending" || login.cancelCount() != 0 {
		t.Fatalf("flow after forged errors = %s, cancels=%d", got.raw, login.cancelCount())
	}
}

func TestAgyOAuthErrorTextIsSanitizedAndCapped(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	id := h.mustStart("agy", "").str("id")
	state := agyAuthState(h)
	reason := url.QueryEscape("bad\nreason\r" + strings.Repeat("x", 500))
	resp := h.callback(id, "https://antigravity.google/oauth-callback?error="+reason+"&state="+state)
	if resp.status != http.StatusBadRequest {
		t.Fatalf("control characters in the error = %d %s", resp.status, resp.raw)
	}
	reason = url.QueryEscape(strings.Repeat("x", 500))
	resp = h.callback(id, "https://antigravity.google/oauth-callback?error="+reason+"&state="+state)
	msg := resp.str("error")
	if resp.status != http.StatusAccepted || !strings.HasPrefix(msg, "Authorization failed: xxx") || len(msg) > len("Authorization failed: ")+200 {
		t.Fatalf("long error = %d %q", resp.status, msg)
	}
}

func (h *harness) input(id, value string) response {
	h.t.Helper()
	return h.call(http.MethodPost, "/v1/auth/flows/"+id+"/input", map[string]string{"value": value})
}

func TestOmpManualCodeInputIsRoutedToThePendingRequest(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	h.omp.setPrompts(ompInput{ID: "in1", Title: "Paste the authorization code or redirect URL"})
	flow := h.mustStart("omp", "anthropic")
	id := flow.str("id")
	if flow.str("kind") != "manual_code" || flow.str("prompt") != "Paste the authorization code or redirect URL" {
		t.Fatalf("flow = %s", flow.raw)
	}
	login := h.omp.login(0)

	if resp := h.input(id, "   "); resp.status != http.StatusBadRequest {
		t.Fatalf("blank manual code = %d %s", resp.status, resp.raw)
	}
	if resp := h.input(id, "the-code"); resp.status != http.StatusAccepted {
		t.Fatalf("input = %d %s", resp.status, resp.raw)
	}
	if got := login.recorded(); !reflect.DeepEqual(got, []fakeAnswer{{id: "in1", value: "the-code"}}) {
		t.Fatalf("answers = %v", got)
	}
	if resp := h.input(id, "again"); resp.status != http.StatusConflict || resp.str("error") != "no_pending_input" {
		t.Fatalf("second input = %d %s", resp.status, resp.raw)
	}
	if got := login.recorded(); len(got) != 1 {
		t.Fatalf("second input reached the child: %v", got)
	}

	login.prompts <- ompInput{ID: "in2", Title: "Paste the authorization code again"}
	eventually(t, 3*time.Second, "second prompt", func() bool {
		return h.input(id, "next").status == http.StatusAccepted
	})
	if got := login.recorded(); len(got) != 2 || got[1] != (fakeAnswer{id: "in2", value: "next"}) {
		t.Fatalf("answers = %v", got)
	}
}

func TestOmpRiskAckInput(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	h.omp.setPrompts(riskPrompt("ack1"))
	flow := h.mustStart("omp", "qwen-portal")
	if flow.str("kind") != "risk_ack" || flow.str("prompt") == "" {
		t.Fatalf("flow = %s", flow.raw)
	}
	if resp := h.input(flow.str("id"), "yes"); resp.status != http.StatusAccepted {
		t.Fatalf("input = %d %s", resp.status, resp.raw)
	}
	if got := h.omp.login(0).recorded(); !reflect.DeepEqual(got, []fakeAnswer{{id: "ack1", value: "yes"}}) {
		t.Fatalf("answers = %v", got)
	}
}

func TestOmpManualCodeURLStateIsChecked(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	h.omp.setPrompts(
		ompOpenURL{URL: "https://auth.example.com/authorize?state=ST9&redirect_uri=https%3A%2F%2Fauth.example.com%2Fcode"},
		ompInput{ID: "in1", Title: "Paste the authorization code"},
	)
	flow := h.mustStart("omp", "anthropic")
	id := flow.str("id")
	eventually(t, 3*time.Second, "manual_code kind", func() bool { return h.getFlow(id).str("kind") == "manual_code" })
	if got := h.getFlow(id).str("authUrl"); !strings.Contains(got, "state=ST9") {
		t.Fatalf("manual_code flow lost the authUrl: %s", got)
	}
	login := h.omp.login(0)

	if resp := h.input(id, "https://auth.example.com/code?code=abc&state=OTHER"); resp.status != http.StatusBadRequest || resp.str("error") != "state_mismatch" {
		t.Fatalf("foreign state = %d %s", resp.status, resp.raw)
	}
	if got := login.recorded(); len(got) != 0 {
		t.Fatalf("a mismatching URL reached the child: %v", got)
	}
	if resp := h.input(id, "https://auth.example.com/code?code=abc&state=ST9"); resp.status != http.StatusAccepted {
		t.Fatalf("matching state = %d %s", resp.status, resp.raw)
	}
	if got := login.recorded(); !reflect.DeepEqual(got, []fakeAnswer{{id: "in1", value: "https://auth.example.com/code?code=abc&state=ST9"}}) {
		t.Fatalf("answers = %v", got)
	}
}

func TestOmpInputWithoutAPendingRequestIsRefused(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	h.omp.setPrompts(devicePrompt())
	device := h.mustStart("omp", "qwen-portal").str("id")
	if resp := h.input(device, "x"); resp.status != http.StatusConflict || resp.str("error") != "no_pending_input" {
		t.Fatalf("input on a device flow = %d %s", resp.status, resp.raw)
	}

	recv := newLoopbackReceiver(t)
	loop := h.startLoopback(recv.port, "S1", "127.0.0.1", "/cb")
	if resp := h.input(loop, "x"); resp.status != http.StatusConflict || resp.str("error") != "no_pending_input" {
		t.Fatalf("input on a loopback flow before its input request = %d %s", resp.status, resp.raw)
	}
	for i := range h.omp.loginCount() {
		if got := h.omp.login(i).recorded(); len(got) != 0 {
			t.Fatalf("login %d received answers %v", i, got)
		}
	}
}

func TestOmpLoopbackFlowKeepsItsKindAndAcceptsPastedInput(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	recv := newLoopbackReceiver(t)
	authURL := loopbackAuthURL(recv.port, "S1", "localhost", "/callback")
	h.omp.setPrompts(
		ompOpenURL{URL: authURL, LaunchURL: "http://localhost:" + recv.port + "/launch"},
		ompInput{ID: "in1", Title: "Paste the authorization code (or full redirect URL):"},
	)
	id := h.mustStart("omp", "anthropic").str("id")
	eventually(t, 3*time.Second, "input request to be recorded", func() bool {
		h.bridge.flows.mu.Lock()
		defer h.bridge.flows.mu.Unlock()
		return h.bridge.flows.flows[id].pendingInput == "in1"
	})
	if got := h.getFlow(id); got.str("kind") != "oauth_loopback" || got.str("authUrl") != authURL {
		t.Fatalf("the trailing input request changed the flow: %s", got.raw)
	}
	login := h.omp.login(0)

	for name, value := range map[string]string{
		"foreign state in a URL":   "http://localhost:" + recv.port + "/callback?code=abc&state=NOPE",
		"foreign state in a query": "code=abc&state=NOPE",
	} {
		if resp := h.input(id, value); resp.status != http.StatusBadRequest || resp.str("error") != "state_mismatch" {
			t.Fatalf("%s = %d %s", name, resp.status, resp.raw)
		}
	}
	if resp := h.input(id, "  "); resp.status != http.StatusBadRequest {
		t.Fatalf("blank paste = %d %s", resp.status, resp.raw)
	}
	if got := login.recorded(); len(got) != 0 {
		t.Fatalf("rejected pastes reached the child: %v", got)
	}

	paste := "http://localhost:" + recv.port + "/callback?code=abc&state=S1"
	if resp := h.input(id, paste); resp.status != http.StatusAccepted {
		t.Fatalf("matching paste = %d %s", resp.status, resp.raw)
	}
	if got := login.recorded(); !reflect.DeepEqual(got, []fakeAnswer{{id: "in1", value: paste}}) {
		t.Fatalf("answers = %v", got)
	}
	if got := recv.requests(); len(got) != 0 {
		t.Fatalf("the paste fallback must not touch the listener: %v", got)
	}
}

func TestOmpBareCodePasteIsPassedThrough(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	recv := newLoopbackReceiver(t)
	h.omp.setPrompts(
		ompOpenURL{URL: loopbackAuthURL(recv.port, "S1", "localhost", "/callback")},
		ompInput{ID: "in1", Title: "Paste the authorization code (or full redirect URL):"},
	)
	id := h.mustStart("omp", "anthropic").str("id")
	eventually(t, 3*time.Second, "bare code to be accepted", func() bool {
		return h.input(id, "bare-code-123").status == http.StatusAccepted
	})
	if got := h.omp.login(0).recorded(); !reflect.DeepEqual(got, []fakeAnswer{{id: "in1", value: "bare-code-123"}}) {
		t.Fatalf("answers = %v", got)
	}
}

func TestOmpAnswerFailureKeepsTheRequestPending(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	h.omp.setPrompts(ompInput{ID: "in1", Title: "Paste the code"})
	manual := h.mustStart("omp", "anthropic").str("id")
	login := h.omp.login(0)
	login.mu.Lock()
	login.answerErr = fmt.Errorf("rpc pipe closed")
	login.mu.Unlock()
	if resp := h.input(manual, "abc"); resp.status != http.StatusConflict {
		t.Fatalf("failing answer = %d %s", resp.status, resp.raw)
	}
	login.mu.Lock()
	login.answerErr = nil
	login.mu.Unlock()
	if resp := h.input(manual, "abc"); resp.status != http.StatusAccepted {
		t.Fatalf("retry after a failed answer = %d %s", resp.status, resp.raw)
	}
	if got := login.recorded(); !reflect.DeepEqual(got, []fakeAnswer{{id: "in1", value: "abc"}}) {
		t.Fatalf("answers = %v", got)
	}
}
