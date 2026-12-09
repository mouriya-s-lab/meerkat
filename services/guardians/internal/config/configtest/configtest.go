package configtest

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/config"
)

func Example(t testing.TB, ompBin string) *config.Config {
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
	runtimeFile := filepath.Join(root, "guardians/runtime.yaml")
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
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	agentDir := filepath.Join(state, "omp")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "config.yml"), []byte("defaultThinkingLevel: high\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rt := &cfg.Runtime
	rt.Listen = "127.0.0.1:0"
	rt.SessionsDir = filepath.Join(state, "sessions")
	rt.CheckoutsDir = filepath.Join(state, "checkouts")
	rt.OMP.Bin, rt.OMP.AgentDir = ompBin, agentDir
	rt.OMP.ReadyTimeoutSeconds, rt.OMP.ExitGraceSeconds = 20, 5
	rt.MaxContinuePrompts, rt.SessionTimeoutSeconds = 1, 60
	return cfg
}
