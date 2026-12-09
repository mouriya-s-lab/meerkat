package acprpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/mouriya-s-lab/meerkat/packages/agentrpc"
)

func mcpPost(t *testing.T, url, token, body string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return resp.StatusCode, out
}

func TestMCPServerAuthenticatesEachSessionAndServesItsTools(t *testing.T) {
	if _, err := NewMCPServer("0.0.0.0:0"); err == nil {
		t.Fatal("a non-loopback MCP listener must be refused")
	}
	s, err := NewMCPServer("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if !strings.HasPrefix(s.URL(), "http://127.0.0.1:") || !strings.HasSuffix(s.URL(), "/mcp") {
		t.Fatalf("url %s", s.URL())
	}
	schema := json.RawMessage(`{"type":"object","properties":{"n":{"type":"number"}},"required":["n"]}`)
	ts := agentrpc.Toolset{
		Tools: []agentrpc.MCPTool{{Name: "meerkat_a", Description: "a", InputSchema: schema}, {Name: "meerkat_b", Description: "b"}},
		Handle: func(_ context.Context, name string, args json.RawMessage) (string, error) {
			if name == "meerkat_b" {
				return "", errors.New("b failed")
			}
			return "a got " + string(args), nil
		},
	}
	events := make(chan toolEvent, 4)
	token, detach := s.attach(context.Background(), ts, events)
	other, detachOther := s.attach(context.Background(), agentrpc.Toolset{}, make(chan toolEvent, 1))
	defer detachOther()

	key, _, _ := strings.Cut(token, ".")
	for _, bad := range []string{"", "nope", key + ".wrong", key, strings.Replace(token, key, "0000", 1)} {
		if code, _ := mcpPost(t, s.URL(), bad, `{"jsonrpc":"2.0","id":1,"method":"ping"}`); code != http.StatusUnauthorized {
			t.Fatalf("token %q got %d, want 401", bad, code)
		}
	}
	if resp, err := http.Get(s.URL()); err != nil || resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET = %v %v", resp, err)
	}

	_, init := mcpPost(t, s.URL(), token, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)
	if got := init["result"].(map[string]any)["protocolVersion"]; got != "2025-06-18" {
		t.Fatalf("initialize %v", init)
	}
	_, init = mcpPost(t, s.URL(), token, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2099-01-01"}}`)
	if got := init["result"].(map[string]any)["protocolVersion"]; got != latestMCPVersion {
		t.Fatalf("initialize with an unknown version %v", init)
	}
	if code, _ := mcpPost(t, s.URL(), token, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); code != http.StatusAccepted {
		t.Fatalf("notification got %d", code)
	}
	_, list := mcpPost(t, s.URL(), token, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	tools := list["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 2 {
		t.Fatalf("tools %v", tools)
	}
	for _, raw := range tools {
		tool := raw.(map[string]any)
		if tool["_meta"].(map[string]any)["antigravity/alwaysLoad"] != true || tool["inputSchema"] == nil {
			t.Fatalf("tool %v", tool)
		}
	}
	if b, _ := json.Marshal(tools[0].(map[string]any)["inputSchema"]); !bytes.Equal(b, []byte(`{"properties":{"n":{"type":"number"}},"required":["n"],"type":"object"}`)) {
		t.Fatalf("schema %s", b)
	}

	_, call := mcpPost(t, s.URL(), token, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"meerkat_a","arguments":{"n":1}}}`)
	res := call["result"].(map[string]any)
	if res["isError"] != false || res["content"].([]any)[0].(map[string]any)["text"] != `a got {"n":1}` {
		t.Fatalf("call %v", call)
	}
	if ev := <-events; ev.name != "meerkat_a" || string(ev.args) != `{"n":1}` || ev.isError {
		t.Fatalf("event %+v", ev)
	}
	_, call = mcpPost(t, s.URL(), token, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"meerkat_b"}}`)
	if res := call["result"].(map[string]any); res["isError"] != true || res["content"].([]any)[0].(map[string]any)["text"] != "b failed" {
		t.Fatalf("failing call %v", call)
	}
	if ev := <-events; ev.name != "meerkat_b" || string(ev.args) != `{}` || !ev.isError {
		t.Fatalf("event %+v", ev)
	}
	for body, code := range map[string]float64{
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"meerkat_c"}}`: codeInvalidParams,
		`{"jsonrpc":"2.0","id":6,"method":"server/discover"}`:                          codeMethodNotFound,
		`[{"jsonrpc":"2.0","id":7,"method":"ping"}]`:                                   -32600,
		`{not json`: -32700,
	} {
		_, out := mcpPost(t, s.URL(), token, body)
		if e, _ := out["error"].(map[string]any); e == nil || e["code"] != code {
			t.Fatalf("%s -> %v, want code %v", body, out, code)
		}
	}
	_, otherList := mcpPost(t, s.URL(), other, `{"jsonrpc":"2.0","id":8,"method":"tools/list"}`)
	if got := otherList["result"].(map[string]any)["tools"].([]any); len(got) != 0 {
		t.Fatalf("a session sees only its own tools, got %v", got)
	}

	detach()
	if code, _ := mcpPost(t, s.URL(), token, `{"jsonrpc":"2.0","id":9,"method":"ping"}`); code != http.StatusUnauthorized {
		t.Fatalf("a detached session's token still works: %d", code)
	}
}

func TestLaunchEnvKeepsLoopbackOffTheProxy(t *testing.T) {
	base := []string{"PATH=/bin", "NO_PROXY=example.com"}
	env := LaunchEnv(base, []string{"X=1"})
	for _, want := range []string{"SSH_TTY=meerkat-agy-file-auth", "AGY_ACP_FORCE_FILE_STORAGE=1", "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1", "AGY_CLI_DISABLE_AUTO_UPDATE=1", "X=1"} {
		if !slices.Contains(env, want) {
			t.Fatalf("env %v lacks %s", env, want)
		}
	}
	if lookup(env, "NO_PROXY") != "example.com" || lookup(env, "no_proxy") != "" {
		t.Fatalf("without a proxy NO_PROXY stays as is: %v", env)
	}
	env = LaunchEnv(append(base, "https_proxy=http://proxy:3128"), nil)
	if got := lookup(env, "NO_PROXY"); got != "example.com,localhost,127.0.0.1,::1" {
		t.Fatalf("NO_PROXY = %q", got)
	}
	if got := lookup(env, "no_proxy"); got != "localhost,127.0.0.1,::1" {
		t.Fatalf("no_proxy = %q", got)
	}
	env = LaunchEnv([]string{"HTTP_PROXY=http://p", "no_proxy=localhost, 127.0.0.1"}, nil)
	if got := lookup(env, "no_proxy"); got != "localhost,127.0.0.1,::1" {
		t.Fatalf("no_proxy dedup = %q", got)
	}
}

func TestParseModel(t *testing.T) {
	for in, want := range map[string][2]string{
		"agy/gemini-4-neon":      {"gemini-4-neon", ""},
		"agy/gemini-4-neon:high": {"gemini-4-neon", "high"},
	} {
		id, effort, err := ParseModel(in)
		if err != nil || id != want[0] || effort != want[1] {
			t.Fatalf("%s -> %q %q %v", in, id, effort, err)
		}
	}
	for _, bad := range []string{"gemini-4-neon", "agy/", "agy/:high", "agy/a/b", "agy/a:b:c", "anthropic/claude"} {
		if _, _, err := ParseModel(bad); err == nil {
			t.Fatalf("%s parsed", bad)
		}
	}
}
