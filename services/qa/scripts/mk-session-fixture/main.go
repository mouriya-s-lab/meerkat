package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/mouriya-s-lab/meerkat/services/qa/internal/sessions/synth"
)

func main() {
	root := flag.String("root", "", "sessionsDir to write (required)")
	prewarm := flag.String("prewarm", "", "prewarm id, config.PrewarmID(agent, repo, model) (required)")
	model := flag.String("model", "", "model recorded in meerkat-meta")
	n := flag.Int("n", 200, "historic prewarm, question and lookup files, each")
	fileBytes := flag.Int("file-bytes", 1<<20, "approximate size of every session file")
	lineBytes := flag.Int("line-bytes", 64<<10, "approximate payload size of one large line")
	questionFrom := flag.Int64("question-from", 1000, "first question comment id")
	fingerprint := flag.String("fingerprint", "", "ready prewarm meerkat-meta fingerprint as JSON")
	flag.Parse()
	if *root == "" || *prewarm == "" {
		fmt.Fprintln(os.Stderr, "mk-session-fixture: -root and -prewarm are required")
		os.Exit(2)
	}
	if *fingerprint != "" && !json.Valid([]byte(*fingerprint)) {
		fmt.Fprintln(os.Stderr, "mk-session-fixture: -fingerprint is not JSON")
		os.Exit(2)
	}
	w, err := synth.WriteDir(*root, synth.Layout{
		Prewarm: *prewarm, Model: *model, N: *n, FileBytes: *fileBytes, LineBytes: *lineBytes, QuestionFrom: *questionFrom,
		Start: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), Fingerprint: json.RawMessage(*fingerprint),
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "mk-session-fixture:", err)
		os.Exit(1)
	}
	if err := json.NewEncoder(os.Stdout).Encode(w); err != nil {
		fmt.Fprintln(os.Stderr, "mk-session-fixture:", err)
		os.Exit(1)
	}
}
