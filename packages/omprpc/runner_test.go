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
	r := Runner{Bin: exe, Profile: "meerkat-test", Extension: "/ext", ReadyTimeout: 10 * time.Second, ExitGrace: 5 * time.Second}
	dir := t.TempDir()
	spec := agentrpc.SessionSpec{
		Model: "p/m", SessionDir: dir, Opening: "open", Continue: "go on",
		CompletionTools: []string{"meerkat_return_facts"}, MaxContinuePrompts: 2,
		Meta: json.RawMessage(`{"kind":"prewarm","prewarm":"p1"}`),
		Env:  []string{"FAKE_OMP_PLAN=complete", "FAKE_OMP_COMPLETION=meerkat_return_facts"},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var ready []string
	spec.OnReady = func(id, file string) { ready = append(ready, id, file) }
	prewarm, err := r.Run(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	if prewarm.ToolName != "meerkat_return_facts" || len(ready) != 2 || ready[0] != prewarm.SessionID || ready[1] != prewarm.SessionFile {
		t.Fatalf("result %+v ready %v", prewarm, ready)
	}
	info, err := agentrpc.ReadSession(prewarm.SessionFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(info.Meta) != `{"kind":"prewarm","prewarm":"p1"}` {
		t.Fatalf("meerkat-meta from MEERKAT_META = %s", info.Meta)
	}

	spec.ForkFrom = prewarm.SessionFile
	spec.Meta = json.RawMessage(`{"kind":"lookup","prewarm":"p1"}`)
	spec.OnReady = nil
	fork, err := r.Run(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	forked, err := agentrpc.ReadSession(fork.SessionFile)
	if err != nil {
		t.Fatal(err)
	}
	if forked.ParentSession != prewarm.SessionID {
		t.Fatalf("fork parentSession = %q, want %q", forked.ParentSession, prewarm.SessionID)
	}

	spec.ForkFrom = ""
	spec.Env = []string{"FAKE_OMP_PLAN=text", "FAKE_OMP_COMPLETION=meerkat_return_facts"}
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
		"--trusted-extension", "/ext/main.ts",
		"--trusted-extension", "/ext/pool-router.ts",
		"--trusted-extension", "/ext/audit",
		"--no-skills", "--no-rules", "--no-lsp",
	}
	if got := withExtra.Args(spec); !slices.Equal(got, wantExtra) {
		t.Fatalf("populated ExtraExtensions args = %q, want %q", got, wantExtra)
	}
}

func TestProfileDirRejectsNamesOutsideTheProfilesDirectory(t *testing.T) {
	t.Setenv("HOME", "/home/meerkat")
	if got, err := ProfileDir("meerkat-qa"); err != nil || got != "/home/meerkat/.omp/profiles/meerkat-qa/agent" {
		t.Fatalf("ProfileDir = %q, %v", got, err)
	}
	for _, name := range []string{"", "default", "..", "../agent", "/abs", "a b"} {
		if got, err := ProfileDir(name); err == nil {
			t.Fatalf("ProfileDir(%q) = %q, want an error", name, got)
		}
	}
}

func TestRunnerArgsForkInheritsModelAndPrompt(t *testing.T) {
	spec := agentrpc.SessionSpec{
		SessionDir:       "/sessions",
		Model:            "p/m",
		SystemPromptFile: "/prompt.md",
		Tools:            []string{"read", "grep"},
		ForkFrom:         "/sessions/prewarm.jsonl",
	}
	want := []string{
		"--mode", "rpc",
		"--session-dir", "/sessions",
		"--fork", "/sessions/prewarm.jsonl",
		"--trusted-extension", "/ext/main.ts",
		"--no-skills", "--no-rules", "--no-lsp",
	}
	if got := (Runner{Extension: "/ext/main.ts"}).Args(spec); !slices.Equal(got, want) {
		t.Fatalf("fork args = %q, want %q", got, want)
	}
}
