package synth

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Layout struct {
	Prewarm      string
	Model        string
	N            int
	FileBytes    int
	LineBytes    int
	QuestionFrom int64
	Start        time.Time
	Fingerprint  json.RawMessage
}

type Written struct {
	Ready     string
	Prewarms  []string
	Questions []string
	Lookups   []string
}

func WriteDir(root string, l Layout) (Written, error) {
	var w Written
	at := l.Start
	next := func() time.Time { t := at; at = at.Add(time.Minute); return t }
	prewarmDir := filepath.Join(root, "prewarms", l.Prewarm)
	for i := range l.N {
		s := session{kind: "prewarm", id: fmt.Sprintf("0b%06d-0000-7000-8000-000000000000", i), started: next()}
		s.meta = l.meta(map[string]any{"kind": "prewarm"})
		if err := write(prewarmDir, s, l); err != nil {
			return w, err
		}
		w.Prewarms = append(w.Prewarms, s.id)
	}
	ready := session{kind: "prewarm", id: "0bffffff-0000-7000-8000-000000000000", started: next(), completion: "meerkat_prewarm_ready"}
	ready.meta = l.meta(map[string]any{"kind": "prewarm"})
	if err := write(prewarmDir, ready, l); err != nil {
		return w, err
	}
	w.Ready = ready.id
	for i := range l.N {
		s := session{kind: "question", id: fmt.Sprintf("0c%06d-0000-7000-8000-000000000000", i), started: next(), parent: &ready}
		s.meta = l.meta(map[string]any{"kind": "question", "ref": "mouriya-s-lab/meerkat-e2e-code#1", "question": l.QuestionFrom + int64(i), "tier": "simple"})
		if i%2 == 0 {
			s.completion = "meerkat_reply"
		}
		if err := write(filepath.Join(root, "question", l.Prewarm), s, l); err != nil {
			return w, err
		}
		w.Questions = append(w.Questions, s.id)
	}
	for i := range l.N {
		s := session{kind: "lookup", id: fmt.Sprintf("0d%06d-0000-7000-8000-000000000000", i), started: next(), parent: &ready}
		s.meta = l.meta(map[string]any{"kind": "lookup", "ref": "mouriya-s-lab/meerkat-e2e-agenda#1", "seat": "ClaudeHigh"})
		if i%2 == 0 {
			s.completion = "meerkat_return_facts"
		}
		if err := write(filepath.Join(root, "lookup", l.Prewarm), s, l); err != nil {
			return w, err
		}
		w.Lookups = append(w.Lookups, s.id)
	}
	return w, nil
}

func (l Layout) meta(fields map[string]any) json.RawMessage {
	fields["prewarm"] = l.Prewarm
	fields["model"] = l.Model
	if len(l.Fingerprint) > 0 {
		fields["fingerprint"] = l.Fingerprint
	}
	b, err := json.Marshal(fields)
	if err != nil {
		panic(err)
	}
	return b
}

type session struct {
	kind       string
	id         string
	started    time.Time
	meta       json.RawMessage
	completion string
	parent     *session
}

func fileName(id string, started time.Time) string {
	return strings.NewReplacer(":", "-", ".", "-").Replace(started.UTC().Format("2006-01-02T15:04:05.000Z")) + "_" + id + ".jsonl"
}

func write(dir string, s session, l Layout) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	var b strings.Builder
	line := func(v any) {
		j, err := json.Marshal(v)
		if err != nil {
			panic(err)
		}
		b.Write(j)
		b.WriteByte('\n')
	}
	ts := func(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }
	line(map[string]any{"type": "title", "v": 1, "title": "", "updatedAt": ts(s.started), "pad": strings.Repeat(" ", 160)})
	header := map[string]any{"type": "session", "version": 3, "id": s.id, "timestamp": ts(s.started), "cwd": "/checkouts/" + s.kind}
	if s.parent != nil {
		header["parentSession"] = s.parent.id
	}
	line(header)
	at := s.started
	if s.parent != nil {
		pt := s.parent.started
		line(map[string]any{"type": "custom", "customType": "meerkat-meta", "data": s.parent.meta, "id": "p0", "timestamp": ts(pt)})
		for i := range 3 {
			pt = pt.Add(time.Second)
			turn(line, ts(pt), i, "read", l.LineBytes/4)
		}
		pt = pt.Add(time.Second)
		line(toolResult(ts(pt), "p-complete", s.parent.completion, false, 64))
		at = at.Add(time.Second)
	}
	line(map[string]any{"type": "custom", "customType": "meerkat-meta", "data": s.meta, "id": "m0", "timestamp": ts(at)})
	for i := 0; b.Len() < l.FileBytes; i++ {
		at = at.Add(time.Second)
		turn(line, ts(at), i, "edit", l.LineBytes)
	}
	at = at.Add(time.Second)
	if s.completion != "" {
		line(toolResult(ts(at), "complete", s.completion, false, 64))
	} else {
		line(map[string]any{"type": "message", "id": "e", "timestamp": ts(at), "message": map[string]any{
			"role": "assistant", "content": []any{}, "stopReason": "error", "errorMessage": "synthetic provider error"}})
	}
	return os.WriteFile(filepath.Join(dir, fileName(s.id, s.started)), []byte(b.String()), 0o644)
}

func turn(line func(any), ts string, i int, tool string, size int) {
	call := fmt.Sprintf("toolu_%06d", i)
	payload := filler(size)
	line(map[string]any{"type": "message", "id": fmt.Sprintf("a%d", i), "timestamp": ts, "message": map[string]any{
		"role": "assistant", "stopReason": "toolUse",
		"content": []any{map[string]any{"type": "toolCall", "id": call, "name": tool, "arguments": map[string]any{"path": "f.go"}}},
		"usage":   usage(i),
	}})
	line(map[string]any{"type": "custom", "customType": "tool_execution_start", "id": fmt.Sprintf("x%d", i), "timestamp": ts, "data": map[string]any{
		"toolCallId": call, "toolName": tool, "startedAt": ts,
		"args": map[string]any{"path": "f.go", "content": payload}, "intent": "edit",
	}})
	line(toolResult(ts, call, tool, false, size))
}

func usage(i int) map[string]any {
	input, output, cacheRead, cacheWrite := 2+i%3, 100+i, 1000*i, 500+i%7
	return map[string]any{
		"input": input, "output": output, "cacheRead": cacheRead, "cacheWrite": cacheWrite,
		"totalTokens": input + output + cacheRead + cacheWrite,
		"cost": map[string]any{
			"input": 4.0000000000000003e-7, "output": 0.0001395, "cacheRead": 0.00003809,
			"cacheWrite": 0.0007618000000000001, "total": 0.0009017000000000001,
		},
		"cttl": map[string]any{"ephemeral1h": cacheWrite},
	}
}

func toolResult(ts, call, tool string, isError bool, size int) map[string]any {
	return map[string]any{"type": "message", "id": "r" + call, "timestamp": ts, "message": map[string]any{
		"role": "toolResult", "toolCallId": call, "toolName": tool, "isError": isError,
		"content": []any{map[string]any{"type": "text", "text": filler(size)}},
	}}
}

func filler(size int) string {
	const chunk = "func f() {\n\treturn \"x\"\n}\n"
	var b strings.Builder
	b.Grow(size)
	for b.Len() < size {
		b.WriteString(chunk)
	}
	return b.String()
}
