package acprpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mouriya-s-lab/meerkat/packages/agentrpc"
)

type Config struct {
	Bin                  string
	DataDir              string
	ReadyTimeout         time.Duration
	ExitGrace            time.Duration
	AllowSummaryFallback bool
	MCPAddr              string
}

type Runner struct {
	cfg Config
	mcp *MCPServer
}

var _ agentrpc.Runner = (*Runner)(nil)

func NewRunner(cfg Config) (*Runner, error) {
	if cfg.Bin == "" {
		cfg.Bin = "agy"
	}
	if cfg.DataDir == "" {
		return nil, errors.New("agy data dir is required")
	}
	dataDir, err := filepath.Abs(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	cfg.DataDir = dataDir
	if cfg.ReadyTimeout <= 0 {
		cfg.ReadyTimeout = 2 * time.Minute
	}
	if cfg.ExitGrace <= 0 {
		cfg.ExitGrace = 10 * time.Second
	}
	mcp, err := NewMCPServer(cfg.MCPAddr)
	if err != nil {
		return nil, fmt.Errorf("meerkat mcp listener: %w", err)
	}
	return &Runner{cfg: cfg, mcp: mcp}, nil
}

func (r *Runner) Close() error { return r.mcp.Close() }

func (r *Runner) MCPURL() string { return r.mcp.URL() }

func (r *Runner) Version(ctx context.Context) (string, error) { return AgentVersion(ctx, r.cfg.Bin) }

func (r *Runner) Run(ctx context.Context, spec agentrpc.SessionSpec) (agentrpc.SessionResult, error) {
	var timeout *agentrpc.SessionFailure
	runCtx := ctx
	if spec.MaxDuration > 0 {
		timeout = &agentrpc.SessionFailure{Reason: fmt.Sprintf("session timeout after %gs", spec.MaxDuration.Seconds())}
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeoutCause(ctx, spec.MaxDuration, timeout)
		defer cancel()
	}
	runCtx, cancel := context.WithCancel(runCtx)
	defer cancel()
	s := &session{r: r, spec: spec, outer: ctx, policy: newPolicy(spec),
		calls: map[string]*call{}, pendingMCP: map[string][]string{}, synthetic: map[string]int{}, completion: map[string]bool{},
		prompts: make(chan promptDone, 1)}
	for _, c := range spec.CompletionTools {
		s.completion[c] = true
	}
	res, err := s.run(runCtx)
	if err != nil && timeout != nil && context.Cause(runCtx) == error(timeout) {
		return agentrpc.SessionResult{}, timeout
	}
	return res, err
}

func failure(reason string) (agentrpc.SessionResult, error) {
	return agentrpc.SessionResult{}, &agentrpc.SessionFailure{Reason: reason}
}

type call struct {
	name     string
	meerkat  bool
	resulted bool
}

type promptUsage struct {
	InputTokens       int64 `json:"inputTokens"`
	OutputTokens      int64 `json:"outputTokens"`
	CachedReadTokens  int64 `json:"cachedReadTokens"`
	CachedWriteTokens int64 `json:"cachedWriteTokens"`
	ThoughtTokens     int64 `json:"thoughtTokens"`
	TotalTokens       int64 `json:"totalTokens"`
}

type promptResult struct {
	StopReason string       `json:"stopReason"`
	Usage      *promptUsage `json:"usage"`
}

type promptDone struct {
	seq uint64
	res promptResult
	err error
}

type session struct {
	r      *Runner
	spec   agentrpc.SessionSpec
	outer  context.Context
	policy policy
	proc   *process
	w      *agentrpc.JSONLWriter
	id     string
	model  string

	replayUntil      uint64
	lastSeq          uint64
	deferred         []toolEvent
	completionResult *agentrpc.SessionResult
	parts            []agentrpc.Part
	calls            map[string]*call
	pendingMCP       map[string][]string
	synthetic        map[string]int
	nextCall         int
	lastUsed         int64
	completion       map[string]bool
	prompts          chan promptDone
}

type initializeResult struct {
	AgentCapabilities struct {
		LoadSession bool `json:"loadSession"`
	} `json:"agentCapabilities"`
	AgentInfo struct {
		Version string `json:"version"`
	} `json:"agentInfo"`
}

func (s *session) run(ctx context.Context) (agentrpc.SessionResult, error) {
	spec, cfg := s.spec, s.r.cfg
	modelID, effort, err := ParseModel(spec.Model)
	if err != nil {
		return failure(err.Error())
	}
	var systemPrompt string
	if spec.SystemPromptFile != "" {
		b, err := os.ReadFile(spec.SystemPromptFile)
		if err != nil {
			return failure(fmt.Sprintf("read system prompt: %v", err))
		}
		systemPrompt = string(b)
	}
	cwd := spec.Cwd
	if cwd == "" {
		if cwd, err = os.Getwd(); err != nil {
			return failure(err.Error())
		}
	}
	if cwd, err = filepath.Abs(cwd); err != nil {
		return failure(err.Error())
	}
	if err := os.MkdirAll(spec.SessionDir, 0o755); err != nil {
		return failure(fmt.Sprintf("session dir: %v", err))
	}

	events := make(chan toolEvent)
	token, detach := s.r.mcp.attach(ctx, spec.Toolset, events)
	defer detach()

	var parent agentrpc.SessionInfo
	var forkID string
	summaryFallback := false
	if spec.ForkFrom != "" {
		if parent, err = agentrpc.ReadSession(spec.ForkFrom); err != nil {
			return failure(fmt.Sprintf("read fork source %s: %v", spec.ForkFrom, err))
		}
		forkID = uuid.NewString()
		if err := snapshotConversation(ctx, cfg.DataDir, parent.ID, forkID); err != nil {
			if !cfg.AllowSummaryFallback {
				return failure(fmt.Sprintf("agy fork of %s failed: %v", parent.ID, err))
			}
			slog.Warn("agy fork failed; falling back to a summary-seeded session", "parent", parent.ID, "err", err)
			forkID, summaryFallback = "", true
		} else {
			defer func() {
				if s.outer.Err() == nil {
					removeConversation(cfg.DataDir, forkID)
				}
			}()
		}
	}

	proc, err := start(cfg.Bin, LaunchArgs(cfg.DataDir), cwd, LaunchEnv(os.Environ(), spec.Env))
	if err != nil {
		return failure(err.Error())
	}
	s.proc = proc
	defer proc.abort()

	readyCtx, cancelReady := context.WithTimeout(ctx, cfg.ReadyTimeout)
	defer cancelReady()
	var init initializeResult
	if err := proc.conn.Call(readyCtx, "initialize", map[string]any{
		"protocolVersion": 1,
		"clientCapabilities": map[string]any{
			"fs":       map[string]any{"readTextFile": false, "writeTextFile": false},
			"terminal": false,
		},
		"clientInfo": map[string]any{"name": "meerkat", "version": "1.0.0"},
	}, &init); err != nil {
		return s.setupFailure(ctx, "initialize", err)
	}

	antigravity := map[string]any{"eagerMcpServers": []string{mcpServerName}, "enabledTools": EnabledTools(spec.Tools, spec.Toolset.Tools)}
	if systemPrompt != "" {
		antigravity["systemPrompt"] = map[string]any{"append": systemPrompt}
	}
	params := map[string]any{
		"cwd": cwd,
		"mcpServers": []any{map[string]any{
			"type": "http", "name": mcpServerName, "url": s.r.mcp.URL(),
			"headers": []any{map[string]any{"name": "Authorization", "value": "Bearer " + token}},
		}},
		"_meta": map[string]any{"antigravity": antigravity},
	}
	var setup sessionSetup
	if forkID != "" {
		if !init.AgentCapabilities.LoadSession {
			return failure("agy does not support session/load, so it cannot fork " + parent.ID)
		}
		params["sessionId"] = forkID
		if s.replayUntil, err = proc.conn.CallSeq(readyCtx, "session/load", params, &setup); err != nil {
			return s.setupFailure(ctx, "session/load", err)
		}
		s.id = forkID
	} else {
		var created struct {
			SessionID string `json:"sessionId"`
			sessionSetup
		}
		if s.replayUntil, err = proc.conn.CallSeq(readyCtx, "session/new", params, &created); err != nil {
			return s.setupFailure(ctx, "session/new", err)
		}
		if created.SessionID == "" {
			return failure("agy session/new returned no sessionId")
		}
		s.id, setup = created.SessionID, created.sessionSetup
	}
	if s.model, err = applyModel(readyCtx, proc.conn, s.id, setup, modelID, effort); err != nil {
		return s.setupFailure(ctx, "model selection", err)
	}
	cancelReady()

	path := filepath.Join(spec.SessionDir, fileStamp(time.Now())+"_"+s.id+".jsonl")
	if s.w, err = agentrpc.CreateJSONL(path, agentrpc.Header{ID: s.id, Cwd: cwd, ParentSession: parent.ID, Runtime: "agy " + init.AgentInfo.Version}); err != nil {
		return failure(fmt.Sprintf("session file: %v", err))
	}
	defer s.w.Close()
	if len(parent.Meta) > 0 {
		if err := s.w.MetaAt(parent.Meta, parent.MetaAt); err != nil {
			return failure(err.Error())
		}
	}
	meta := spec.Meta
	if summaryFallback {
		if meta, err = summaryFallbackMeta(meta); err != nil {
			return failure(err.Error())
		}
	}
	if len(meta) > 0 {
		if err := s.w.Meta(meta); err != nil {
			return failure(err.Error())
		}
	}
	if spec.OnReady != nil {
		spec.OnReady(s.id, path)
	}

	opening := spec.Opening
	if summaryFallback {
		opening = summaryFallbackOpening(parentSummary(parent.ToolArgs), opening)
	}
	return s.awaitCompletion(ctx, opening, events)
}

func (s *session) setupFailure(ctx context.Context, step string, err error) (agentrpc.SessionResult, error) {
	if ctx.Err() != nil {
		return failure(ctx.Err().Error())
	}
	var rerr *RPCError
	if errors.As(err, &rerr) && rerr.Code == codeAuthRequired {
		return failure("agy authentication required: " + rerr.Message)
	}
	if errors.Is(err, errExited) {
		return failure(fmt.Sprintf("agy exited during %s: %s", step, s.proc.stderrTail()))
	}
	return failure(fmt.Sprintf("agy %s: %v", step, err))
}

func (s *session) awaitCompletion(ctx context.Context, opening string, events <-chan toolEvent) (agentrpc.SessionResult, error) {
	if err := s.w.User(opening); err != nil {
		return failure(err.Error())
	}
	s.prompt(ctx, opening)
	continues := 0
	inbound := s.proc.conn.Inbound()
	var turn *promptDone
	var matchDeadline <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			s.flush("aborted", nil, "")
			_ = s.proc.conn.Notify("session/cancel", map[string]any{"sessionId": s.id})
			return failure(ctx.Err().Error())
		case in, ok := <-inbound:
			if !ok {
				return s.exited()
			}
			s.lastSeq = in.Seq
			s.handleInbound(in)
		case ev := <-events:
			s.onToolEvent(ev)
		case <-matchDeadline:
			s.flushDeferred()
		case p := <-s.prompts:
			turn = &p
		}
		ending := turn != nil && (turn.err != nil || s.lastSeq >= turn.seq)
		if ending || s.completionResult != nil {
			s.flushDeferred()
		}
		if s.completionResult != nil {
			_ = s.proc.conn.Notify("session/cancel", map[string]any{"sessionId": s.id})
			s.closeTurn(turn, inbound, s.r.cfg.ExitGrace)
			_ = s.proc.stop(s.r.cfg.ExitGrace)
			return *s.completionResult, nil
		}
		switch {
		case len(s.deferred) == 0:
			matchDeadline = nil
		case matchDeadline == nil:
			matchDeadline = time.After(toolCallMatchWindow)
		}
		if !ending {
			continue
		}
		done := *turn
		turn = nil
		if reason, exited := s.endTurn(done); exited {
			return s.exited()
		} else if reason != "" {
			return failure(reason)
		}
		if continues >= s.spec.MaxContinuePrompts {
			return failure("continue limit reached")
		}
		continues++
		if err := s.w.Continuation(s.spec.Continue); err != nil {
			return failure(err.Error())
		}
		s.prompt(ctx, s.spec.Continue)
	}
}

const toolCallMatchWindow = 500 * time.Millisecond

func (s *session) closeTurn(turn *promptDone, inbound <-chan inbound, grace time.Duration) {
	deadline := time.After(grace)
	for turn == nil || (turn.err == nil && s.lastSeq < turn.seq) {
		select {
		case in, ok := <-inbound:
			if !ok {
				return
			}
			s.lastSeq = in.Seq
			s.handleInbound(in)
		case p := <-s.prompts:
			turn = &p
		case <-deadline:
			return
		}
	}
	if turn.err == nil {
		s.flush(stopReason(turn.res.StopReason), s.usage(turn.res.Usage), "")
	}
}

func (s *session) onToolEvent(ev toolEvent) {
	if len(s.pendingMCP[ev.name]) > 0 {
		s.handleTool(ev)
		return
	}
	s.deferred = append(s.deferred, ev)
}

func (s *session) matchDeferred(name string) bool {
	i := slices.IndexFunc(s.deferred, func(ev toolEvent) bool { return ev.name == name })
	if i < 0 {
		return false
	}
	ev := s.deferred[i]
	s.deferred = slices.Delete(s.deferred, i, i+1)
	s.handleTool(ev)
	return true
}

func (s *session) flushDeferred() {
	pending := s.deferred
	s.deferred = nil
	for _, ev := range pending {
		s.handleTool(ev)
	}
}

func (s *session) exited() (agentrpc.SessionResult, error) {
	s.flush("error", nil, "agy exited")
	return failure(fmt.Sprintf("agy exited before a completion tool %v succeeded: %s", s.spec.CompletionTools, s.proc.stderrTail()))
}

func (s *session) prompt(ctx context.Context, text string) {
	params := map[string]any{"sessionId": s.id, "prompt": []any{map[string]any{"type": "text", "text": text}}}
	go func() {
		var res promptResult
		seq, err := s.proc.conn.CallSeq(ctx, "session/prompt", params, &res)
		s.prompts <- promptDone{seq: seq, res: res, err: err}
	}()
}

func (s *session) endTurn(p promptDone) (reason string, exited bool) {
	if p.err != nil {
		if errors.Is(p.err, errExited) {
			return "", true
		}
		var rerr *RPCError
		msg := "agy session/prompt failed: " + p.err.Error()
		if errors.As(p.err, &rerr) && rerr.Code == codeAuthRequired {
			msg = "agy authentication required: " + rerr.Message
		}
		s.flush("error", nil, msg)
		return msg, false
	}
	stop, errMsg := stopReason(p.res.StopReason), ""
	if notice := s.takeNotice(); notice != "" {
		stop, errMsg = "error", noticeError(notice)
	} else if p.res.StopReason == "refusal" {
		stop, errMsg = "error", "agy refused to continue the turn"
	}
	s.flush(stop, s.usage(p.res.Usage), errMsg)
	if stop == "error" {
		return errMsg, false
	}
	return "", false
}

func stopReason(acp string) string {
	switch acp {
	case "max_tokens":
		return "length"
	case "cancelled":
		return "aborted"
	default:
		return "stop"
	}
}

func (s *session) usage(u *promptUsage) *agentrpc.Usage {
	if u == nil {
		if s.lastUsed == 0 {
			return nil
		}
		return &agentrpc.Usage{Input: s.lastUsed, TotalTokens: s.lastUsed}
	}
	total := u.TotalTokens
	if total == 0 {
		total = u.InputTokens + u.OutputTokens + u.CachedReadTokens + u.CachedWriteTokens + u.ThoughtTokens
	}
	return &agentrpc.Usage{Input: u.InputTokens, Output: u.OutputTokens, CacheRead: u.CachedReadTokens, CacheWrite: u.CachedWriteTokens, TotalTokens: total}
}

var quotaMarkers = []string{"RESOURCE_EXHAUSTED", "code 429", "Quota reached"}

func noticeError(notice string) string {
	if !strings.Contains(notice, "429") && slices.ContainsFunc(quotaMarkers, func(m string) bool { return strings.Contains(notice, m) }) {
		return "429 " + notice
	}
	return notice
}

func (s *session) takeNotice() string {
	for i := len(s.parts) - 1; i >= 0; i-- {
		p := &s.parts[i]
		if p.Type != "text" {
			if p.Type == "thinking" {
				continue
			}
			return ""
		}
		rest, notice := splitNotice(p.Text)
		if notice == "" {
			return ""
		}
		if rest == "" {
			s.parts = slices.Delete(s.parts, i, i+1)
		} else {
			p.Text = rest
		}
		return notice
	}
	return ""
}

func splitNotice(text string) (rest, notice string) {
	trimmed := strings.TrimRight(text, " \t\r\n")
	idx := strings.LastIndex(trimmed, "⚠")
	if idx < 0 {
		return text, ""
	}
	lineStart := strings.LastIndex(trimmed[:idx], "\n") + 1
	if strings.TrimSpace(trimmed[lineStart:idx]) != "" {
		return text, ""
	}
	notice = strings.TrimSpace(strings.TrimPrefix(trimmed[idx:], "⚠"))
	if notice == "" {
		return text, ""
	}
	return strings.TrimRight(trimmed[:lineStart], " \t\r\n"), notice
}

func (s *session) flush(stop string, usage *agentrpc.Usage, errMsg string) {
	if stop == "toolUse" && len(s.parts) == 0 {
		return
	}
	if s.w == nil {
		return
	}
	if err := s.w.Assistant(agentrpc.AssistantMessage{Content: s.parts, API: "acp", Provider: "agy", Model: s.model,
		Usage: usage, StopReason: stop, ErrorMessage: errMsg}); err != nil {
		slog.Warn("agy session file write failed", "session", s.id, "err", err)
	}
	s.parts = nil
}

func (s *session) appendText(kind, text string) {
	if text == "" {
		return
	}
	if n := len(s.parts); n > 0 && s.parts[n-1].Type == kind {
		if kind == "text" {
			s.parts[n-1].Text += text
		} else {
			s.parts[n-1].Thinking += text
		}
		return
	}
	if kind == "text" {
		s.parts = append(s.parts, agentrpc.TextPart(text))
	} else {
		s.parts = append(s.parts, agentrpc.ThinkingPart(text))
	}
}

type update struct {
	Kind          string          `json:"sessionUpdate"`
	Content       json.RawMessage `json:"content"`
	ToolCallID    string          `json:"toolCallId"`
	Name          string          `json:"name"`
	Title         string          `json:"title"`
	Status        string          `json:"status"`
	Args          json.RawMessage `json:"args"`
	RawInput      json.RawMessage `json:"rawInput"`
	RawOutput     json.RawMessage `json:"rawOutput"`
	Used          *int64          `json:"used"`
	ConfigOptions []configOption  `json:"configOptions"`
}

func (s *session) handleInbound(in inbound) {
	switch in.Method {
	case "session/update":
		if in.Seq <= s.replayUntil {
			return
		}
		var p struct {
			Update update `json:"update"`
		}
		if err := json.Unmarshal(in.Params, &p); err != nil {
			slog.Warn("agy: undecodable session/update", "session", s.id, "err", err)
			return
		}
		s.handleUpdate(p.Update)
	case "session/request_permission":
		s.answerPermission(in)
	default:
		if in.isRequest() {
			_ = s.proc.conn.Respond(in.ID, nil, &RPCError{Code: codeMethodNotFound, Message: "meerkat does not serve " + in.Method})
		}
	}
}

func (s *session) handleUpdate(u update) {
	switch u.Kind {
	case "agent_message_chunk":
		s.appendText("text", blockText(u.Content))
	case "agent_thought_chunk":
		s.appendText("thinking", blockText(u.Content))
	case "tool_call":
		s.toolCall(u)
	case "tool_call_update":
		if _, seen := s.calls[u.ToolCallID]; !seen && (u.Name != "" || u.Title != "") {
			s.toolCall(u)
		}
		if u.Status == "completed" || u.Status == "failed" {
			s.toolDone(u)
		}
	case "usage_update":
		if u.Used != nil {
			s.lastUsed = *u.Used
		}
	case "config_option_update":
		if model := findOption(u.ConfigOptions, "model"); model != nil && model.CurrentValue != "" {
			s.model = model.CurrentValue
		}
	}
}

func blockText(raw json.RawMessage) string {
	var b struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &b) != nil || b.Type != "text" {
		return ""
	}
	return b.Text
}

func toolOutput(u update) string {
	var blocks []struct {
		Type    string          `json:"type"`
		Content json.RawMessage `json:"content"`
	}
	var texts []string
	if json.Unmarshal(u.Content, &blocks) == nil {
		for _, b := range blocks {
			if b.Type == "content" {
				if t := blockText(b.Content); t != "" {
					texts = append(texts, t)
				}
			}
		}
	}
	if len(texts) > 0 {
		return strings.Join(texts, "\n")
	}
	var str string
	if json.Unmarshal(u.RawOutput, &str) == nil {
		return str
	}
	return string(u.RawOutput)
}

func (s *session) toolCall(u update) {
	if u.ToolCallID == "" {
		return
	}
	if _, seen := s.calls[u.ToolCallID]; seen {
		return
	}
	raw := u.Name
	if raw == "" {
		raw = u.Title
	}
	name, meerkat := normalizeTool(raw)
	if meerkat && s.synthetic[name] > 0 {
		s.synthetic[name]--
		s.calls[u.ToolCallID] = &call{name: name, meerkat: true, resulted: true}
		return
	}
	args := u.Args
	if len(args) == 0 || string(args) == "null" {
		args = u.RawInput
	}
	args = stripSummary(args)
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage(`{}`)
	}
	c := &call{name: name, meerkat: meerkat}
	s.calls[u.ToolCallID] = c
	s.parts = append(s.parts, agentrpc.ToolCallPart(u.ToolCallID, name, args))
	if meerkat {
		s.pendingMCP[name] = append(s.pendingMCP[name], u.ToolCallID)
	}
	if !s.policy.allows(name, meerkat) {
		s.deny(u.ToolCallID, c, raw)
		return
	}
	if meerkat {
		s.matchDeferred(name)
	}
}

func (s *session) deny(id string, c *call, raw string) {
	slog.Warn("agy called a tool outside the session policy; cancelling the turn", "session", s.id, "tool", raw)
	s.result(id, c, fmt.Sprintf("%s is outside this session's tool policy; meerkat cancelled the turn", raw), true)
	_ = s.proc.conn.Notify("session/cancel", map[string]any{"sessionId": s.id})
}

func (s *session) toolDone(u update) {
	c := s.calls[u.ToolCallID]
	if c == nil || c.resulted || (c.meerkat && s.matchDeferred(c.name)) {
		return
	}
	s.result(u.ToolCallID, c, toolOutput(u), u.Status == "failed")
}

func (s *session) result(id string, c *call, text string, isError bool) {
	if c.meerkat {
		s.pendingMCP[c.name] = slices.DeleteFunc(s.pendingMCP[c.name], func(p string) bool { return p == id })
	}
	c.resulted = true
	s.flush("toolUse", nil, "")
	if err := s.w.ToolResult(id, c.name, text, isError); err != nil {
		slog.Warn("agy session file write failed", "session", s.id, "err", err)
	}
}

func (s *session) handleTool(ev toolEvent) {
	var id string
	if q := s.pendingMCP[ev.name]; len(q) > 0 {
		id = q[0]
	} else {
		s.nextCall++
		id = fmt.Sprintf("meerkat-%d", s.nextCall)
		s.synthetic[ev.name]++
		s.calls[id] = &call{name: ev.name, meerkat: true}
		s.parts = append(s.parts, agentrpc.ToolCallPart(id, ev.name, ev.args))
	}
	s.result(id, s.calls[id], ev.text, ev.isError)
	if s.completionResult == nil && s.completion[ev.name] && !ev.isError {
		s.completionResult = &agentrpc.SessionResult{SessionID: s.id, SessionFile: s.w.Path(), ToolName: ev.name, Args: ev.args}
	}
}

func (s *session) answerPermission(in inbound) {
	var p struct {
		ToolCall struct {
			ToolCallID string `json:"toolCallId"`
			Name       string `json:"name"`
			Title      string `json:"title"`
		} `json:"toolCall"`
		Options []struct {
			OptionID string `json:"optionId"`
			Kind     string `json:"kind"`
		} `json:"options"`
	}
	_ = json.Unmarshal(in.Params, &p)
	raw := p.ToolCall.Name
	if raw == "" {
		raw = p.ToolCall.Title
	}
	name, meerkat := normalizeTool(raw)
	if c := s.calls[p.ToolCall.ToolCallID]; c != nil {
		name, meerkat = c.name, c.meerkat
	}
	kinds := []string{"reject_once", "reject_always"}
	if s.policy.allows(name, meerkat) {
		kinds = []string{"allow_once", "allow_always"}
	} else {
		slog.Warn("agy asked to run a tool outside the session policy; denying", "session", s.id, "tool", raw)
	}
	for _, kind := range kinds {
		for _, o := range p.Options {
			if o.Kind == kind {
				_ = s.proc.conn.Respond(in.ID, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": o.OptionID}}, nil)
				return
			}
		}
	}
	_ = s.proc.conn.Respond(in.ID, map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}, nil)
}

func fileStamp(t time.Time) string {
	return strings.Replace(t.UTC().Format("2006-01-02T15-04-05.000Z"), ".", "-", 1)
}
