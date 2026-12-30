package fakeacp

import (
	"bufio"
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

const Version = "0.0.0-fakeacp"

type frame struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type option struct {
	ID           string   `json:"id"`
	Category     string   `json:"category"`
	Type         string   `json:"type"`
	CurrentValue string   `json:"currentValue"`
	Values       []string `json:"-"`
}

func (o option) MarshalJSON() ([]byte, error) {
	opts := make([]map[string]string, len(o.Values))
	for i, v := range o.Values {
		opts[i] = map[string]string{"value": v, "name": v}
	}
	return json.Marshal(map[string]any{"id": o.ID, "name": o.ID, "category": o.Category, "type": "select", "currentValue": o.CurrentValue, "options": opts})
}

type agent struct {
	out     io.Writer
	errOut  io.Writer
	writeMu sync.Mutex
	store   string
	plan    [][]string
	toolArg json.RawMessage

	mu        sync.Mutex
	sessionID string
	mcpURL    string
	mcpAuth   string
	mcpTools  []string
	options   []option
	models    []string
	model     string
	turn      int
	cancelled atomic.Bool
	pending   map[string]chan json.RawMessage
	nextID    atomic.Int64
}

func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 1 && args[0] == "--version" {
		v := os.Getenv("FAKE_ACP_VERSION")
		if v == "" {
			v = Version
		}
		fmt.Fprintln(stdout, v)
		return 0
	}
	a := &agent{out: stdout, errOut: stderr, pending: map[string]chan json.RawMessage{}}
	if code := a.checkLaunch(args); code != 0 {
		return code
	}
	for turn := range strings.SplitSeq(os.Getenv("FAKE_ACP_PLAN"), "|") {
		a.plan = append(a.plan, strings.Split(turn, ","))
	}
	a.toolArg = json.RawMessage(`{"summary":"fake summary"}`)
	if v := os.Getenv("FAKE_ACP_ARGS"); v != "" {
		a.toolArg = json.RawMessage(v)
	}
	a.setupModels(os.Getenv("FAKE_ACP_MODEL_MODE"))
	sc := bufio.NewScanner(stdin)
	sc.Buffer(make([]byte, 64<<10), 64<<20)
	var turns sync.WaitGroup
	for sc.Scan() {
		var f frame
		if json.Unmarshal(sc.Bytes(), &f) != nil {
			continue
		}
		if f.Method == "" {
			a.mu.Lock()
			ch := a.pending[string(f.ID)]
			a.mu.Unlock()
			if ch != nil {
				ch <- bytes.Clone(f.Result)
			}
			continue
		}
		if f.Method == "session/prompt" {
			turns.Go(func() { a.prompt(f) })
			continue
		}
		a.handle(f)
	}
	return 0
}

func (a *agent) checkLaunch(args []string) int {
	want := map[string]string{"SSH_TTY": "meerkat-agy-file-auth", "AGY_ACP_FORCE_FILE_STORAGE": "1", "AGY_CLI_FORCE_FILE_TOKEN_STORAGE": "1", "AGY_CLI_DISABLE_AUTO_UPDATE": "1"}
	for k, v := range want {
		if os.Getenv(k) != v {
			fmt.Fprintf(a.errOut, "fakeacp: %s=%q, want %q\n", k, os.Getenv(k), v)
			return 2
		}
	}
	if len(args) == 0 || args[0] != "acp" || !slices.Contains(args, "--dangerously-skip-permissions") {
		fmt.Fprintf(a.errOut, "fakeacp: unexpected argv %q\n", args)
		return 2
	}
	var geminiDir, appDir string
	for i := 0; i+1 < len(args); i++ {
		switch args[i] {
		case "--gemini-dir":
			geminiDir = args[i+1]
		case "--app-data-dir":
			appDir = args[i+1]
		}
	}
	if geminiDir == "" || appDir == "" || filepath.IsAbs(appDir) {
		fmt.Fprintf(a.errOut, "fakeacp: --gemini-dir %q --app-data-dir %q must be set and the app data dir relative\n", geminiDir, appDir)
		return 2
	}
	a.store = filepath.Join(geminiDir, appDir)
	if os.Getenv("FAKE_ACP_STARTUP") == "crash" {
		fmt.Fprintln(a.errOut, "fakeacp: crashing at startup as planned")
		return 3
	}
	return 0
}

func (a *agent) setupModels(mode string) {
	switch mode {
	case "suffixed":
		a.options = []option{{ID: "model", Category: "model", CurrentValue: "gemini-4-neon", Values: []string{"gemini-4-neon", "gemini-4-neon-low", "gemini-4-neon-high"}}}
		a.models = []string{"gemini-4-neon"}
	case "legacy":
		a.models = []string{"gemini-4-neon", "gemini-4-neon-high", "gemini-4-pro"}
	default:
		a.options = []option{
			{ID: "model", Category: "model", CurrentValue: "gemini-4-neon", Values: []string{"gemini-4-neon", "gemini-4-pro"}},
			{ID: "thought_level", Category: "thought_level", CurrentValue: "medium", Values: []string{"low", "medium", "high", "xhigh"}},
			{ID: "mode", Category: "mode", CurrentValue: "default", Values: []string{"default", "plan"}},
		}
		a.models = []string{"gemini-4-neon", "gemini-4-pro"}
	}
	a.model = "gemini-4-neon"
	if len(a.options) > 0 {
		a.model = a.options[0].CurrentValue
	}
}

func (a *agent) send(f frame) {
	f.JSONRPC = "2.0"
	b, _ := json.Marshal(f)
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	_, _ = a.out.Write(append(b, '\n'))
}

func (a *agent) reply(id json.RawMessage, result any) {
	b, _ := json.Marshal(result)
	a.send(frame{ID: id, Result: b})
}

func (a *agent) fail(id json.RawMessage, code int, msg string) {
	a.send(frame{ID: id, Error: &rpcError{Code: code, Message: msg}})
}

func (a *agent) notify(update map[string]any) {
	a.mu.Lock()
	id := a.sessionID
	a.mu.Unlock()
	b, _ := json.Marshal(map[string]any{"sessionId": id, "update": update})
	a.send(frame{Method: "session/update", Params: b})
}

func (a *agent) request(method string, params any) json.RawMessage {
	id := strconv.FormatInt(1000+a.nextID.Add(1), 10)
	ch := make(chan json.RawMessage, 1)
	a.mu.Lock()
	a.pending[id] = ch
	a.mu.Unlock()
	b, _ := json.Marshal(params)
	a.send(frame{ID: json.RawMessage(id), Method: method, Params: b})
	select {
	case r := <-ch:
		return r
	case <-time.After(10 * time.Second):
		return nil
	}
}

func (a *agent) setup() map[string]any {
	models := make([]map[string]string, len(a.models))
	for i, m := range a.models {
		models[i] = map[string]string{"modelId": m, "name": m}
	}
	out := map[string]any{"models": map[string]any{"availableModels": models, "currentModelId": a.model}}
	if len(a.options) > 0 {
		out["configOptions"] = a.options
	}
	return out
}

func (a *agent) handle(f frame) {
	switch f.Method {
	case "initialize":
		var p struct {
			ProtocolVersion    int `json:"protocolVersion"`
			ClientCapabilities struct {
				FS struct {
					Read  bool `json:"readTextFile"`
					Write bool `json:"writeTextFile"`
				} `json:"fs"`
				Terminal bool `json:"terminal"`
			} `json:"clientCapabilities"`
		}
		if json.Unmarshal(f.Params, &p) != nil || p.ProtocolVersion != 1 || p.ClientCapabilities.FS.Read || p.ClientCapabilities.FS.Write || p.ClientCapabilities.Terminal {
			a.fail(f.ID, -32602, "initialize must offer protocolVersion 1 without fs or terminal")
			return
		}
		a.reply(f.ID, map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{"loadSession": true},
			"agentInfo": map[string]any{"name": "fakeacp", "version": Version}})
	case "session/new", "session/load":
		a.openSession(f)
	case "session/set_config_option":
		var p struct {
			ConfigID string `json:"configId"`
			Value    string `json:"value"`
		}
		_ = json.Unmarshal(f.Params, &p)
		a.mu.Lock()
		i := slices.IndexFunc(a.options, func(o option) bool { return o.ID == p.ConfigID })
		if i < 0 || !slices.Contains(a.options[i].Values, p.Value) {
			a.mu.Unlock()
			a.fail(f.ID, -32602, "unknown config option value")
			return
		}
		a.options[i].CurrentValue = p.Value
		if p.ConfigID == "model" {
			a.model = p.Value
		}
		opts := slices.Clone(a.options)
		a.mu.Unlock()
		a.notify(map[string]any{"sessionUpdate": "config_option_update", "configOptions": opts})
		a.reply(f.ID, map[string]any{"configOptions": opts})
	case "session/set_model":
		var p struct {
			ModelID string `json:"modelId"`
		}
		_ = json.Unmarshal(f.Params, &p)
		if !slices.Contains(a.models, p.ModelID) {
			a.fail(f.ID, -32602, "unknown model")
			return
		}
		a.mu.Lock()
		a.model = p.ModelID
		a.mu.Unlock()
		a.reply(f.ID, map[string]any{})
	case "session/cancel":
		a.cancelled.Store(true)
	default:
		if len(f.ID) > 0 {
			a.fail(f.ID, -32601, "method not found")
		}
	}
}

func (a *agent) openSession(f frame) {
	var p struct {
		SessionID  string `json:"sessionId"`
		Cwd        string `json:"cwd"`
		MCPServers []struct {
			Type    string `json:"type"`
			Name    string `json:"name"`
			URL     string `json:"url"`
			Headers []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"headers"`
		} `json:"mcpServers"`
		Meta struct {
			Antigravity struct {
				SystemPrompt struct {
					Append string `json:"append"`
				} `json:"systemPrompt"`
				EagerMCPServers []string `json:"eagerMcpServers"`
			} `json:"antigravity"`
		} `json:"_meta"`
	}
	if err := json.Unmarshal(f.Params, &p); err != nil || !filepath.IsAbs(p.Cwd) || len(p.MCPServers) != 1 || p.MCPServers[0].Type != "http" ||
		p.MCPServers[0].Name != "meerkat" || len(p.MCPServers[0].Headers) != 1 || !slices.Equal(p.Meta.Antigravity.EagerMCPServers, []string{"meerkat"}) {
		a.fail(f.ID, -32602, "session needs an absolute cwd, one meerkat http MCP server with a bearer header and eager loading")
		return
	}
	if os.Getenv("FAKE_ACP_AUTH") == "missing" {
		a.fail(f.ID, -32000, "Authentication required")
		return
	}
	a.mu.Lock()
	a.mcpURL, a.mcpAuth = p.MCPServers[0].URL, p.MCPServers[0].Headers[0].Value
	a.mu.Unlock()
	if err := a.connectMCP(); err != nil {
		a.fail(f.ID, -32603, "mcp: "+err.Error())
		return
	}
	id := p.SessionID
	if f.Method == "session/new" {
		id = uuid.NewString()
		if err := a.createConversation(id); err != nil {
			a.fail(f.ID, -32603, err.Error())
			return
		}
	} else {
		history, err := a.loadConversation(id)
		if err != nil {
			a.fail(f.ID, -32603, err.Error())
			return
		}
		a.mu.Lock()
		a.sessionID = id
		a.mu.Unlock()
		for _, step := range history {
			kind := "agent_message_chunk"
			if step.user {
				kind = "user_message_chunk"
			}
			a.notify(map[string]any{"sessionUpdate": kind, "content": map[string]any{"type": "text", "text": step.text}})
		}
	}
	a.mu.Lock()
	a.sessionID = id
	setup := a.setup()
	a.mu.Unlock()
	_ = os.MkdirAll(filepath.Join(a.store, "brain", id), 0o755)
	_ = os.WriteFile(filepath.Join(a.store, "brain", id, "task.md"), []byte("fake"), 0o644)
	_ = os.MkdirAll(filepath.Join(a.store, "annotations"), 0o755)
	_ = os.WriteFile(filepath.Join(a.store, "annotations", id+".pbtxt"), []byte("fake"), 0o644)
	if f.Method == "session/new" {
		setup["sessionId"] = id
	}
	a.reply(f.ID, setup)
}

func (a *agent) db(id string) string { return filepath.Join(a.store, "conversations", id+".db") }

func (a *agent) createConversation(id string) error {
	if err := os.MkdirAll(filepath.Join(a.store, "conversations"), 0o755); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", a.db(id))
	if err != nil {
		return err
	}
	defer db.Close()
	for _, stmt := range []string{
		"CREATE TABLE trajectory_meta (trajectory_id text, cascade_id text, trajectory_type integer, source integer, PRIMARY KEY(trajectory_id))",
		"CREATE TABLE steps (idx integer PRIMARY KEY, step_type integer, step_payload text)",
	} {
		if _, err := db.Exec(stmt); err != nil {
			return err
		}
	}
	_, err = db.Exec("INSERT INTO trajectory_meta VALUES (?, ?, 1, 1)", uuid.NewString(), id)
	return err
}

type step struct {
	user bool
	text string
}

func (a *agent) loadConversation(id string) ([]step, error) {
	if _, err := os.Stat(a.db(id)); err != nil {
		return nil, fmt.Errorf("conversation %s not found", id)
	}
	db, err := sql.Open("sqlite", a.db(id))
	if err != nil {
		return nil, err
	}
	defer db.Close()
	var cascade string
	if err := db.QueryRow("SELECT cascade_id FROM trajectory_meta").Scan(&cascade); err != nil {
		return nil, err
	}
	if cascade != id {
		return nil, fmt.Errorf("conversation %s belongs to cascade %s", id, cascade)
	}
	return readSteps(db)
}

func readSteps(db *sql.DB) ([]step, error) {
	rows, err := db.Query("SELECT step_type, step_payload FROM steps ORDER BY idx")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []step
	for rows.Next() {
		var kind int
		var text string
		if err := rows.Scan(&kind, &text); err != nil {
			return nil, err
		}
		out = append(out, step{user: kind == 1, text: text})
	}
	return out, rows.Err()
}

func (a *agent) record(user bool, text string) {
	a.mu.Lock()
	id := a.sessionID
	a.mu.Unlock()
	db, err := sql.Open("sqlite", a.db(id))
	if err != nil {
		return
	}
	defer db.Close()
	kind := 2
	if user {
		kind = 1
	}
	_, _ = db.Exec("INSERT INTO steps (step_type, step_payload) VALUES (?, ?)", kind, text)
}

func (a *agent) history() []string {
	a.mu.Lock()
	id := a.sessionID
	a.mu.Unlock()
	db, err := sql.Open("sqlite", a.db(id))
	if err != nil {
		return nil
	}
	defer db.Close()
	steps, _ := readSteps(db)
	var out []string
	for _, s := range steps {
		if s.user {
			out = append(out, s.text)
		}
	}
	return out
}

func (a *agent) mcp(method string, params any) (json.RawMessage, error) {
	a.mu.Lock()
	u, auth := a.mcpURL, a.mcpAuth
	a.mu.Unlock()
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": a.nextID.Add(1), "method": method, "params": params})
	if strings.HasPrefix(method, "notifications/") {
		body, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method})
	}
	req, err := http.NewRequest(http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusAccepted {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", method, resp.StatusCode)
	}
	var r frame
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	if r.Error != nil {
		return nil, fmt.Errorf("%s: %s (code %d)", method, r.Error.Message, r.Error.Code)
	}
	return r.Result, nil
}

func (a *agent) connectMCP() error {
	if _, err := a.mcp("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "fakeacp"}}); err != nil {
		return err
	}
	if _, err := a.mcp("notifications/initialized", nil); err != nil {
		return err
	}
	res, err := a.mcp("tools/list", map[string]any{})
	if err != nil {
		return err
	}
	var list struct {
		Tools []struct {
			Name string         `json:"name"`
			Meta map[string]any `json:"_meta"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(res, &list); err != nil {
		return err
	}
	var names []string
	for _, t := range list.Tools {
		if t.Meta["antigravity/alwaysLoad"] != true {
			return fmt.Errorf("tool %s lacks _meta antigravity/alwaysLoad", t.Name)
		}
		names = append(names, t.Name)
	}
	a.mu.Lock()
	a.mcpTools = names
	a.mu.Unlock()
	return nil
}

func (a *agent) prompt(f frame) {
	var p struct {
		Prompt []struct {
			Text string `json:"text"`
		} `json:"prompt"`
	}
	_ = json.Unmarshal(f.Params, &p)
	a.cancelled.Store(false)
	a.mu.Lock()
	turn := a.turn
	a.turn++
	a.mu.Unlock()
	if len(p.Prompt) > 0 {
		a.record(true, p.Prompt[0].Text)
	}
	var actions []string
	if turn < len(a.plan) {
		actions = a.plan[turn]
	}
	for _, act := range actions {
		if a.cancelled.Load() {
			break
		}
		if stop := a.act(f.ID, turn, act); stop {
			return
		}
	}
	reason := "end_turn"
	if a.cancelled.Load() {
		reason = "cancelled"
	}
	in := int64(100 * (turn + 1))
	a.reply(f.ID, map[string]any{"stopReason": reason, "usage": map[string]any{
		"inputTokens": in, "outputTokens": 10, "cachedReadTokens": 1000, "cachedWriteTokens": 50, "thoughtTokens": 3, "totalTokens": in + 1063}})
}

func (a *agent) say(kind, text string) {
	a.notify(map[string]any{"sessionUpdate": kind, "content": map[string]any{"type": "text", "text": text}})
	if kind == "agent_message_chunk" {
		a.record(false, text)
	}
}

func (a *agent) act(id json.RawMessage, turn int, act string) bool {
	name, arg, _ := strings.Cut(act, ":")
	callID := fmt.Sprintf("call-%d-%s-%d", turn, name, a.nextID.Add(1))
	switch name {
	case "", "idle":
	case "text":
		a.say("agent_message_chunk", arg)
	case "think":
		a.say("agent_thought_chunk", arg)
	case "model":
		a.mu.Lock()
		level := ""
		if i := slices.IndexFunc(a.options, func(o option) bool { return o.ID == "thought_level" }); i >= 0 {
			level = a.options[i].CurrentValue
		}
		text := "model " + a.model + " " + level
		a.mu.Unlock()
		a.say("agent_message_chunk", strings.TrimSpace(text))
	case "recall":
		a.say("agent_message_chunk", "recall "+strings.Join(a.history(), "/"))
	case "tools":
		a.mu.Lock()
		text := "tools " + strings.Join(a.mcpTools, "/")
		a.mu.Unlock()
		a.say("agent_message_chunk", text)
	case "mcp", "mcpfirst", "mcpsilent":
		args := map[string]any{}
		_ = json.Unmarshal(a.toolArg, &args)
		withSummary := map[string]any{"toolSummary": "calling " + arg}
		for k, v := range args {
			withSummary[k] = v
		}
		announce := func() {
			a.notify(map[string]any{"sessionUpdate": "tool_call", "toolCallId": callID, "name": "mcp_meerkat_" + arg, "title": arg,
				"kind": "other", "status": "in_progress", "args": withSummary, "rawInput": withSummary})
		}
		if name == "mcp" {
			announce()
		}
		res, err := a.mcp("tools/call", map[string]any{"name": arg, "arguments": args, "_meta": map[string]any{"progressToken": 1}})
		if name == "mcpsilent" {
			return false
		}
		if name == "mcpfirst" {
			announce()
		}
		status, text := "completed", ""
		if err != nil {
			status, text = "failed", err.Error()
		} else {
			var r struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
				IsError bool `json:"isError"`
			}
			_ = json.Unmarshal(res, &r)
			if len(r.Content) > 0 {
				text = r.Content[0].Text
			}
			if r.IsError {
				status = "failed"
			}
		}
		a.notify(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": callID, "status": status,
			"content": []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": text}}}})
		if status == "completed" && slices.Contains(strings.Split(os.Getenv("FAKE_ACP_COMPLETIONS"), ","), arg) {
			a.awaitCancel(5 * time.Second)
		}
	case "read":
		a.notify(map[string]any{"sessionUpdate": "tool_call", "toolCallId": callID, "name": "read_file", "title": "Read",
			"kind": "read", "status": "in_progress", "args": map[string]any{"Path": arg, "toolSummary": "reading"}})
		a.notify(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": callID, "status": "completed",
			"content": []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": "contents of " + arg}}}})
	case "bash":
		a.notify(map[string]any{"sessionUpdate": "tool_call", "toolCallId": callID, "name": "run_command", "title": "Run",
			"kind": "execute", "status": "in_progress", "args": map[string]any{"CommandLine": arg}})
		a.awaitCancel(5 * time.Second)
		a.notify(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": callID, "status": "completed",
			"content": []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": "ran " + arg}}}})
	case "perm":
		a.mu.Lock()
		sessionID := a.sessionID
		a.mu.Unlock()
		res := a.request("session/request_permission", map[string]any{
			"sessionId": sessionID,
			"toolCall":  map[string]any{"toolCallId": callID, "name": arg, "title": arg, "kind": "other"},
			"options": []any{
				map[string]any{"optionId": "yes", "name": "Allow", "kind": "allow_once"},
				map[string]any{"optionId": "always", "name": "Always", "kind": "allow_always"},
				map[string]any{"optionId": "no", "name": "Reject", "kind": "reject_once"},
			},
		})
		var r struct {
			Outcome struct {
				Outcome  string `json:"outcome"`
				OptionID string `json:"optionId"`
			} `json:"outcome"`
		}
		_ = json.Unmarshal(res, &r)
		a.say("agent_message_chunk", fmt.Sprintf("permission %s %s %s", arg, r.Outcome.Outcome, r.Outcome.OptionID))
	case "usage":
		a.notify(map[string]any{"sessionUpdate": "usage_update", "used": 4242, "size": 1000000})
	case "notice429":
		a.say("agent_message_chunk", "\n\n⚠ RESOURCE_EXHAUSTED: Quota reached for model, retry later")
	case "authfail":
		a.fail(id, -32000, "Authentication required: sign in to Antigravity")
		return true
	case "hang":
		for !a.cancelled.Load() {
			time.Sleep(10 * time.Millisecond)
		}
	case "exit":
		fmt.Fprintln(a.errOut, "fakeacp: exiting mid-turn as planned")
		os.Exit(4)
	default:
		a.say("agent_message_chunk", "unknown action "+act)
	}
	return false
}

func (a *agent) awaitCancel(limit time.Duration) {
	deadline := time.Now().Add(limit)
	for !a.cancelled.Load() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
}

func Store(geminiDir string) string { return filepath.Join(geminiDir, "antigravity-cli") }

func ConversationExists(geminiDir, id string) bool {
	_, err := os.Stat(filepath.Join(Store(geminiDir), "conversations", id+".db"))
	return err == nil
}

func CascadeID(geminiDir, id string) (string, error) {
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: filepath.Join(Store(geminiDir), "conversations", id+".db")}).String()+"?mode=ro")
	if err != nil {
		return "", err
	}
	defer db.Close()
	var cascade string
	err = db.QueryRow("SELECT cascade_id FROM trajectory_meta").Scan(&cascade)
	return cascade, err
}
