package fakeomp

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

type sessionFile struct {
	path   string
	id     string
	parent string
	meta   json.RawMessage
	fh     *os.File
}

type sessionEntry struct {
	Type          string          `json:"type"`
	ID            string          `json:"id,omitempty"`
	ParentID      string          `json:"parentId,omitempty"`
	Timestamp     string          `json:"timestamp"`
	Runtime       runtimeInfo     `json:"runtime"`
	CustomType    string          `json:"customType,omitempty"`
	Data          json.RawMessage `json:"data,omitempty"`
	Message       *entryMessage   `json:"message,omitempty"`
	Version       int             `json:"version,omitempty"`
	Cwd           string          `json:"cwd,omitempty"`
	ParentSession string          `json:"parentSession,omitempty"`
}

type runtimeInfo struct {
	Version string `json:"version"`
}

type entryMessage struct {
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content,omitempty"`
	ToolCallID string          `json:"toolCallId,omitempty"`
	ToolName   string          `json:"toolName,omitempty"`
	IsError    bool            `json:"isError,omitempty"`
	Timestamp  int64           `json:"timestamp,omitempty"`
}

func newSessionFile(dir string, meta json.RawMessage, parent string) (*sessionFile, error) {
	id, err := sessionID()
	if err != nil {
		return nil, err
	}
	return &sessionFile{path: filepath.Join(dir, nowStamp()+"_"+id+".jsonl"), id: id, parent: parent, meta: meta}, nil
}

func (s *sessionFile) start() error {
	fh, err := os.Create(s.path)
	if err != nil {
		return fmt.Errorf("fake-omp: session file: %w", err)
	}
	s.fh = fh
	if err := s.write(sessionEntry{Type: "session", Version: 3, ID: s.id, Timestamp: nowStamp(),
		Runtime: runtimeInfo{Version: "fake-omp"}, Cwd: cwd(), ParentSession: s.parent}); err != nil {
		return err
	}
	if len(s.meta) > 0 {
		return s.write(sessionEntry{Type: "custom", CustomType: "meerkat-meta", ID: shortID(), Timestamp: nowStamp(),
			Runtime: runtimeInfo{Version: "fake-omp"}, Data: s.meta})
	}
	return nil
}

func forkSourceID(path string) (string, error) {
	fh, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("fake-omp: --fork: %w", err)
	}
	defer fh.Close()
	var h struct {
		Type string `json:"type"`
		ID   string `json:"id"`
	}
	if err := json.NewDecoder(fh).Decode(&h); err != nil || h.Type != "session" || h.ID == "" {
		return "", fmt.Errorf("fake-omp: --fork %s: first line is not a session header", path)
	}
	return h.ID, nil
}

func (s *sessionFile) begin() error {
	if s.fh != nil {
		return nil
	}
	return s.start()
}

func (s *sessionFile) appendText(text string) error {
	if err := s.begin(); err != nil {
		return err
	}
	content, err := json.Marshal([]map[string]string{{"type": "text", "text": text}})
	if err != nil {
		return err
	}
	return s.write(sessionEntry{Type: "message", ID: shortID(), Timestamp: nowStamp(), Runtime: runtimeInfo{Version: "fake-omp"},
		Message: &entryMessage{Role: "assistant", Content: content}})
}

func (s *sessionFile) appendToolCall(callID, name, argsJSON, resultJSON string) error {
	if err := s.begin(); err != nil {
		return err
	}
	parent := ""
	var err error
	appendOne := func(e sessionEntry) {
		e.ID = shortID()
		e.ParentID = parent
		e.Timestamp = nowStamp()
		parent = e.ID
		if err == nil {
			err = s.write(e)
		}
	}
	appendOne(sessionEntry{Type: "message", Runtime: runtimeInfo{Version: "fake-omp"},
		Message: &entryMessage{Role: "assistant", Content: json.RawMessage(fmt.Sprintf(
			`[{"type":"toolCall","id":%q,"name":%q,"arguments":%s,"partialArgs":%q,"streamIndex":0,"intent":%q}]`,
			callID, name, argsJSON, argsJSON, name))}})
	appendOne(sessionEntry{Type: "custom", CustomType: "tool_execution_start", Runtime: runtimeInfo{Version: "fake-omp"},
		Data: json.RawMessage(fmt.Sprintf(`{"toolCallId":%q,"toolName":%q,"startedAt":%q}`, callID, name, nowStamp()))})
	appendOne(sessionEntry{Type: "custom", CustomType: "tool_execution_end", Runtime: runtimeInfo{Version: "fake-omp"},
		Data: json.RawMessage(fmt.Sprintf(`{"toolCallId":%q,"toolName":%q,"startedAt":%q,"endedAt":%q,"isError":false}`,
			callID, name, nowStamp(), nowStamp()))})
	appendOne(sessionEntry{Type: "message", Runtime: runtimeInfo{Version: "fake-omp"},
		Message: &entryMessage{Role: "toolResult", ToolCallID: callID, ToolName: name,
			Content:   json.RawMessage(resultContent(resultJSON)),
			IsError:   false,
			Timestamp: time.Now().UnixMilli()}})
	return err
}

func (s *sessionFile) write(e sessionEntry) error {
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if _, err := s.fh.Write(append(b, '\n')); err != nil {
		return err
	}
	return nil
}

func resultContent(resultJSON string) string {
	if resultJSON == "" {
		return ""
	}
	var r struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal([]byte(resultJSON), &r) == nil && len(r.Content) > 0 {
		return string(r.Content)
	}
	return resultJSON
}

func (s *sessionFile) close() {
	if s.fh != nil {
		s.fh.Close()
	}
}

func (s *sessionFile) state() map[string]string {
	return map[string]string{"sessionId": s.id, "sessionFile": s.path}
}

func cwd() string {
	d, err := os.Getwd()
	if err != nil {
		return ""
	}
	return d
}

func shortID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return fmt.Sprintf("%x", b)
}
