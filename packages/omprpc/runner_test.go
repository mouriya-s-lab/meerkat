package omprpc

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mouriya-s-lab/meerkat/packages/agentrpc"
)

func TestRunnerArgsKeepBuiltinsBeforeMeerkatTools(t *testing.T) {
	r := Runner{Bin: "omp", AgentDir: "/a", Extension: "/ext/plugin"}
	s := agentrpc.SessionSpec{
		Model: "p/m", SystemPromptFile: "/p.md", SessionDir: "/s",
		Tools:   []string{"read", "grep"},
		Toolset: agentrpc.Toolset{Tools: []agentrpc.MCPTool{{Name: "meerkat_base_ready"}, {Name: "meerkat_return_facts"}}},
	}
	got := strings.Join(r.Args(s), " ")
	want := "--mode rpc --session-dir /s --model p/m --system-prompt /p.md --tools read,grep,meerkat_base_ready,meerkat_return_facts --trusted-extension /ext/plugin --no-skills --no-rules --no-lsp"
	if got != want {
		t.Fatalf("args\n got %s\nwant %s", got, want)
	}
	s.ForkFrom = "/s/base.jsonl"
	if args := r.Args(s); !slices.Equal(args[len(args)-2:], []string{"--fork", "/s/base.jsonl"}) {
		t.Fatalf("fork args = %v", args)
	}
}

func TestRunnerRunsAFreshSessionAndAForkThroughOmp(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r := Runner{Bin: exe, AgentDir: t.TempDir(), Extension: "/ext", ReadyTimeout: 10 * time.Second, ExitGrace: 5 * time.Second}
	dir := t.TempDir()
	spec := agentrpc.SessionSpec{
		Model: "p/m", SessionDir: dir, Opening: "open", Continue: "go on",
		GoalTools: []string{"meerkat_return_facts"}, MaxContinuePrompts: 2,
		Meta: json.RawMessage(`{"kind":"base","base":"b1"}`),
		Env:  []string{"FAKE_OMP_PLAN=goal", "FAKE_OMP_GOAL=meerkat_return_facts"},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var ready []string
	spec.OnReady = func(id, file string) { ready = append(ready, id, file) }
	base, err := r.Run(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	if base.ToolName != "meerkat_return_facts" || len(ready) != 2 || ready[0] != base.SessionID || ready[1] != base.SessionFile {
		t.Fatalf("result %+v ready %v", base, ready)
	}
	info, err := agentrpc.ReadSession(base.SessionFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(info.Meta) != `{"kind":"base","base":"b1"}` {
		t.Fatalf("meerkat-meta from MEERKAT_META = %s", info.Meta)
	}

	spec.ForkFrom = base.SessionFile
	spec.Meta = json.RawMessage(`{"kind":"proxy","base":"b1"}`)
	spec.OnReady = nil
	fork, err := r.Run(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	forked, err := agentrpc.ReadSession(fork.SessionFile)
	if err != nil {
		t.Fatal(err)
	}
	if forked.ParentSession != base.SessionID {
		t.Fatalf("fork parentSession = %q, want %q", forked.ParentSession, base.SessionID)
	}

	spec.ForkFrom = ""
	spec.Env = []string{"FAKE_OMP_PLAN=text", "FAKE_OMP_GOAL=meerkat_return_facts"}
	spec.MaxContinuePrompts = 0
	_, err = r.Run(ctx, spec)
	var f *agentrpc.SessionFailure
	if !errors.As(err, &f) || f.Reason != "continue limit reached" {
		t.Fatalf("err = %v, want the agentrpc continue-limit failure", err)
	}
}
