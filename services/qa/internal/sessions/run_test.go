package sessions

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/mouriya-s-lab/meerkat/packages/acprpc"
	"github.com/mouriya-s-lab/meerkat/packages/omprpc/fakeomp"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config"
)

func TestMain(m *testing.M) {
	if os.Getenv("FAKE_OMP_PLAN") != "" {
		if out := os.Getenv("RUN_TEST_LAUNCH_LINK_OUT"); out != "" {
			if err := os.WriteFile(out, []byte(os.Getenv("MEERKAT_LAUNCH_LINK")), 0o644); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(2)
			}
		}
		if out := os.Getenv("RUN_TEST_COMPLETION_ENV_OUT"); out != "" {
			payload := os.Getenv("MEERKAT_KIND") + "|" + os.Getenv("MEERKAT_COMPLETION_TOOLS")
			if err := os.WriteFile(out, []byte(payload), 0o644); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(2)
			}
		}
		os.Exit(fakeomp.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

func TestRunHandsLaunchLinkAndCompletionEnvToChild(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "launch-link.json")
	envOut := filepath.Join(t.TempDir(), "completion-env.txt")
	link := config.LaunchLink{Base: "http://127.0.0.1:47599", Frontend: config.Frontend{Kind: "terminal"}}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err = NewRegistry(link, Runners{OMP: OMPRunner(config.OMP{Bin: exe, ReadyTimeoutSeconds: 20, ExitGraceSeconds: 5})}).Run(ctx, Spec{
		Model:              "m",
		SessionDir:         t.TempDir(),
		Cwd:                t.TempDir(),
		CompletionTools:    []string{"meerkat_prewarm_ready"},
		Opening:            "open",
		Continue:           "keep going",
		Meta:               Meta{Kind: KindPrewarm, Prewarm: "p"},
		Env:                []string{"FAKE_OMP_PLAN=complete", "RUN_TEST_LAUNCH_LINK_OUT=" + out, "RUN_TEST_COMPLETION_ENV_OUT=" + envOut},
		MaxContinuePrompts: 1,
		MaxDuration:        20 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"base":"http://127.0.0.1:47599","frontend":{"kind":"terminal"}}`; string(got) != want {
		t.Fatalf("MEERKAT_LAUNCH_LINK = %s, want %s", got, want)
	}
	gotEnv, err := os.ReadFile(envOut)
	if err != nil {
		t.Fatal(err)
	}
	if want := "prewarm|meerkat_prewarm_ready"; string(gotEnv) != want {
		t.Fatalf("completion env = %q, want %q", gotEnv, want)
	}
}

func TestRunningCoversASessionFromStartToEnd(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	reg := NewRegistry(config.LaunchLink{}, Runners{OMP: OMPRunner(config.OMP{Bin: exe, ReadyTimeoutSeconds: 20, ExitGraceSeconds: 5})})
	omp := func(model string) bool { return !acprpc.IsAgyModel(model) }
	if reg.Running(omp) || reg.Running(acprpc.IsAgyModel) {
		t.Fatal("an idle registry reports a running session")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := reg.Run(ctx, Spec{
			Model: "m", SessionDir: t.TempDir(), Cwd: t.TempDir(), CompletionTools: []string{"meerkat_prewarm_ready"},
			Opening: "open", Continue: "keep going", Meta: Meta{Kind: KindPrewarm, Prewarm: "p"},
			Env: []string{"FAKE_OMP_PLAN=stall"}, MaxContinuePrompts: 1, MaxDuration: 20 * time.Second,
		})
		done <- err
	}()
	for deadline := time.Now().Add(10 * time.Second); !reg.Running(omp); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("a running omp session is not reported as running")
		}
	}
	if reg.Running(acprpc.IsAgyModel) {
		t.Fatal("an omp session is reported as an agy one")
	}
	cancel()
	if err := <-done; err == nil {
		t.Fatal("a cancelled session completed")
	}
	if reg.Running(omp) {
		t.Fatal("a finished session is still reported as running")
	}
}

func TestOMPRunnerPassesExtraExtensions(t *testing.T) {
	r := OMPRunner(config.OMP{
		Bin:                 "omp",
		Profile:             "meerkat-qa",
		Extension:           "/ext/qa.ts",
		Extensions:          []string{"/ext/pool-router.ts", "/ext/audit.ts"},
		ReadyTimeoutSeconds: 60,
		ExitGraceSeconds:    15,
	})
	want := []string{"/ext/pool-router.ts", "/ext/audit.ts"}
	if !slices.Equal(r.ExtraExtensions, want) {
		t.Fatalf("ExtraExtensions = %q, want %q", r.ExtraExtensions, want)
	}
}
