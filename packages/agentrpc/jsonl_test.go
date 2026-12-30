package agentrpc

import (
	"bufio"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type decodedLine struct {
	Type          string          `json:"type"`
	ID            string          `json:"id"`
	ParentID      *string         `json:"parentId"`
	Timestamp     string          `json:"timestamp"`
	ParentSession string          `json:"parentSession"`
	CustomType    string          `json:"customType"`
	Content       *string         `json:"content"`
	Data          json.RawMessage `json:"data"`
	Message       *struct {
		Role         string `json:"role"`
		Content      []Part `json:"content"`
		ToolCallID   string `json:"toolCallId"`
		ToolName     string `json:"toolName"`
		IsError      bool   `json:"isError"`
		Usage        *Usage `json:"usage"`
		StopReason   string `json:"stopReason"`
		ErrorMessage string `json:"errorMessage"`
	} `json:"message"`
}

func readLines(t *testing.T, path string) []decodedLine {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []decodedLine
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var l decodedLine
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			t.Fatalf("line %q is not one JSON object: %v", sc.Text(), err)
		}
		out = append(out, l)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestJSONLWriterWritesAnOmpSessionFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	w, err := CreateJSONL(path, Header{ID: "fork-1", Cwd: "/w", ParentSession: "base-1", Runtime: "agy 1.5.27"})
	if err != nil {
		t.Fatal(err)
	}
	parentAt := time.Now().Add(-time.Hour)
	steps := []error{
		w.MetaAt(json.RawMessage(`{"kind":"base"}`), parentAt),
		w.Meta(json.RawMessage(`{"kind":"proxy","ref":"o/r#1"}`)),
		w.User("open"),
		w.Assistant(AssistantMessage{Content: []Part{ThinkingPart("hm"), TextPart("hi"), ToolCallPart("c1", "meerkat_return_facts", json.RawMessage(`{"facts":"f"}`))}, StopReason: "toolUse"}),
		w.ToolResult("c1", "meerkat_return_facts", "recorded", false),
		w.Continuation("keep going"),
		w.Assistant(AssistantMessage{Usage: &Usage{Input: 10, Output: 2, CacheRead: 90, TotalTokens: 102}, StopReason: "error", ErrorMessage: "code 429"}),
	}
	for i, err := range steps {
		if err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	lines := readLines(t, path)
	if len(lines) != 8 {
		t.Fatalf("lines = %d, want 8", len(lines))
	}
	h := lines[0]
	if h.Type != "session" || h.ID != "fork-1" || h.ParentSession != "base-1" {
		t.Fatalf("header = %+v", h)
	}
	headerAt, err := time.Parse(time.RFC3339Nano, h.Timestamp)
	if err != nil {
		t.Fatalf("header timestamp %q: %v", h.Timestamp, err)
	}
	copiedAt, _ := time.Parse(time.RFC3339Nano, lines[1].Timestamp)
	if !copiedAt.Before(headerAt) {
		t.Fatalf("copied parent meta at %v is not before the header at %v", copiedAt, headerAt)
	}
	for i, l := range lines[2:] {
		at, err := time.Parse(time.RFC3339Nano, l.Timestamp)
		if err != nil || at.Before(headerAt) {
			t.Fatalf("own entry %d timestamp %q is not an RFC3339Nano time at or after the header", i+2, l.Timestamp)
		}
	}
	for i := 2; i < len(lines); i++ {
		if lines[i].ParentID == nil || *lines[i].ParentID != lines[i-1].ID {
			t.Fatalf("entry %d parentId does not chain to entry %d", i, i-1)
		}
	}
	if lines[1].CustomType != "meerkat-meta" || string(lines[2].Data) != `{"kind":"proxy","ref":"o/r#1"}` {
		t.Fatalf("meta entries = %+v / %+v", lines[1], lines[2])
	}
	if m := lines[3].Message; m == nil || m.Role != "user" || m.Content[0].Text != "open" {
		t.Fatalf("user entry = %+v", lines[3])
	}
	call := lines[4].Message
	if call == nil || call.Role != "assistant" || len(call.Content) != 3 || call.Content[2].Type != "toolCall" ||
		call.Content[2].Name != "meerkat_return_facts" || string(call.Content[2].Arguments) != `{"facts":"f"}` {
		t.Fatalf("assistant tool call = %+v", lines[4])
	}
	if r := lines[5].Message; r == nil || r.Role != "toolResult" || r.ToolCallID != "c1" || r.ToolName != "meerkat_return_facts" || r.IsError {
		t.Fatalf("tool result = %+v", lines[5])
	}
	if c := lines[6]; c.Type != "custom_message" || c.CustomType != "session-stop-continuation" || c.Content == nil || *c.Content != "keep going" {
		t.Fatalf("continuation = %+v", c)
	}
	last := lines[7].Message
	if last.StopReason != "error" || last.ErrorMessage != "code 429" || last.Usage == nil || last.Usage.CacheRead != 90 {
		t.Fatalf("final assistant = %+v", last)
	}

	info, err := ReadSession(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.ID != "fork-1" || info.ParentSession != "base-1" || string(info.Meta) != `{"kind":"proxy","ref":"o/r#1"}` {
		t.Fatalf("ReadSession = %+v", info)
	}
	if string(info.ToolArgs["meerkat_return_facts"]) != `{"facts":"f"}` {
		t.Fatalf("tool args = %s", info.ToolArgs)
	}
}

func TestCreateJSONLRefusesAnExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(path, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateJSONL(path, Header{ID: "a"}); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("err = %v, want ErrExist", err)
	}
}

func TestJSONLWriterKeepsConcurrentLinesWhole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	w, err := CreateJSONL(path, Header{ID: "a"})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Go(func() {
			for i := range 50 {
				if err := w.ToolResult("c", "read", string(rune('a'+g))+string(make([]byte, 2000+i)), false); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	w.Close()
	if got := len(readLines(t, path)); got != 1+8*50 {
		t.Fatalf("lines = %d", got)
	}
	if err := w.User("late"); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("write after close = %v", err)
	}
}

func TestReadSessionRejectsAFileWithoutHeader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"message","id":"a"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadSession(path); err == nil {
		t.Fatal("want an error for a file whose first entry is not a session header")
	}
}

func TestToolsetNames(t *testing.T) {
	ts := Toolset{Tools: []MCPTool{{Name: "a"}, {Name: "b"}}}
	if got := ts.Names(); len(got) != 2 || got[0] != "a" || got[1] != "b" || !ts.Has("b") || ts.Has("c") {
		t.Fatalf("Names = %v", got)
	}
}

func TestSessionSpecCompletionTools(t *testing.T) {
	spec := SessionSpec{CompletionTools: []string{"meerkat_prewarm_ready", "meerkat_return_facts"}}
	if len(spec.CompletionTools) != 2 || spec.CompletionTools[0] != "meerkat_prewarm_ready" || spec.CompletionTools[1] != "meerkat_return_facts" {
		t.Fatalf("CompletionTools = %v", spec.CompletionTools)
	}
}
