package omprpc

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/mouriya-s-lab/meerkat/packages/agentrpc"
)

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

func TestRunnerArgsExtraExtensions(t *testing.T) {
	spec := agentrpc.SessionSpec{
		SessionDir:       "/sessions",
		Model:            "p/m",
		SystemPromptFile: "/prompt.md",
		Tools:            []string{"read", "grep"},
	}
	baseWant := []string{
		"--mode", "rpc",
		"--session-dir", "/sessions",
		"--model", "p/m",
		"--system-prompt", "/prompt.md",
		"--tools", "read,grep",
		"--trusted-extension", "/ext/main.ts",
		"--no-skills", "--no-rules", "--no-lsp",
	}
	if got := (Runner{Extension: "/ext/main.ts"}).Args(spec); !slices.Equal(got, baseWant) {
		t.Fatalf("empty ExtraExtensions args = %q, want %q", got, baseWant)
	}
	if got := (Runner{Extension: "/ext/main.ts", ExtraExtensions: []string{"", "   "}}).Args(spec); !slices.Equal(got, baseWant) {
		t.Fatalf("blank ExtraExtensions args = %q, want %q", got, baseWant)
	}
	withExtra := Runner{
		Extension:       "/ext/main.ts",
		ExtraExtensions: []string{" /ext/pool-router.ts ", "", "   ", "/ext/audit"},
	}
	wantExtra := []string{
		"--mode", "rpc",
		"--session-dir", "/sessions",
		"--model", "p/m",
		"--system-prompt", "/prompt.md",
		"--tools", "read,grep",
		"--trusted-extension", "/ext/main.ts",
		"--trusted-extension", "/ext/pool-router.ts",
		"--trusted-extension", "/ext/audit",
		"--no-skills", "--no-rules", "--no-lsp",
	}
	if got := withExtra.Args(spec); !slices.Equal(got, wantExtra) {
		t.Fatalf("populated ExtraExtensions args = %q, want %q", got, wantExtra)
	}
}
