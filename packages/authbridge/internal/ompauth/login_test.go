package ompauth

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	anthropicURL = "https://claude.ai/oauth/authorize?client_id=9d1c250a&response_type=code&redirect_uri=http%3A%2F%2Flocalhost%3A54545%2Fcallback&scope=user%3Ainference&code_challenge=CHAL&code_challenge_method=S256&state=STATE123&code=true"
	pasteTitle   = "Paste the authorization code (or full redirect URL):"
	pastedURL    = "http://localhost:54545/callback?code=abc&state=STATE123"
	launchURL    = "http://localhost:54545/launch"
	browserHint  = "Complete login in your browser. If the browser cannot reach this machine, paste the final redirect URL or authorization code when prompted."
)

func oauthSteps(result obj) []step {
	return []step{
		ready(),
		command(),
		openURL(anthropicURL, launchURL, browserHint),
		notify("Waiting for you to finish in the browser…"),
		inputRequest("inp-1", pasteTitle, ""),
		read(),
		reply(result),
		eof(),
	}
}

func TestStartLoginOAuth(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		f := newFake(t, oauthSteps(okResponse("login", obj{"providerId": "anthropic"}))...)
		l, err := StartLogin(testCtx(t), f.cfg, "anthropic")
		if err != nil {
			t.Fatalf("StartLogin: %v", err)
		}
		defer l.Cancel()

		first, ok := nextPrompt(t, l).(OpenURL)
		if !ok {
			t.Fatal("first prompt is not an OpenURL")
		}
		if first != (OpenURL{URL: anthropicURL, LaunchURL: launchURL, Instructions: browserHint}) {
			t.Fatalf("OpenURL = %#v", first)
		}
		parsed, err := url.Parse(first.URL)
		if err != nil {
			t.Fatal(err)
		}
		if got := parsed.Query().Get("redirect_uri"); got != "http://localhost:54545/callback" {
			t.Fatalf("redirect_uri = %q", got)
		}
		if got := parsed.Query().Get("state"); got != "STATE123" {
			t.Fatalf("state = %q", got)
		}
		second, ok := nextPrompt(t, l).(Input)
		if !ok {
			t.Fatal("second prompt is not an Input")
		}
		if second != (Input{ID: "inp-1", Title: pasteTitle}) {
			t.Fatalf("Input = %#v", second)
		}
		select {
		case <-l.Done():
			t.Fatal("login finished before it was answered")
		default:
		}
		if l.Err() != nil {
			t.Fatalf("Err before completion = %v", l.Err())
		}
		if err := l.Answer(second.ID, pastedURL); err != nil {
			t.Fatalf("Answer: %v", err)
		}
		waitDone(t, l)
		if err := l.Err(); err != nil {
			t.Fatalf("Err = %v", err)
		}
		expectPromptsClosed(t, l)

		want := []string{
			`{"id":"1","type":"login","providerId":"anthropic"}`,
			`{"type":"extension_ui_response","id":"inp-1","value":"` + pastedURL + `"}`,
		}
		if got := f.frames(); !slices.Equal(got, want) {
			t.Fatalf("frames = %q, want %q", got, want)
		}
		if !f.exists("eof") {
			t.Fatal("stdin was not closed after the login response")
		}
		if err := l.Answer("inp-1", "late"); !errors.Is(err, errLoginFinished) {
			t.Fatalf("Answer after Done = %v, want errLoginFinished", err)
		}
		if got := f.argv(); !slices.Equal(got, []string{"--mode", "rpc", "--no-ui", "--model", "openai/gpt-5.2"}) {
			t.Fatalf("argv = %q", got)
		}
	})
	t.Run("failure text is verbatim", func(t *testing.T) {
		const text = `anthropic token exchange failed: 400 {"error": "invalid_grant"}`
		f := newFake(t, oauthSteps(failResponse("login", text))...)
		l, err := StartLogin(testCtx(t), f.cfg, "anthropic")
		if err != nil {
			t.Fatalf("StartLogin: %v", err)
		}
		nextPrompt(t, l)
		in := nextPrompt(t, l).(Input)
		if err := l.Answer(in.ID, "bad"); err != nil {
			t.Fatalf("Answer: %v", err)
		}
		waitDone(t, l)
		if err := l.Err(); err == nil || err.Error() != text {
			t.Fatalf("Err = %v, want %q", err, text)
		}
	})
}

func TestLoginPromptsAreNeverLostOrReordered(t *testing.T) {
	f := newFake(t,
		ready(),
		command(),
		openURL(anthropicURL, launchURL, ""),
		notify("ignored"),
		inputRequest("a", "first input", ""),
		inputRequest("b", "second input", "yes"),
		reply(okResponse("login", obj{"providerId": "anthropic"})),
		eof(),
	)
	l, err := StartLogin(testCtx(t), f.cfg, "anthropic")
	if err != nil {
		t.Fatalf("StartLogin: %v", err)
	}
	defer l.Cancel()

	eventually(t, "omp to see stdin close while no prompt has been consumed", func() bool { return f.exists("eof") })
	select {
	case <-l.Done():
		t.Fatal("Done closed while prompts were still undelivered")
	default:
	}

	want := []Prompt{
		OpenURL{URL: anthropicURL, LaunchURL: launchURL},
		Input{ID: "a", Title: "first input"},
		Input{ID: "b", Title: "second input", Placeholder: "yes"},
	}
	for i, w := range want {
		if got := nextPrompt(t, l); got != w {
			t.Fatalf("prompt %d = %#v, want %#v", i, got, w)
		}
	}
	waitDone(t, l)
	if err := l.Err(); err != nil {
		t.Fatalf("Err = %v", err)
	}
	expectPromptsClosed(t, l)
}

func TestLoginDeviceCode(t *testing.T) {
	f := newFake(t,
		ready(),
		command(),
		notify("Initiating device authorization…"),
		openURL("https://auth.openai.com/codex/device", "", "Enter code: ABCD-1234"),
		notify("Waiting for browser authorization (code: ABCD-1234)…"),
		reply(okResponse("login", obj{"providerId": "openai-codex-device"})),
		eof(),
	)
	l, err := StartLogin(testCtx(t), f.cfg, "openai-codex-device")
	if err != nil {
		t.Fatalf("StartLogin: %v", err)
	}
	got := nextPrompt(t, l)
	if got != (OpenURL{URL: "https://auth.openai.com/codex/device", Instructions: "Enter code: ABCD-1234"}) {
		t.Fatalf("prompt = %#v", got)
	}
	waitDone(t, l)
	if err := l.Err(); err != nil {
		t.Fatalf("Err = %v", err)
	}
	expectPromptsClosed(t, l)
}

func TestLoginRiskAcknowledgement(t *testing.T) {
	const title = "⚠ Antigravity CLI (Gemini, Claude, GPT-OSS): use at your own risk\n\nType \"yes\" to accept the risk and continue"
	cases := []struct {
		answer  string
		result  obj
		wantErr string
	}{
		{"yes", okResponse("login", obj{"providerId": "antigravity-cli"}), ""},
		{"no", failResponse("login", "Login cancelled"), "Login cancelled"},
	}
	for _, c := range cases {
		t.Run(c.answer, func(t *testing.T) {
			f := newFake(t, ready(), command(), inputRequest("risk-1", title, "yes"), read(), reply(c.result), eof())
			l, err := StartLogin(testCtx(t), f.cfg, "antigravity-cli")
			if err != nil {
				t.Fatalf("StartLogin: %v", err)
			}
			in, ok := nextPrompt(t, l).(Input)
			if !ok || in != (Input{ID: "risk-1", Title: title, Placeholder: "yes"}) {
				t.Fatalf("prompt = %#v", in)
			}
			if err := l.Answer(in.ID, c.answer); err != nil {
				t.Fatalf("Answer: %v", err)
			}
			waitDone(t, l)
			switch err := l.Err(); {
			case c.wantErr == "" && err != nil:
				t.Fatalf("Err = %v", err)
			case c.wantErr != "" && (err == nil || err.Error() != c.wantErr):
				t.Fatalf("Err = %v, want %q", err, c.wantErr)
			}
			want := `{"type":"extension_ui_response","id":"risk-1","value":"` + c.answer + `"}`
			if got := f.frames(); len(got) != 2 || got[1] != want {
				t.Fatalf("frames = %q", got)
			}
		})
	}
}

func TestLoginImmediateFailure(t *testing.T) {
	f := newFake(t, ready(), command(), reply(failResponse("login", "Unknown OAuth provider: nope")), eof())
	l, err := StartLogin(testCtx(t), f.cfg, "nope")
	if err != nil {
		t.Fatalf("StartLogin: %v", err)
	}
	waitDone(t, l)
	if err := l.Err(); err == nil || err.Error() != "Unknown OAuth provider: nope" {
		t.Fatalf("Err = %v", err)
	}
	expectPromptsClosed(t, l)
}

func TestLoginExitWithoutResponse(t *testing.T) {
	f := newFake(t, ready(), command(), inputRequest("i1", "Paste", ""), stderrLine("boom: crashed"), exit(3))
	l, err := StartLogin(testCtx(t), f.cfg, "anthropic")
	if err != nil {
		t.Fatalf("StartLogin: %v", err)
	}
	if got := nextPrompt(t, l); got != (Input{ID: "i1", Title: "Paste"}) {
		t.Fatalf("prompt = %#v", got)
	}
	waitDone(t, l)
	if err := l.Err(); err == nil || !strings.Contains(err.Error(), "boom: crashed") {
		t.Fatalf("Err = %v, want the last stderr line", err)
	}
	expectPromptsClosed(t, l)
}

func TestStartLoginValidation(t *testing.T) {
	if _, err := StartLogin(testCtx(t), Config{Bin: "/nonexistent/omp", AgentDir: t.TempDir()}, ""); err == nil || strings.Contains(err.Error(), "start") {
		t.Fatalf("empty provider error = %v", err)
	}
	if _, err := StartLogin(testCtx(t), Config{Bin: "/nonexistent/omp"}, "anthropic"); err == nil || !strings.Contains(err.Error(), "agent dir") {
		t.Fatalf("empty agent dir error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	l, err := StartLogin(ctx, Config{Bin: "/nonexistent/omp", AgentDir: t.TempDir()}, "anthropic")
	if l != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled context: login = %v, err = %v", l, err)
	}
}

func TestLoginCancel(t *testing.T) {
	t.Run("kills a blocked login and closes Done", func(t *testing.T) {
		shortGraces(t)
		f := newFake(t, ready(), command(), openURL(anthropicURL, "", ""), hang())
		l, err := StartLogin(testCtx(t), f.cfg, "anthropic")
		if err != nil {
			t.Fatalf("StartLogin: %v", err)
		}
		nextPrompt(t, l)
		l.Cancel()
		select {
		case <-l.Done():
		default:
			t.Fatal("Done is not closed after Cancel returned")
		}
		if err := l.Err(); !errors.Is(err, errCancelled) {
			t.Fatalf("Err = %v, want cancellation", err)
		}
		expectPromptsClosed(t, l)
		if !processGone(f.pid()) {
			t.Fatal("omp is still running after Cancel")
		}
		l.Cancel()
		if err := l.Answer("x", "y"); !errors.Is(err, errLoginFinished) {
			t.Fatalf("Answer after Cancel = %v", err)
		}
	})
	t.Run("does not wait for an unread prompt", func(t *testing.T) {
		shortGraces(t)
		f := newFake(t, ready(), command(), openURL(anthropicURL, "", ""), inputRequest("i", "Paste", ""), hang())
		l, err := StartLogin(testCtx(t), f.cfg, "anthropic")
		if err != nil {
			t.Fatalf("StartLogin: %v", err)
		}
		finished := make(chan struct{})
		go func() {
			l.Cancel()
			close(finished)
		}()
		select {
		case <-finished:
		case <-time.After(10 * time.Second):
			t.Fatal("Cancel blocked on an unread prompt")
		}
		if err := l.Err(); !errors.Is(err, errCancelled) {
			t.Fatalf("Err = %v, want cancellation", err)
		}
	})
	t.Run("escalates to SIGKILL when SIGTERM is ignored", func(t *testing.T) {
		shortGraces(t)
		f := newFake(t, ready(), command(), ignoreTerm(), openURL(anthropicURL, "", ""), hang())
		l, err := StartLogin(testCtx(t), f.cfg, "anthropic")
		if err != nil {
			t.Fatalf("StartLogin: %v", err)
		}
		nextPrompt(t, l)
		l.Cancel()
		if err := l.Err(); !errors.Is(err, errCancelled) {
			t.Fatalf("Err = %v, want cancellation", err)
		}
		if !processGone(f.pid()) {
			t.Fatal("omp is still running after Cancel")
		}
	})
	t.Run("context end cancels the login", func(t *testing.T) {
		shortGraces(t)
		f := newFake(t, ready(), command(), openURL(anthropicURL, "", ""), hang())
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		l, err := StartLogin(ctx, f.cfg, "anthropic")
		if err != nil {
			t.Fatalf("StartLogin: %v", err)
		}
		nextPrompt(t, l)
		cancel()
		waitDone(t, l)
		if err := l.Err(); !errors.Is(err, errCancelled) {
			t.Fatalf("Err = %v, want cancellation", err)
		}
		if !processGone(f.pid()) {
			t.Fatal("omp is still running after its context ended")
		}
	})
	t.Run("kills the whole process group", func(t *testing.T) {
		shortGraces(t)
		f := newFake(t, ready(), command(), spawn(true), openURL(anthropicURL, "", ""), hang())
		l, err := StartLogin(testCtx(t), f.cfg, "anthropic")
		if err != nil {
			t.Fatalf("StartLogin: %v", err)
		}
		nextPrompt(t, l)
		eventually(t, "the grandchild heartbeat", func() bool { return f.heartbeat() > 0 })
		l.Cancel()
		eventually(t, "the grandchild heartbeat to stop", func() bool {
			before := f.heartbeat()
			time.Sleep(100 * time.Millisecond)
			return f.heartbeat() == before
		})
	})
}

func TestLoginFinishesWhenAGrandchildHoldsTheOutputPipe(t *testing.T) {
	shortGraces(t)
	f := newFake(t, ready(), command(), spawn(true), reply(okResponse("login", obj{"providerId": "anthropic"})), eof())
	l, err := StartLogin(testCtx(t), f.cfg, "anthropic")
	if err != nil {
		t.Fatalf("StartLogin: %v", err)
	}
	waitDone(t, l)
	if err := l.Err(); err != nil {
		t.Fatalf("Err = %v", err)
	}
	expectPromptsClosed(t, l)
	if !processGone(f.pid()) {
		t.Fatal("omp was not reaped")
	}
}
