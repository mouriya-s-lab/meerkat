package acprpc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mouriya-s-lab/meerkat/packages/acprpc/fakeacp"
	"github.com/mouriya-s-lab/meerkat/packages/agentrpc"
)

func TestMain(m *testing.M) {
	if os.Getenv("FAKE_ACP") == "1" {
		os.Exit(fakeacp.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

type rig struct {
	r        *Runner
	data     string
	sessions string
	cwd      string
	prompt   string

	mu    sync.Mutex
	calls []string
}

func newRig(t *testing.T, fallback bool) *rig {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	g := &rig{data: t.TempDir(), sessions: t.TempDir(), cwd: t.TempDir()}
	g.prompt = filepath.Join(t.TempDir(), "prompt.md")
	if err := os.WriteFile(g.prompt, []byte("you are a meerkat"), 0o644); err != nil {
		t.Fatal(err)
	}
	g.r, err = NewRunner(Config{Bin: exe, DataDir: g.data, ReadyTimeout: 20 * time.Second, ExitGrace: 5 * time.Second, AllowSummaryFallback: fallback})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = g.r.Close() })
	return g
}

func (g *rig) toolset() agentrpc.Toolset {
	var tools []agentrpc.MCPTool
	for _, name := range []string{"meerkat_read_issue", "meerkat_prewarm_ready", "meerkat_return_facts", "meerkat_fail"} {
		tools = append(tools, agentrpc.MCPTool{Name: name, Description: "does " + name, InputSchema: json.RawMessage(`{"type":"object","properties":{"summary":{"type":"string"}}}`)})
	}
	return agentrpc.Toolset{Tools: tools, Handle: func(_ context.Context, name string, args json.RawMessage) (string, error) {
		g.mu.Lock()
		g.calls = append(g.calls, name+" "+string(args))
		g.mu.Unlock()
		if name == "meerkat_fail" {
			return "", errors.New("tool refused")
		}
		return "ok " + name, nil
	}}
}

func (g *rig) spec(plan string, env ...string) agentrpc.SessionSpec {
	return agentrpc.SessionSpec{
		Model: "agy/gemini-4-neon", SystemPromptFile: g.prompt, Tools: []string{"read", "grep", "glob"}, Toolset: g.toolset(),
		SessionDir: g.sessions, Cwd: g.cwd, CompletionTools: []string{"meerkat_prewarm_ready", "meerkat_return_facts"},
		Opening: "open", Continue: "keep going", MaxContinuePrompts: 2, Meta: json.RawMessage(`{"kind":"prewarm"}`),
		Env: append([]string{"FAKE_ACP=1", "GORACE=atexit_sleep_ms=0", "FAKE_ACP_COMPLETIONS=meerkat_prewarm_ready,meerkat_return_facts", "FAKE_ACP_PLAN=" + plan}, env...),
	}
}

func run(t *testing.T, g *rig, spec agentrpc.SessionSpec) (agentrpc.SessionResult, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	return g.r.Run(ctx, spec)
}

func mustRun(t *testing.T, g *rig, spec agentrpc.SessionSpec) agentrpc.SessionResult {
	t.Helper()
	res, err := run(t, g, spec)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return res
}

func failureReason(t *testing.T, err error) string {
	t.Helper()
	var f *agentrpc.SessionFailure
	if !errors.As(err, &f) {
		t.Fatalf("err = %v, want a SessionFailure", err)
	}
	return f.Reason
}

type entry struct {
	Type          string          `json:"type"`
	ID            string          `json:"id"`
	Timestamp     string          `json:"timestamp"`
	ParentSession string          `json:"parentSession"`
	CustomType    string          `json:"customType"`
	Data          json.RawMessage `json:"data"`
	Content       *string         `json:"content"`
	Message       *struct {
		Role         string          `json:"role"`
		Content      []agentrpc.Part `json:"content"`
		ToolName     string          `json:"toolName"`
		IsError      bool            `json:"isError"`
		StopReason   string          `json:"stopReason"`
		ErrorMessage string          `json:"errorMessage"`
		Model        string          `json:"model"`
		Usage        *agentrpc.Usage `json:"usage"`
	} `json:"message"`
}

func entries(t *testing.T, path string) []entry {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []entry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<16), 1<<24)
	for sc.Scan() {
		var e entry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatalf("line is not JSON: %s", sc.Text())
		}
		if _, err := time.Parse(time.RFC3339Nano, e.Timestamp); err != nil {
			t.Fatalf("timestamp %q is not RFC3339Nano", e.Timestamp)
		}
		out = append(out, e)
	}
	return out
}

func signature(es []entry) []string {
	var out []string
	for _, e := range es {
		switch {
		case e.Type == "session":
			out = append(out, "session")
		case e.CustomType == "meerkat-meta":
			out = append(out, "meta "+string(e.Data))
		case e.CustomType == "session-stop-continuation":
			out = append(out, "continue "+*e.Content)
		case e.Message != nil && e.Message.Role == "user":
			out = append(out, "user "+e.Message.Content[0].Text)
		case e.Message != nil && e.Message.Role == "toolResult":
			out = append(out, fmt.Sprintf("result %s %v %s", e.Message.ToolName, e.Message.IsError, e.Message.Content[0].Text))
		case e.Message != nil && e.Message.Role == "assistant":
			var parts []string
			for _, p := range e.Message.Content {
				switch p.Type {
				case "text":
					parts = append(parts, "text:"+p.Text)
				case "thinking":
					parts = append(parts, "thinking:"+p.Thinking)
				case "toolCall":
					parts = append(parts, "call:"+p.Name+string(p.Arguments))
				}
			}
			s := "assistant " + e.Message.StopReason + " [" + strings.Join(parts, " ") + "]"
			if e.Message.ErrorMessage != "" {
				s += " error=" + e.Message.ErrorMessage
			}
			out = append(out, s)
		default:
			out = append(out, "other "+e.Type)
		}
	}
	return out
}

func assertSignature(t *testing.T, path string, want []string) []entry {
	t.Helper()
	es := entries(t, path)
	if got := signature(es); !slices.Equal(got, want) {
		t.Fatalf("session file\n got %s\nwant %s", strings.Join(got, "\n     "), strings.Join(want, "\n     "))
	}
	return es
}

func TestFreshSessionAwaitsCompletionAndWritesAnOmpShapedSessionFile(t *testing.T) {
	g := newRig(t, false)
	spec := g.spec("think:hmm,text:hello,read:/src/a.go,mcp:meerkat_read_issue,usage|mcp:meerkat_prewarm_ready")
	var ready []string
	spec.OnReady = func(id, file string) { ready = append(ready, id, file) }
	res := mustRun(t, g, spec)

	if res.ToolName != "meerkat_prewarm_ready" || string(res.Args) != `{"summary":"fake summary"}` {
		t.Fatalf("result = %+v", res)
	}
	if !slices.Equal(ready, []string{res.SessionID, res.SessionFile}) {
		t.Fatalf("OnReady got %v, result %s %s", ready, res.SessionID, res.SessionFile)
	}
	if ok, _ := regexp.MatchString(`^\d{4}-\d\d-\d\dT\d\d-\d\d-\d\d-\d{3}Z_`+regexp.QuoteMeta(res.SessionID)+`\.jsonl$`, filepath.Base(res.SessionFile)); !ok || filepath.Dir(res.SessionFile) != g.sessions {
		t.Fatalf("session file %s", res.SessionFile)
	}
	es := assertSignature(t, res.SessionFile, []string{
		"session",
		`meta {"kind":"prewarm"}`,
		"user open",
		`assistant toolUse [thinking:hmm text:hello call:read{"Path":"/src/a.go"}]`,
		"result read false contents of /src/a.go",
		`assistant toolUse [call:meerkat_read_issue{"summary":"fake summary"}]`,
		"result meerkat_read_issue false ok meerkat_read_issue",
		"assistant stop []",
		"continue keep going",
		`assistant toolUse [call:meerkat_prewarm_ready{"summary":"fake summary"}]`,
		"result meerkat_prewarm_ready false ok meerkat_prewarm_ready",
		"assistant aborted []",
	})
	if es[0].ID != res.SessionID || es[0].ParentSession != "" {
		t.Fatalf("header %+v", es[0])
	}
	final := es[7].Message
	if *final.Usage != (agentrpc.Usage{Input: 100, Output: 10, CacheRead: 1000, CacheWrite: 50, TotalTokens: 1163}) || final.Model != "gemini-4-neon" {
		t.Fatalf("turn usage %+v model %s", final.Usage, final.Model)
	}
	if completionTurn := es[len(es)-1].Message; completionTurn.Usage == nil || completionTurn.Usage.Input != 200 || completionTurn.Usage.CacheRead != 1000 {
		t.Fatalf("the completion turn's usage is lost: %+v", completionTurn.Usage)
	}
	if !fakeacp.ConversationExists(g.data, res.SessionID) {
		t.Fatal("a fresh session's conversation must stay in the store for later forks")
	}
	if want := []string{`meerkat_read_issue {"summary":"fake summary"}`, `meerkat_prewarm_ready {"summary":"fake summary"}`}; !slices.Equal(g.calls, want) {
		t.Fatalf("handler calls %v", g.calls)
	}
}

func TestForkLoadsAVacuumedCopyAndRemovesItOnExit(t *testing.T) {
	g := newRig(t, false)
	prewarm := mustRun(t, g, g.spec("text:prewarm answer,mcp:meerkat_prewarm_ready"))

	spec := g.spec("recall,mcp:meerkat_return_facts")
	spec.ForkFrom = prewarm.SessionFile
	spec.Meta = json.RawMessage(`{"kind":"lookup"}`)
	fork := mustRun(t, g, spec)

	if fork.SessionID == prewarm.SessionID || fork.ToolName != "meerkat_return_facts" {
		t.Fatalf("fork result %+v", fork)
	}
	es := assertSignature(t, fork.SessionFile, []string{
		"session",
		`meta {"kind":"prewarm"}`,
		`meta {"kind":"lookup"}`,
		"user open",
		`assistant toolUse [text:recall open/open call:meerkat_return_facts{"summary":"fake summary"}]`,
		"result meerkat_return_facts false ok meerkat_return_facts",
		"assistant aborted []",
	})
	if es[0].ParentSession != prewarm.SessionID {
		t.Fatalf("fork parentSession = %q, want %q", es[0].ParentSession, prewarm.SessionID)
	}
	header, _ := time.Parse(time.RFC3339Nano, es[0].Timestamp)
	if parentMeta, _ := time.Parse(time.RFC3339Nano, es[1].Timestamp); !parentMeta.Before(header) {
		t.Fatalf("the parent's meta keeps its own time (%s) before the fork header (%s)", es[1].Timestamp, es[0].Timestamp)
	}
	info, err := agentrpc.ReadSession(fork.SessionFile)
	if err != nil || string(info.Meta) != `{"kind":"lookup"}` {
		t.Fatalf("ReadSession meta = %s, %v", info.Meta, err)
	}

	store := fakeacp.Store(g.data)
	for _, p := range []string{
		filepath.Join(store, "conversations", fork.SessionID+".db"),
		filepath.Join(store, "brain", fork.SessionID),
		filepath.Join(store, "annotations", fork.SessionID+".pbtxt"),
	} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s survived the fork's exit (%v)", p, err)
		}
	}
	if cascade, err := fakeacp.CascadeID(g.data, prewarm.SessionID); err != nil || cascade != prewarm.SessionID {
		t.Fatalf("the parent conversation changed: cascade %q, %v", cascade, err)
	}
}

func parentWithoutConversation(t *testing.T, g *rig, summary string) string {
	t.Helper()
	path := filepath.Join(g.sessions, "parent.jsonl")
	w, err := agentrpc.CreateJSONL(path, agentrpc.Header{ID: "11111111-2222-3333-4444-555555555555", Cwd: g.cwd})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if err := w.Meta(json.RawMessage(`{"kind":"prewarm","prewarm":"p1"}`)); err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]string{"summary": summary})
	if err := w.Assistant(agentrpc.AssistantMessage{Content: []agentrpc.Part{agentrpc.ToolCallPart("c1", "meerkat_prewarm_ready", args)}, StopReason: "toolUse"}); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestForkWithoutTheParentConversationFailsLoudByDefault(t *testing.T) {
	g := newRig(t, false)
	spec := g.spec("mcp:meerkat_return_facts")
	spec.ForkFrom = parentWithoutConversation(t, g, "s")
	_, err := run(t, g, spec)
	if reason := failureReason(t, err); !strings.Contains(reason, "agy fork of 11111111-2222-3333-4444-555555555555 failed") {
		t.Fatalf("reason = %q", reason)
	}
	if len(g.calls) != 0 {
		t.Fatalf("a failed fork must not run the session, calls %v", g.calls)
	}
}

func TestSummaryFallbackIsOptInAndMarksSummaryFallback(t *testing.T) {
	g := newRig(t, true)
	spec := g.spec("recall,mcp:meerkat_return_facts")
	spec.ForkFrom = parentWithoutConversation(t, g, "the prewarm read the repo")
	spec.Meta = json.RawMessage(`{"kind":"lookup"}`)
	res := mustRun(t, g, spec)
	es := entries(t, res.SessionFile)
	if es[0].ParentSession != "11111111-2222-3333-4444-555555555555" {
		t.Fatalf("header %+v", es[0])
	}
	info, err := agentrpc.ReadSession(res.SessionFile)
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	_ = json.Unmarshal(info.Meta, &meta)
	if meta["summaryFallback"] != true || meta["kind"] != "lookup" || len(meta) != 2 {
		t.Fatalf("meta = %s", info.Meta)
	}
	opening := signature(es)[3]
	if !strings.HasPrefix(opening, "user The conversation this session continues could not be restored") || !strings.Contains(opening, "the prewarm read the repo") || !strings.HasSuffix(opening, "\n\nopen") {
		t.Fatalf("opening = %q", opening)
	}
}

func TestModelAndEffortSelection(t *testing.T) {
	cases := []struct {
		mode, model, want, wantModel string
	}{
		{"config", "agy/gemini-4-pro", "model gemini-4-pro medium", "gemini-4-pro"},
		{"config", "agy/gemini-4-neon:high", "model gemini-4-neon high", "gemini-4-neon"},
		{"suffixed", "agy/gemini-4-neon:high", "model gemini-4-neon-high", "gemini-4-neon-high"},
		{"legacy", "agy/gemini-4-neon:high", "model gemini-4-neon-high", "gemini-4-neon-high"},
		{"legacy", "agy/gemini-4-pro", "model gemini-4-pro", "gemini-4-pro"},
	}
	g := newRig(t, false)
	for _, c := range cases {
		t.Run(c.mode+" "+c.model, func(t *testing.T) {
			spec := g.spec("model,mcp:meerkat_prewarm_ready", "FAKE_ACP_MODEL_MODE="+c.mode)
			spec.Model = c.model
			res := mustRun(t, g, spec)
			es := entries(t, res.SessionFile)
			msg := es[3].Message
			if msg == nil || msg.Content[0].Text != c.want || msg.Model != c.wantModel {
				t.Fatalf("assistant %+v", signature(es)[3:])
			}
		})
	}
	for _, c := range []struct{ mode, model, want string }{
		{"config", "agy/gemini-9", "agy model gemini-9 is not offered"},
		{"config", "agy/gemini-4-neon:turbo", "agy model gemini-4-neon has no turbo effort option"},
		{"legacy", "agy/gemini-4-pro:high", "agy model gemini-4-pro-high is not offered"},
		{"config", "gemini-4-pro", "is not an agy/ model"},
	} {
		spec := g.spec("mcp:meerkat_prewarm_ready", "FAKE_ACP_MODEL_MODE="+c.mode)
		spec.Model = c.model
		_, err := run(t, g, spec)
		if reason := failureReason(t, err); !strings.Contains(reason, c.want) {
			t.Fatalf("%s %s: reason %q, want %q", c.mode, c.model, reason, c.want)
		}
	}
}

func TestContinueLimitEndsAnIncompleteSession(t *testing.T) {
	g := newRig(t, false)
	res, err := run(t, g, g.spec("text:a|text:b|text:c|mcp:meerkat_prewarm_ready"))
	if reason := failureReason(t, err); reason != "continue limit reached" {
		t.Fatalf("reason %q result %+v", reason, res)
	}
	files, _ := filepath.Glob(filepath.Join(g.sessions, "*.jsonl"))
	if len(files) != 1 {
		t.Fatalf("session files %v", files)
	}
	assertSignature(t, files[0], []string{
		"session", `meta {"kind":"prewarm"}`, "user open",
		"assistant stop [text:a]", "continue keep going",
		"assistant stop [text:b]", "continue keep going",
		"assistant stop [text:c]",
	})
}

func TestQuotaNoticeEndsTheSessionWithA429Error(t *testing.T) {
	g := newRig(t, false)
	_, err := run(t, g, g.spec("text:partial,notice429"))
	reason := failureReason(t, err)
	if !strings.Contains(reason, "429") || !strings.Contains(reason, "RESOURCE_EXHAUSTED") {
		t.Fatalf("reason %q", reason)
	}
	files, _ := filepath.Glob(filepath.Join(g.sessions, "*.jsonl"))
	assertSignature(t, files[0], []string{
		"session", `meta {"kind":"prewarm"}`, "user open",
		"assistant error [text:partial] error=429 RESOURCE_EXHAUSTED: Quota reached for model, retry later",
	})
}

func TestAuthErrorsFailTheSession(t *testing.T) {
	g := newRig(t, false)
	_, err := run(t, g, g.spec("mcp:meerkat_prewarm_ready", "FAKE_ACP_AUTH=missing"))
	if reason := failureReason(t, err); reason != "agy authentication required: Authentication required" {
		t.Fatalf("session/new reason %q", reason)
	}
	_, err = run(t, g, g.spec("text:x,authfail"))
	if reason := failureReason(t, err); reason != "agy authentication required: Authentication required: sign in to Antigravity" {
		t.Fatalf("session/prompt reason %q", reason)
	}
	files, _ := filepath.Glob(filepath.Join(g.sessions, "*.jsonl"))
	assertSignature(t, files[0], []string{
		"session", `meta {"kind":"prewarm"}`, "user open",
		"assistant error [text:x] error=agy authentication required: Authentication required: sign in to Antigravity",
	})
}

func TestPermissionRequestsFollowTheSessionPolicy(t *testing.T) {
	g := newRig(t, false)
	res := mustRun(t, g, g.spec("perm:read_file,perm:run_command,perm:mcp_meerkat_meerkat_read_issue,perm:mcp_meerkat_meerkat_unknown,mcp:meerkat_prewarm_ready"))
	es := entries(t, res.SessionFile)
	if got := signature(es)[3]; got != `assistant toolUse [text:permission read_file selected yespermission run_command selected nopermission mcp_meerkat_meerkat_read_issue selected yespermission mcp_meerkat_meerkat_unknown selected no call:meerkat_prewarm_ready{"summary":"fake summary"}]` {
		t.Fatalf("permission outcomes %s", got)
	}

	spec := g.spec("perm:read_file,mcp:meerkat_prewarm_ready")
	spec.Tools = nil
	res = mustRun(t, g, spec)
	if got := signature(entries(t, res.SessionFile))[3]; !strings.HasPrefix(got, "assistant toolUse [text:permission read_file selected no ") {
		t.Fatalf("read without the read tool: %s", got)
	}
}

func TestOutOfPolicyToolCallCancelsTheTurn(t *testing.T) {
	g := newRig(t, false)
	res := mustRun(t, g, g.spec("bash:rm -rf /tmp/x|mcp:meerkat_prewarm_ready"))
	assertSignature(t, res.SessionFile, []string{
		"session", `meta {"kind":"prewarm"}`, "user open",
		`assistant toolUse [call:run_command{"CommandLine":"rm -rf /tmp/x"}]`,
		"result run_command true run_command is outside this session's tool policy; meerkat cancelled the turn",
		"assistant aborted []",
		"continue keep going",
		`assistant toolUse [call:meerkat_prewarm_ready{"summary":"fake summary"}]`,
		"result meerkat_prewarm_ready false ok meerkat_prewarm_ready",
		"assistant aborted []",
	})
}

func TestToolResultsArriveOnceWhateverOrderMCPAndACPUse(t *testing.T) {
	g := newRig(t, false)
	res := mustRun(t, g, g.spec("mcpfirst:meerkat_fail,mcp:meerkat_prewarm_ready"))
	assertSignature(t, res.SessionFile, []string{
		"session", `meta {"kind":"prewarm"}`, "user open",
		`assistant toolUse [call:meerkat_fail{"summary":"fake summary"}]`,
		"result meerkat_fail true tool refused",
		`assistant toolUse [call:meerkat_prewarm_ready{"summary":"fake summary"}]`,
		"result meerkat_prewarm_ready false ok meerkat_prewarm_ready",
		"assistant aborted []",
	})

	res = mustRun(t, g, g.spec("text:before,mcpsilent:meerkat_read_issue|mcp:meerkat_prewarm_ready"))
	assertSignature(t, res.SessionFile, []string{
		"session", `meta {"kind":"prewarm"}`, "user open",
		`assistant toolUse [text:before call:meerkat_read_issue{"summary":"fake summary"}]`,
		"result meerkat_read_issue false ok meerkat_read_issue",
		"assistant stop []",
		"continue keep going",
		`assistant toolUse [call:meerkat_prewarm_ready{"summary":"fake summary"}]`,
		"result meerkat_prewarm_ready false ok meerkat_prewarm_ready",
		"assistant aborted []",
	})
}

func TestCancellationAndTimeout(t *testing.T) {
	g := newRig(t, false)
	prewarm := mustRun(t, g, g.spec("mcp:meerkat_prewarm_ready"))

	ctx, cancel := context.WithCancel(context.Background())
	spec := g.spec("hang")
	spec.ForkFrom = prewarm.SessionFile
	var forkID string
	spec.OnReady = func(id, _ string) {
		forkID = id
		time.AfterFunc(300*time.Millisecond, cancel)
	}
	started := time.Now()
	_, err := g.r.Run(ctx, spec)
	if reason := failureReason(t, err); reason != "context canceled" || time.Since(started) > 15*time.Second {
		t.Fatalf("reason %q after %s", reason, time.Since(started))
	}
	if !fakeacp.ConversationExists(g.data, forkID) {
		t.Fatal("an interrupted fork keeps its conversation so it can be resumed")
	}

	spec = g.spec("hang")
	spec.ForkFrom = prewarm.SessionFile
	spec.MaxDuration = 1500 * time.Millisecond
	spec.OnReady = func(id, _ string) { forkID = id }
	_, err = run(t, g, spec)
	if reason := failureReason(t, err); reason != "session timeout after 1.5s" {
		t.Fatalf("timeout reason %q", reason)
	}
	if fakeacp.ConversationExists(g.data, forkID) {
		t.Fatal("a timed-out fork is removed like any other finished fork")
	}
}

func TestAgyExitingEarlyCarriesItsStderr(t *testing.T) {
	g := newRig(t, false)
	_, err := run(t, g, g.spec("text:x,exit"))
	if reason := failureReason(t, err); !strings.HasPrefix(reason, "agy exited before a completion tool [meerkat_prewarm_ready meerkat_return_facts] succeeded: ") ||
		!strings.Contains(reason, "fakeacp: exiting mid-turn as planned") {
		t.Fatalf("reason %q", reason)
	}
	_, err = run(t, g, g.spec("", "FAKE_ACP_STARTUP=crash"))
	if reason := failureReason(t, err); !strings.Contains(reason, "crashing at startup as planned") {
		t.Fatalf("startup crash reason %q", reason)
	}
}

func TestToolSchemasAreTheSameForEverySession(t *testing.T) {
	g := newRig(t, false)
	first := mustRun(t, g, g.spec("tools,mcp:meerkat_prewarm_ready"))
	spec := g.spec("tools,mcp:meerkat_return_facts")
	spec.ForkFrom = first.SessionFile
	second := mustRun(t, g, spec)
	a, b := signature(entries(t, first.SessionFile))[3], signature(entries(t, second.SessionFile))[4]
	tools := "text:tools meerkat_read_issue/meerkat_prewarm_ready/meerkat_return_facts/meerkat_fail"
	if !strings.Contains(a, tools) || !strings.Contains(b, tools) {
		t.Fatalf("tool lists %q %q", a, b)
	}
}
