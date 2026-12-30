package fakeomp

import (
	"bufio"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	plan, err := parsePlan(os.Getenv("FAKE_OMP_PLAN"))
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if len(plan) > 0 && plan[0] == stepDie {
		fmt.Fprintln(stderr, "fatal: model not found: nope/nope")
		return 3
	}
	if err := run(args, stdin, stdout, stderr, plan); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer, plan []step) error {
	meta, err := meerkatMeta()
	if err != nil {
		return err
	}
	dir, ok := parseFlag(args, "--session-dir")
	if !ok {
		return errors.New("fake-omp: --session-dir is required")
	}
	parent := ""
	source, fork := parseFlag(args, "--fork")
	if fork {
		if parent, err = forkSourceID(source); err != nil {
			return err
		}
	}
	sess, err := newSessionFile(dir, meta, parent)
	if err != nil {
		return err
	}
	defer sess.close()
	if fork {
		if err := sess.start(); err != nil {
			return err
		}
	}

	fmt.Fprintln(stderr, "booting")

	delay, _ := strconv.Atoi(os.Getenv("FAKE_OMP_DELAY_MS"))
	fake := engine{plan: plan, completion: completionTool(), delay: time.Duration(delay) * time.Millisecond}

	enc := json.NewEncoder(stdout)
	_ = enc.Encode(map[string]any{"type": "ready"})

	sc := bufio.NewScanner(stdin)
	sc.Buffer(make([]byte, 64<<10), 64<<20)
	prompts := 0
	for sc.Scan() {
		var cmd command
		if json.Unmarshal(sc.Bytes(), &cmd) != nil {
			continue
		}
		switch cmd.Type {
		case "get_state":
			_ = enc.Encode(map[string]any{"type": "response", "id": cmd.ID, "command": "get_state",
				"success": true, "data": sess.state()})
		case "prompt":
			_ = enc.Encode(map[string]any{"type": "response", "id": cmd.ID, "command": "prompt", "success": true})
			if err := fake.turn(min(prompts, len(plan)-1), cmd, sess, enc); err != nil {
				return err
			}
			prompts++
		default:
			_ = enc.Encode(map[string]any{"type": "response", "id": cmd.ID, "command": cmd.Type,
				"success": false, "error": "Unknown command"})
		}
	}
	return sc.Err()
}

func meerkatMeta() (json.RawMessage, error) {
	v := os.Getenv("MEERKAT_META")
	if v == "" {
		return nil, nil
	}
	if !json.Valid([]byte(v)) {
		return nil, fmt.Errorf("fake-omp: MEERKAT_META is not JSON: %s", v)
	}
	return json.RawMessage(v), nil
}

type engine struct {
	plan       []step
	completion string
	delay      time.Duration
}

type step int

const (
	stepComplete step = iota
	stepText
	stepRetry
	stepFatal
	stepLoop
	stepStall
	stepDie
)

func parsePlan(s string) ([]step, error) {
	names := []string{"text"}
	if s != "" {
		names = strings.Split(s, ",")
	}
	byName := map[string]step{
		"complete": stepComplete, "completion": stepComplete,
		"text": stepText, "retry": stepRetry, "fatal": stepFatal,
		"loop": stepLoop, "stall": stepStall, "die": stepDie,
	}
	plan := make([]step, len(names))
	for i, n := range names {
		st, ok := byName[strings.TrimSpace(n)]
		if !ok {
			return nil, fmt.Errorf("fake-omp: unknown plan step %q", strings.TrimSpace(n))
		}
		plan[i] = st
	}
	return plan, nil
}

func completionTool() string {
	if c := os.Getenv("FAKE_OMP_COMPLETION"); c != "" {
		return c
	}
	for _, t := range strings.Split(os.Getenv("MEERKAT_COMPLETION_TOOLS"), ",") {
		if t = strings.TrimSpace(t); t != "" {
			return t
		}
	}
	return "meerkat_return_facts"
}

type command struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Message string `json:"message"`
}

func (e engine) turn(i int, cmd command, sess *sessionFile, enc *json.Encoder) error {
	if e.delay > 0 {
		time.Sleep(e.delay)
	}
	switch e.plan[i] {
	case stepComplete:
		if err := e.call(sess, enc, e.completion, completionArgs(cmd.Message), `{"content":[{"type":"text","text":"recorded"}]}`); err != nil {
			return err
		}
		_ = enc.Encode(promptResult(cmd.ID, "completed", nil))
	case stepText:
		for i := range 500 {
			_ = enc.Encode(map[string]any{"type": "message_update", "n": i})
		}
		if err := sess.appendText("done"); err != nil {
			return err
		}
		_ = enc.Encode(promptResult(cmd.ID, "completed", nil))
	case stepRetry:
		_ = enc.Encode(promptResult(cmd.ID, "error", &promptError{Message: "429 slow down", Retryable: true}))
	case stepFatal:
		_ = enc.Encode(promptResult(cmd.ID, "error", &promptError{Message: "400 model rejected the request"}))
	case stepLoop:
		for {
			if err := e.call(sess, enc, "read", map[string]any{"path": "store.go"}, ""); err != nil {
				return err
			}
			time.Sleep(20 * time.Millisecond)
		}
	case stepStall:
		for {
			time.Sleep(time.Hour)
		}
	case stepDie:
		os.Exit(3)
	}
	return nil
}

func (e engine) call(sess *sessionFile, enc *json.Encoder, name string, args map[string]any, resultJSON string) error {
	id := callID()

	_ = enc.Encode(map[string]any{"type": "tool_execution_start", "toolCallId": id, "toolName": name, "args": args})
	result := json.RawMessage(resultJSON)
	if len(result) == 0 {
		result = json.RawMessage(`{"content":[]}`)
	}
	_ = enc.Encode(map[string]any{"type": "tool_execution_end", "toolCallId": id, "toolName": name,
		"isError": false, "result": result})

	argsJSON, _ := json.Marshal(args)
	return sess.appendToolCall(id, name, string(argsJSON), resultJSON)
}

func promptResult(id, status string, perr *promptError) map[string]any {
	r := map[string]any{"type": "prompt_result", "id": id, "agentInvoked": true, "status": status}
	if perr != nil {
		r["error"] = perr
	}
	return r
}

type promptError struct {
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

func completionArgs(prompt string) map[string]any {
	if path := os.Getenv("FAKE_OMP_ARGS"); path != "" {
		if b, err := os.ReadFile(path); err == nil {
			var v map[string]any
			if json.Unmarshal(b, &v) == nil {
				return v
			}
		}
	}
	return map[string]any{"facts": prompt}
}

func parseFlag(args []string, name string) (string, bool) {
	val := ""
	ok := false
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == name:
			if i+1 < len(args) {
				val, ok = args[i+1], true
				i++
			}
		case strings.HasPrefix(a, name+"="):
			val, ok = strings.TrimPrefix(a, name+"="), true
		}
	}
	return val, ok
}

func callID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func sessionID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	ms := uint64(time.Now().UnixMilli())
	b[0], b[1], b[2], b[3], b[4], b[5] = byte(ms>>40), byte(ms>>32), byte(ms>>24), byte(ms>>16), byte(ms>>8), byte(ms)
	b[6] = (b[6] & 0x0f) | 0x70
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func nowStamp() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }
