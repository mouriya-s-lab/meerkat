package ompauth

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func twoProviders() obj {
	return okResponse("get_login_providers", obj{"providers": []obj{
		{"id": "anthropic", "name": "Anthropic (Claude Pro/Max)", "available": true, "authenticated": true},
		{"id": "zai", "name": "Z.AI (GLM Coding Plan · API key)", "available": true, "authenticated": false},
	}})
}

func sweepTable(extra map[string]obj) map[string]obj {
	table := map[string]obj{
		"get_login_providers":  twoProviders(),
		"get_available_models": modelsOf(),
	}
	for k, v := range extra {
		table[k] = v
	}
	return table
}

func TestStatus(t *testing.T) {
	login := okResponse("get_login_providers", obj{"providers": []obj{
		{"id": "anthropic", "name": "Anthropic (Claude Pro/Max)", "available": true, "authenticated": true},
		{"id": "anthropic-long-lived", "name": "Anthropic (long-lived)", "available": true, "authenticated": true},
		{"id": "zai-coding-plan", "name": "Z.AI (GLM Coding Plan)", "available": true, "authenticated": true},
	}})
	anthropic := accountsOf(
		obj{"credentialId": 9, "provider": "anthropic", "label": "other@example.invalid", "detail": "oauth #9", "type": "oauth", "active": false},
		obj{"credentialId": 7, "provider": "anthropic", "label": "probe@example.invalid", "detail": "oauth #7", "type": "oauth", "active": true},
	)
	f := newFake(t,
		ready(),
		notify("noise before the responses"),
		serve(map[string]obj{
			"get_login_providers":                      login,
			"get_available_models":                     modelsOf("openai", "anthropic", "groq", "openai"),
			"get_logout_accounts:anthropic":            anthropic,
			"get_logout_accounts:anthropic-long-lived": anthropic,
			"get_logout_accounts:zai-coding-plan":      accountsOf(obj{"credentialId": 6, "provider": "zai", "label": "API key #6", "detail": "stored API key #6", "type": "api_key", "active": true}),
			"get_logout_accounts:openai":               accountsOf(obj{"credentialId": 2, "provider": "openai", "label": "API key #2", "detail": "stored API key #2", "type": "api_key", "active": true}),
			"get_logout_accounts:groq":                 accountsOf(obj{"credentialId": 4, "provider": "groq", "label": "API key #4", "detail": "stored API key #4", "type": "api_key", "active": true}),
		}),
	)

	providers, accounts, err := Status(testCtx(t), f.cfg)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}

	wantProviders := []Provider{
		{ID: "anthropic", Name: "Anthropic (Claude Pro/Max)", Available: true, Authenticated: true},
		{ID: "anthropic-long-lived", Name: "Anthropic (long-lived)", Available: true, Authenticated: true},
		{ID: "zai-coding-plan", Name: "Z.AI (GLM Coding Plan)", Available: true, Authenticated: true},
	}
	if !reflect.DeepEqual(providers, wantProviders) {
		t.Fatalf("providers = %#v, want %#v", providers, wantProviders)
	}
	wantAccounts := []Account{
		{CredentialID: 7, Provider: "anthropic", Label: "probe@example.invalid", Detail: "oauth #7", Type: "oauth", Active: true},
		{CredentialID: 9, Provider: "anthropic", Label: "other@example.invalid", Detail: "oauth #9", Type: "oauth", Active: false},
		{CredentialID: 4, Provider: "groq", Label: "API key #4", Detail: "stored API key #4", Type: "api_key", Active: true},
		{CredentialID: 2, Provider: "openai", Label: "API key #2", Detail: "stored API key #2", Type: "api_key", Active: true},
		{CredentialID: 6, Provider: "zai", Label: "API key #6", Detail: "stored API key #6", Type: "api_key", Active: true},
	}
	if !reflect.DeepEqual(accounts, wantAccounts) {
		t.Fatalf("accounts = %#v, want %#v", accounts, wantAccounts)
	}

	wantFrames := []string{
		`{"id":"1","type":"get_login_providers"}`,
		`{"id":"2","type":"get_available_models"}`,
		`{"id":"3","type":"get_logout_accounts","providerId":"anthropic"}`,
		`{"id":"4","type":"get_logout_accounts","providerId":"anthropic-long-lived"}`,
		`{"id":"5","type":"get_logout_accounts","providerId":"zai-coding-plan"}`,
		`{"id":"6","type":"get_logout_accounts","providerId":"openai"}`,
		`{"id":"7","type":"get_logout_accounts","providerId":"groq"}`,
	}
	if got := f.frames(); !slices.Equal(got, wantFrames) {
		t.Fatalf("frames = %q, want %q", got, wantFrames)
	}
	if !f.exists("eof") {
		t.Fatal("Status returned before omp saw stdin close and exited")
	}
}

func TestStatusWithoutStoredCredentials(t *testing.T) {
	f := newFake(t, ready(), serve(sweepTable(map[string]obj{
		"get_logout_accounts:anthropic": accountsOf(),
		"get_logout_accounts:zai":       accountsOf(),
	})))
	providers, accounts, err := Status(testCtx(t), f.cfg)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if len(providers) != 2 || accounts == nil || len(accounts) != 0 {
		t.Fatalf("providers = %v, accounts = %#v", providers, accounts)
	}
}

func TestStatusNeverQueriesAnEmptyOrRepeatedCandidate(t *testing.T) {
	f := newFake(t, ready(), serve(map[string]obj{
		"get_login_providers": okResponse("get_login_providers", obj{"providers": []obj{
			{"id": "anthropic", "name": "A", "available": true, "authenticated": false},
		}}),
		"get_available_models":          modelsOf("anthropic", "", "anthropic"),
		"get_logout_accounts:anthropic": accountsOf(),
	}))
	if _, _, err := Status(testCtx(t), f.cfg); err != nil {
		t.Fatalf("Status: %v", err)
	}
	if got := len(f.frames()); got != 3 {
		t.Fatalf("frames = %q, want exactly one account query", f.frames())
	}
}

func TestProcessLaunch(t *testing.T) {
	f := newFake(t, ready(), serve(map[string]obj{
		"get_login_providers":  okResponse("get_login_providers", obj{"providers": []obj{}}),
		"get_available_models": modelsOf(),
	}))
	if _, _, err := Status(testCtx(t), f.cfg); err != nil {
		t.Fatalf("Status: %v", err)
	}
	wantArgv := []string{"--mode", "rpc", "--no-ui", "--model", "openai/gpt-5.2"}
	if got := f.argv(); !slices.Equal(got, wantArgv) {
		t.Fatalf("argv = %q, want %q", got, wantArgv)
	}
	env := f.env()
	if env["PI_CODING_AGENT_DIR"] != f.cfg.AgentDir {
		t.Fatalf("PI_CODING_AGENT_DIR = %q, want %q (inherited %q must be overridden)", env["PI_CODING_AGENT_DIR"], f.cfg.AgentDir, inheritedDir)
	}
	if env["MARKER"] != markerValue {
		t.Fatalf("inherited environment lost: marker = %q", env["MARKER"])
	}
}

func TestEmptyBinRunsOmpFromPath(t *testing.T) {
	f := newFake(t, ready(), serve(sweepTable(map[string]obj{
		"get_logout_accounts:anthropic": accountsOf(),
		"get_logout_accounts:zai":       accountsOf(),
	})))
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bindir := t.TempDir()
	if err := os.Symlink(exe, filepath.Join(bindir, "omp")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bindir)
	cfg := Config{AgentDir: f.cfg.AgentDir}
	providers, accounts, err := Status(testCtx(t), cfg)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if len(providers) != 2 || len(accounts) != 0 {
		t.Fatalf("providers = %v, accounts = %v", providers, accounts)
	}
}

func TestStatusLargeFrame(t *testing.T) {
	const size = 3 << 20
	models := modelsOf("openai")
	models["padBytes"] = size
	f := newFake(t, ready(), serve(map[string]obj{
		"get_login_providers": okResponse("get_login_providers", obj{"providers": []obj{
			{"id": "zai", "name": "Z.AI", "available": true, "authenticated": false},
		}}),
		"get_available_models":       models,
		"get_logout_accounts:zai":    accountsOf(),
		"get_logout_accounts:openai": accountsOf(obj{"credentialId": 2, "provider": "openai", "label": "API key #2", "detail": "stored API key #2", "type": "api_key", "active": true}),
	}))
	providers, accounts, err := Status(testCtx(t), f.cfg)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if len(providers) != 1 || providers[0].ID != "zai" || len(accounts) != 1 || accounts[0].Provider != "openai" {
		t.Fatalf("providers = %v, accounts = %v", providers, accounts)
	}
}

func TestOversizedFrameFailsTheProcess(t *testing.T) {
	old := defaultLimits
	defaultLimits.maxFrame = 4096
	t.Cleanup(func() { defaultLimits = old })
	shortGraces(t)
	f := newFake(t, ready(), command(), paddedReply(okResponse("get_login_providers", obj{"providers": []obj{}}), 20000), hang())
	_, _, err := Status(testCtx(t), f.cfg)
	if err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("Status error = %v, want an oversized-frame error", err)
	}
	eventually(t, "oversized-frame process to be killed", func() bool { return processGone(f.pid()) })
}

func TestStatusErrors(t *testing.T) {
	t.Run("providers failure is verbatim", func(t *testing.T) {
		f := newFake(t, ready(), command(), reply(failResponse("get_login_providers", "providers unavailable")), eof())
		_, _, err := Status(testCtx(t), f.cfg)
		if err == nil || err.Error() != "providers unavailable" {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("models failure is verbatim", func(t *testing.T) {
		f := newFake(t, ready(), serve(map[string]obj{
			"get_login_providers":  twoProviders(),
			"get_available_models": failResponse("get_available_models", "model registry unavailable"),
		}))
		_, _, err := Status(testCtx(t), f.cfg)
		if err == nil || err.Error() != "model registry unavailable" {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("accounts failure is verbatim", func(t *testing.T) {
		f := newFake(t, ready(), serve(sweepTable(map[string]obj{
			"get_logout_accounts:anthropic": failResponse("get_logout_accounts", "providerId must be a string"),
			"get_logout_accounts:zai":       accountsOf(),
		})))
		_, _, err := Status(testCtx(t), f.cfg)
		if err == nil || err.Error() != "providerId must be a string" {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("exit before the response carries the last stderr line", func(t *testing.T) {
		f := newFake(t, ready(), command(), stderrLine("first line"), stderrLine("omp crashed: out of memory"), exit(3))
		_, _, err := Status(testCtx(t), f.cfg)
		if err == nil || !strings.Contains(err.Error(), "omp crashed: out of memory") || strings.Contains(err.Error(), "first line") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("context end kills the process", func(t *testing.T) {
		shortGraces(t)
		f := newFake(t, ready(), command(), hang())
		ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		defer cancel()
		_, _, err := Status(ctx, f.cfg)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want deadline exceeded", err)
		}
		if !processGone(f.pid()) {
			t.Fatal("omp is still running after the context ended")
		}
	})
	t.Run("invalid configuration", func(t *testing.T) {
		if _, _, err := Status(testCtx(t), Config{Bin: "/nonexistent/omp"}); err == nil || !strings.Contains(err.Error(), "agent dir") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("missing binary", func(t *testing.T) {
		_, _, err := Status(testCtx(t), Config{Bin: "/nonexistent/omp", AgentDir: t.TempDir()})
		if err == nil || !strings.Contains(err.Error(), "/nonexistent/omp") {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestReadyGating(t *testing.T) {
	f := newFake(t,
		emit(obj{"type": "advisor_cost_changed"}),
		emit(obj{"id": "1", "type": "response", "command": "get_login_providers", "success": true, "data": obj{"providers": []obj{
			{"id": "decoy", "name": "decoy", "available": true, "authenticated": false},
		}}}),
		gate(300),
		ready(),
		serve(map[string]obj{
			"get_login_providers": okResponse("get_login_providers", obj{"providers": []obj{
				{"id": "zai", "name": "Z.AI", "available": true, "authenticated": false},
			}}),
			"get_available_models":    modelsOf(),
			"get_logout_accounts:zai": accountsOf(),
		}),
	)
	providers, _, err := Status(testCtx(t), f.cfg)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if f.exists("early") {
		t.Fatal("a command was written before the ready frame")
	}
	if len(providers) != 1 || providers[0].ID != "zai" {
		t.Fatalf("providers = %v: a frame sent before ready must be ignored", providers)
	}
}

func TestStartupFailure(t *testing.T) {
	failing := []step{stderrLine("No default model selected."), exit(1)}
	cases := map[string]func(ctx context.Context, cfg Config) error{
		"status": func(ctx context.Context, cfg Config) error {
			_, _, err := Status(ctx, cfg)
			return err
		},
		"logout": func(ctx context.Context, cfg Config) error { return Logout(ctx, cfg, "anthropic", 1) },
		"login": func(ctx context.Context, cfg Config) error {
			l, err := StartLogin(ctx, cfg, "anthropic")
			if l != nil {
				l.Cancel()
			}
			return err
		},
	}
	for name, call := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFake(t, failing...)
			err := call(testCtx(t), f.cfg)
			if err == nil || !strings.Contains(err.Error(), "No default model selected.") {
				t.Fatalf("err = %v, want the startup stderr text", err)
			}
		})
	}
}

func TestLogout(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		f := newFake(t, ready(), command(), reply(okResponse("logout", obj{})), eof())
		if err := Logout(testCtx(t), f.cfg, "anthropic", 7); err != nil {
			t.Fatalf("Logout: %v", err)
		}
		want := []string{`{"id":"1","type":"logout","providerId":"anthropic","credentialId":7}`}
		if got := f.frames(); !slices.Equal(got, want) {
			t.Fatalf("frames = %q, want %q", got, want)
		}
		if !f.exists("eof") {
			t.Fatal("Logout returned before omp exited")
		}
	})
	t.Run("failure text is verbatim", func(t *testing.T) {
		f := newFake(t, ready(), command(), reply(failResponse("logout", "Credential 1 is not stored for anthropic")), eof())
		err := Logout(testCtx(t), f.cfg, "anthropic", 1)
		if err == nil || err.Error() != "Credential 1 is not stored for anthropic" {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("provider is required", func(t *testing.T) {
		if err := Logout(testCtx(t), Config{Bin: "/nonexistent/omp", AgentDir: t.TempDir()}, "", 1); err == nil || strings.Contains(err.Error(), "start") {
			t.Fatalf("err = %v, want a validation error before spawning", err)
		}
	})
}

func openaiRow() obj {
	return obj{"credentialId": 1, "provider": "openai", "label": "API key #1", "detail": "stored API key #1", "type": "api_key", "active": true}
}

func TestImportAPIKey(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		f := newImportFake(t,
			[]step{slurpStdin(), stderrLine("Imported 1 credential(s) for openai."), exit(0)},
			ready(), serve(map[string]obj{"get_logout_accounts:openai": accountsOf(openaiRow())}),
		)
		tmp := t.TempDir()
		t.Setenv("TMPDIR", tmp)

		if err := ImportAPIKey(testCtx(t), f.cfg, "openai", "sk-meerkat&<fake>"); err != nil {
			t.Fatalf("ImportAPIKey: %v", err)
		}
		if got, want := f.argv(), []string{"auth", "import", "-"}; !slices.Equal(got, want) {
			t.Fatalf("argv = %q, want %q", got, want)
		}
		const want = `{"version":1,"credentials":[{"provider":"openai","credential":{"type":"api_key","key":"sk-meerkat&<fake>"}}]}`
		if got := string(f.file("stdin")); got != want {
			t.Fatalf("stdin = %q, want %q", got, want)
		}
		if env := f.env(); env["PI_CODING_AGENT_DIR"] != f.cfg.AgentDir || env["MARKER"] != markerValue {
			t.Fatalf("env = %v", env)
		}
		wantFrames := []string{`{"id":"1","type":"get_logout_accounts","providerId":"openai"}`}
		if got := f.frames(); !slices.Equal(got, wantFrames) {
			t.Fatalf("verification frames = %q, want %q", got, wantFrames)
		}
		if got := string(f.file("rpc-env.json")); !strings.Contains(got, f.cfg.AgentDir) {
			t.Fatalf("verification env = %s", got)
		}
		for _, name := range []string{"frames.log", "rpc-argv.json", "rpc-env.json"} {
			if strings.Contains(string(f.file(name)), "sk-meerkat") {
				t.Fatalf("%s contains the api key", name)
			}
		}
		entries, err := os.ReadDir(tmp)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("ImportAPIKey left files in TMPDIR: %v", entries)
		}
	})
	t.Run("a provider that omp stored under another id is reported as not stored", func(t *testing.T) {
		for name, table := range map[string]map[string]obj{
			"no account": {"get_logout_accounts:zai-coding-plan": accountsOf()},
			"foreign store id": {"get_logout_accounts:zai-coding-plan": accountsOf(
				obj{"credentialId": 6, "provider": "zai", "label": "API key #6", "detail": "stored API key #6", "type": "api_key", "active": true},
			)},
		} {
			t.Run(name, func(t *testing.T) {
				f := newImportFake(t,
					[]step{slurpStdin(), stderrLine("Imported 1 credential(s) for zai-coding-plan."), exit(0)},
					ready(), serve(table),
				)
				err := ImportAPIKey(testCtx(t), f.cfg, "zai-coding-plan", "sk-secret-alias")
				if !errors.Is(err, ErrNotStored) {
					t.Fatalf("err = %v, want ErrNotStored", err)
				}
				if strings.Contains(err.Error(), "sk-secret-alias") {
					t.Fatalf("error leaks the key: %v", err)
				}
			})
		}
	})
	t.Run("verification failure is reported without the key", func(t *testing.T) {
		f := newImportFake(t,
			[]step{slurpStdin(), exit(0)},
			stderrLine("No default model selected."), exit(1),
		)
		err := ImportAPIKey(testCtx(t), f.cfg, "openai", "sk-secret-verify")
		if err == nil || errors.Is(err, ErrNotStored) || !strings.Contains(err.Error(), "No default model selected.") || strings.Contains(err.Error(), "sk-secret-verify") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("failure text is redacted", func(t *testing.T) {
		const key = `sk-meerkat"q\z`
		const escaped = `sk-meerkat\"q\\z`
		f := newImportFake(t,
			[]step{
				slurpStdin(),
				stderrLine("error: stdin: credentials[0] (openai): rejected " + key),
				echoStdin(),
				exit(1),
			},
			ready(),
		)
		err := ImportAPIKey(testCtx(t), f.cfg, "openai", key)
		if err == nil {
			t.Fatal("expected an error")
		}
		msg := err.Error()
		if strings.Contains(msg, key) || strings.Contains(msg, escaped) {
			t.Fatalf("error leaks the api key: %q", msg)
		}
		if !strings.HasPrefix(msg, "error: stdin: credentials[0] (openai): rejected [redacted]") || strings.Count(msg, "[redacted]") < 2 {
			t.Fatalf("error = %q", msg)
		}
		if f.exists("rpc-pid") {
			t.Fatal("a failed import was verified")
		}
	})
	t.Run("failure without stderr reports the exit status", func(t *testing.T) {
		f := newFake(t, slurpStdin(), exit(4))
		err := ImportAPIKey(testCtx(t), f.cfg, "openai", "sk-secret")
		if err == nil || !strings.Contains(err.Error(), "exit status 4") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("context end kills the process", func(t *testing.T) {
		shortGraces(t)
		f := newFake(t, slurpStdin(), hang())
		ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		defer cancel()
		err := ImportAPIKey(ctx, f.cfg, "openai", "sk-secret")
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want deadline exceeded", err)
		}
		if !processGone(f.pid()) {
			t.Fatal("omp is still running after the context ended")
		}
	})
	t.Run("provider and key are required before spawning", func(t *testing.T) {
		cfg := Config{Bin: "/nonexistent/omp", AgentDir: t.TempDir()}
		for _, c := range []struct{ provider, key string }{{"", "sk-x"}, {"openai", ""}} {
			err := ImportAPIKey(testCtx(t), cfg, c.provider, c.key)
			if err == nil || strings.Contains(err.Error(), "nonexistent") {
				t.Fatalf("ImportAPIKey(%q, %q) error = %v, want a validation error", c.provider, c.key, err)
			}
		}
	})
}

func TestRedactKeyDropsTruncatedKeyPrefix(t *testing.T) {
	got := redactKey("failed for sk-meerkat-full and sk-meer", "sk-meerkat-full", true)
	if got != "failed for [redacted] and " {
		t.Fatalf("redactKey = %q", got)
	}
	if got := redactKey("failed for sk-meer", "sk-meerkat-full", false); got != "failed for sk-meer" {
		t.Fatalf("redactKey without truncation = %q", got)
	}
}
