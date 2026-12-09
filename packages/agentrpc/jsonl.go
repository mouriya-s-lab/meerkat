package agentrpc

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"
)

type Header struct {
	ID            string
	Cwd           string
	ParentSession string
	Runtime       string
}

type Usage struct {
	Input       int64 `json:"input"`
	Output      int64 `json:"output"`
	CacheRead   int64 `json:"cacheRead"`
	CacheWrite  int64 `json:"cacheWrite"`
	TotalTokens int64 `json:"totalTokens"`
}

type Part struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	Thinking  string          `json:"thinking,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

func TextPart(text string) Part { return Part{Type: "text", Text: text} }

func ThinkingPart(text string) Part { return Part{Type: "thinking", Thinking: text} }

func ToolCallPart(id, name string, args json.RawMessage) Part {
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	return Part{Type: "toolCall", ID: id, Name: name, Arguments: args}
}

type AssistantMessage struct {
	Content      []Part
	API          string
	Provider     string
	Model        string
	Usage        *Usage
	StopReason   string
	ErrorMessage string
}

type JSONLWriter struct {
	mu      sync.Mutex
	f       *os.File
	path    string
	id      string
	runtime string
	last    string
}

type runtimeInfo struct {
	Version string `json:"version"`
}

type line struct {
	Type          string          `json:"type"`
	Version       int             `json:"version,omitempty"`
	ID            string          `json:"id"`
	ParentID      *string         `json:"parentId,omitempty"`
	Timestamp     string          `json:"timestamp"`
	Cwd           string          `json:"cwd,omitempty"`
	ParentSession string          `json:"parentSession,omitempty"`
	Runtime       *runtimeInfo    `json:"runtime,omitempty"`
	CustomType    string          `json:"customType,omitempty"`
	Data          json.RawMessage `json:"data,omitempty"`
	Content       *string         `json:"content,omitempty"`
	Display       *bool           `json:"display,omitempty"`
	Attribution   string          `json:"attribution,omitempty"`
	Message       any             `json:"message,omitempty"`
}

type userMessage struct {
	Role      string `json:"role"`
	Content   []Part `json:"content"`
	Timestamp int64  `json:"timestamp"`
}

type assistantMessage struct {
	Role         string `json:"role"`
	Content      []Part `json:"content"`
	API          string `json:"api,omitempty"`
	Provider     string `json:"provider,omitempty"`
	Model        string `json:"model,omitempty"`
	Usage        *Usage `json:"usage,omitempty"`
	StopReason   string `json:"stopReason"`
	ErrorMessage string `json:"errorMessage,omitempty"`
	Timestamp    int64  `json:"timestamp"`
}

type toolResultMessage struct {
	Role       string `json:"role"`
	ToolCallID string `json:"toolCallId"`
	ToolName   string `json:"toolName"`
	Content    []Part `json:"content"`
	IsError    bool   `json:"isError"`
	Timestamp  int64  `json:"timestamp"`
}

func CreateJSONL(path string, h Header) (*JSONLWriter, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	w := &JSONLWriter{f: f, path: path, id: h.ID, runtime: h.Runtime}
	if err := w.put(line{Type: "session", Version: 3, ID: h.ID, Timestamp: stamp(time.Now()), Cwd: h.Cwd, ParentSession: h.ParentSession}, false); err != nil {
		f.Close()
		return nil, err
	}
	return w, nil
}

func (w *JSONLWriter) Path() string { return w.path }

func (w *JSONLWriter) ID() string { return w.id }

func (w *JSONLWriter) Meta(data json.RawMessage) error {
	return w.MetaAt(data, time.Now())
}

func (w *JSONLWriter) MetaAt(data json.RawMessage, at time.Time) error {
	if !json.Valid(data) {
		return errors.New("meerkat-meta is not JSON")
	}
	return w.put(line{Type: "custom", CustomType: "meerkat-meta", Data: data, Timestamp: stamp(at)}, true)
}

func (w *JSONLWriter) User(text string) error {
	now := time.Now()
	return w.put(line{Type: "message", Timestamp: stamp(now),
		Message: userMessage{Role: "user", Content: []Part{TextPart(text)}, Timestamp: now.UnixMilli()}}, true)
}

func (w *JSONLWriter) Continuation(text string) error {
	display := false
	return w.put(line{Type: "custom_message", CustomType: "session-stop-continuation", Content: &text, Display: &display,
		Attribution: "agent", Timestamp: stamp(time.Now())}, true)
}

func (w *JSONLWriter) Assistant(m AssistantMessage) error {
	now := time.Now()
	content := m.Content
	if content == nil {
		content = []Part{}
	}
	return w.put(line{Type: "message", Timestamp: stamp(now), Message: assistantMessage{
		Role: "assistant", Content: content, API: m.API, Provider: m.Provider, Model: m.Model, Usage: m.Usage,
		StopReason: m.StopReason, ErrorMessage: m.ErrorMessage, Timestamp: now.UnixMilli(),
	}}, true)
}

func (w *JSONLWriter) ToolResult(callID, name, text string, isError bool) error {
	now := time.Now()
	return w.put(line{Type: "message", Timestamp: stamp(now), Message: toolResultMessage{
		Role: "toolResult", ToolCallID: callID, ToolName: name, Content: []Part{TextPart(text)}, IsError: isError, Timestamp: now.UnixMilli(),
	}}, true)
}

func (w *JSONLWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return nil
	}
	err := w.f.Close()
	w.f = nil
	return err
}

func (w *JSONLWriter) put(l line, chained bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return os.ErrClosed
	}
	if chained {
		l.ID = shortID()
		parent := w.last
		if parent == "" {
			l.ParentID = nil
		} else {
			l.ParentID = &parent
		}
		l.Runtime = &runtimeInfo{Version: w.runtime}
		w.last = l.ID
	}
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	_, err = w.f.Write(append(b, '\n'))
	return err
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func shortID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

type SessionInfo struct {
	ID            string
	ParentSession string
	StartedAt     time.Time
	Meta          json.RawMessage
	MetaAt        time.Time
	ToolArgs      map[string]json.RawMessage
}

const maxLineBytes = 64 << 20

func ReadSession(path string) (SessionInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return SessionInfo{}, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), maxLineBytes)
	info := SessionInfo{ToolArgs: map[string]json.RawMessage{}}
	for sc.Scan() {
		var e struct {
			Type          string          `json:"type"`
			ID            string          `json:"id"`
			Timestamp     string          `json:"timestamp"`
			ParentSession string          `json:"parentSession"`
			CustomType    string          `json:"customType"`
			Data          json.RawMessage `json:"data"`
			Message       *struct {
				Role    string `json:"role"`
				Content []Part `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		if info.ID == "" {
			switch e.Type {
			case "title":
				continue
			case "session":
				info.ID, info.ParentSession = e.ID, e.ParentSession
				info.StartedAt, _ = time.Parse(time.RFC3339Nano, e.Timestamp)
				continue
			default:
				return SessionInfo{}, fmt.Errorf("%s: first entry is not a session header", path)
			}
		}
		switch {
		case e.Type == "custom" && e.CustomType == "meerkat-meta" && len(e.Data) > 0:
			info.Meta = e.Data
			info.MetaAt, _ = time.Parse(time.RFC3339Nano, e.Timestamp)
		case e.Type == "message" && e.Message != nil && e.Message.Role == "assistant":
			for _, p := range e.Message.Content {
				if p.Type == "toolCall" && p.Name != "" {
					info.ToolArgs[p.Name] = p.Arguments
				}
			}
		}
	}
	if err := sc.Err(); err != nil {
		return SessionInfo{}, err
	}
	if info.ID == "" {
		return SessionInfo{}, fmt.Errorf("%s: no session header", path)
	}
	return info, nil
}
