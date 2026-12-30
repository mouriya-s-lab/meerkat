package configtest

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config"
)

const (
	FirstAgent  = "product-opus"
	SecondAgent = "product-gpt"
)

func Example(t testing.TB, ompBin string) *config.Config {
	t.Helper()
	return load(t, ompBin, nil)
}

func TwoAgents(t testing.TB, ompBin string) *config.Config {
	t.Helper()
	return load(t, ompBin, map[string][2]string{
		"qa/qa.yaml": {
			"launchLink:\n",
			"  - id: " + SecondAgent + "\n    description: second agent\n    prompt: omp/prompts/product-opus.md\n    tools: [read, grep, glob]\nlaunchLink:\n",
		},
		"qa/prewarms.yaml": {
			"  - agent: " + FirstAgent + "\n    repo: mouriya-s-lab/meerkat-e2e-design\n",
			"  - agent: " + SecondAgent + "\n    repo: mouriya-s-lab/meerkat-e2e-code\n    branch: main\n    models: [futureppo-pool/minimax-m3.1-flash]\n" +
				"  - agent: " + FirstAgent + "\n    repo: mouriya-s-lab/meerkat-e2e-design\n",
		},
		"qa/routing.yaml": {
			"    agent: " + FirstAgent + "\n",
			"    agents: [" + FirstAgent + ", " + SecondAgent + "]\n",
		},
	})
}

const AgyModel = "agy/gemini-4-neon:high"

func AgyPrewarms(t testing.TB, bin string) *config.Config {
	t.Helper()
	cfg := load(t, bin, map[string][2]string{
		"qa/runtime.yaml":  {"maxContinuePrompts:", "agy:\n  bin: agy\n  dataDir: agy-data\n  readyTimeoutSeconds: 20\n  exitGraceSeconds: 5\nmaxContinuePrompts:"},
		"qa/prewarms.yaml": {"models: [futureppo-pool/minimax-m3.1-flash]\n    focus:", "models: [" + AgyModel + "]\n    focus:"},
		"qa/routing.yaml":  {"tiers: { simple: futureppo-pool/minimax-m3.1-flash, complex: futureppo-pool/minimax-m3.1-flash }", "tiers: { simple: " + AgyModel + ", complex: " + AgyModel + " }"},
	})
	cfg.Runtime.Agy.Bin, cfg.Runtime.Agy.DataDir = bin, filepath.Join(t.TempDir(), "gemini")
	return cfg
}

func load(t testing.TB, ompBin string, edits map[string][2]string) *config.Config {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("configtest: no caller")
	}
	here := filepath.Dir(file)
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(filepath.Join(here, "../../../../../config.example"))); err != nil {
		t.Fatal(err)
	}
	runtimeFile := filepath.Join(root, "qa/runtime.yaml")
	b, err := os.ReadFile(runtimeFile)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(b), "\n")
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "extension:") {
			lines[i] = "  extension: " + filepath.Join(here, "../../../plugin/index.ts")
		}
	}
	if err := os.WriteFile(runtimeFile, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	for rel, e := range edits {
		p := filepath.Join(root, rel)
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), e[0]) {
			t.Fatalf("configtest: %s does not contain %q", rel, e[0])
		}
		if err := os.WriteFile(p, []byte(strings.Replace(string(b), e[0], e[1], 1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	profileDir := filepath.Join(state, "omp")
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profileDir, "config.yml"), []byte("defaultThinkingLevel: high\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rt := &cfg.Runtime
	rt.Listen = "127.0.0.1:0"
	rt.SessionsDir = filepath.Join(state, "sessions")
	rt.CheckoutsDir = filepath.Join(state, "checkouts")
	rt.OMP.Bin, rt.OMP.ProfileDir = ompBin, profileDir
	rt.OMP.ReadyTimeoutSeconds, rt.OMP.ExitGraceSeconds = 20, 5
	rt.MaxContinuePrompts, rt.SessionTimeoutSeconds = 1, 60
	return cfg
}
