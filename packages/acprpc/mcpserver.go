package acprpc

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/mouriya-s-lab/meerkat/packages/agentrpc"
)

const (
	mcpPath          = "/mcp"
	mcpServerName    = "meerkat"
	maxMCPBodyBytes  = 16 << 20
	latestMCPVersion = "2025-11-25"
)

var mcpVersions = []string{latestMCPVersion, "2025-06-18", "2025-03-26", "2024-11-05"}

type MCPServer struct {
	ln  net.Listener
	srv *http.Server

	mu       sync.Mutex
	sessions map[string]*mcpSession
}

type mcpSession struct {
	secret  []byte
	ctx     context.Context
	toolset agentrpc.Toolset
	events  chan<- toolEvent
	done    chan struct{}
}

type toolEvent struct {
	name    string
	args    json.RawMessage
	text    string
	isError bool
}

func NewMCPServer(addr string) (*MCPServer, error) {
	if addr == "" {
		addr = "127.0.0.1:0"
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return nil, fmt.Errorf("mcp listener %s is not a loopback address", addr)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	s := &MCPServer{ln: ln, sessions: map[string]*mcpSession{}}
	mux := http.NewServeMux()
	mux.HandleFunc(mcpPath, s.serve)
	s.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := s.srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("meerkat mcp listener stopped", "err", err)
		}
	}()
	return s, nil
}

func (s *MCPServer) URL() string { return "http://" + s.ln.Addr().String() + mcpPath }

func (s *MCPServer) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return s.srv.Shutdown(ctx)
}

func (s *MCPServer) attach(ctx context.Context, ts agentrpc.Toolset, events chan<- toolEvent) (string, func()) {
	key, secret := randomHex(16), randomHex(32)
	sess := &mcpSession{secret: []byte(secret), ctx: ctx, toolset: ts, events: events, done: make(chan struct{})}
	s.mu.Lock()
	s.sessions[key] = sess
	s.mu.Unlock()
	var once sync.Once
	return key + "." + secret, func() {
		once.Do(func() {
			s.mu.Lock()
			delete(s.sessions, key)
			s.mu.Unlock()
			close(sess.done)
		})
	}
}

func (s *MCPServer) session(r *http.Request) *mcpSession {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return nil
	}
	key, secret, ok := strings.Cut(strings.TrimSpace(token), ".")
	if !ok {
		return nil
	}
	s.mu.Lock()
	sess := s.sessions[key]
	s.mu.Unlock()
	if sess == nil || subtle.ConstantTimeCompare(sess.secret, []byte(secret)) != 1 {
		return nil
	}
	return sess
}

type mcpRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type mcpResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

type mcpToolInfo struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
	Meta        map[string]any  `json:"_meta"`
}

type mcpContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type mcpCallResult struct {
	Content []mcpContent `json:"content"`
	IsError bool         `json:"isError"`
}

func (s *MCPServer) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	sess := s.session(r)
	if sess == nil {
		w.Header().Set("WWW-Authenticate", `Bearer realm="meerkat"`)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxMCPBodyBytes))
	if err != nil {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}
	body = bytes.TrimSpace(body)
	if len(body) > 0 && body[0] == '[' {
		writeMCP(w, mcpResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &RPCError{Code: -32600, Message: "batch requests are not supported"}})
		return
	}
	var req mcpRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeMCP(w, mcpResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &RPCError{Code: -32700, Message: "parse error"}})
		return
	}
	if len(req.ID) == 0 || req.Method == "" {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	result, rerr := sess.dispatch(req)
	writeMCP(w, mcpResponse{JSONRPC: "2.0", ID: req.ID, Result: result, Error: rerr})
}

func writeMCP(w http.ResponseWriter, resp mcpResponse) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (sess *mcpSession) dispatch(req mcpRequest) (any, *RPCError) {
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		version := latestMCPVersion
		for _, v := range mcpVersions {
			if v == p.ProtocolVersion {
				version = v
			}
		}
		return map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": mcpServerName, "version": "1.0.0"},
		}, nil
	case "ping":
		return struct{}{}, nil
	case "tools/list":
		return map[string]any{"tools": toolInfos(sess.toolset.Tools)}, nil
	case "tools/call":
		return sess.call(req.Params)
	default:
		return nil, &RPCError{Code: codeMethodNotFound, Message: "method not found: " + req.Method}
	}
}

func ToolSchemaDigest(tools []agentrpc.MCPTool) (string, error) {
	b, err := json.Marshal(toolInfos(tools))
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

func toolInfos(tools []agentrpc.MCPTool) []mcpToolInfo {
	out := make([]mcpToolInfo, len(tools))
	for i, t := range tools {
		schema := t.InputSchema
		if len(schema) == 0 {
			schema = json.RawMessage(`{"type":"object"}`)
		}
		out[i] = mcpToolInfo{Name: t.Name, Description: t.Description, InputSchema: schema,
			Meta: map[string]any{"antigravity/alwaysLoad": true}}
	}
	return out
}

func (sess *mcpSession) call(params json.RawMessage) (any, *RPCError) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &RPCError{Code: codeInvalidParams, Message: "invalid tools/call params"}
	}
	if !sess.toolset.Has(p.Name) || sess.toolset.Handle == nil {
		return nil, &RPCError{Code: codeInvalidParams, Message: "unknown tool: " + p.Name}
	}
	args := p.Arguments
	if len(bytes.TrimSpace(args)) == 0 || string(bytes.TrimSpace(args)) == "null" {
		args = json.RawMessage(`{}`)
	}
	text, err := sess.toolset.Handle(sess.ctx, p.Name, args)
	ev := toolEvent{name: p.Name, args: args, text: text}
	if err != nil {
		ev.text, ev.isError = err.Error(), true
	}
	select {
	case sess.events <- ev:
	case <-sess.done:
	}
	return mcpCallResult{Content: []mcpContent{{Type: "text", Text: ev.text}}, IsError: ev.isError}, nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
