package omprpc

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/mouriya-s-lab/meerkat/packages/agentrpc"
)

type Runner struct {
	Bin             string
	Profile         string
	Extension       string
	ExtraExtensions []string
	ReadyTimeout    time.Duration
	ExitGrace       time.Duration
}

var _ agentrpc.Runner = Runner{}

var profilePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func ProfileDir(profile string) (string, error) {
	if !profilePattern.MatchString(profile) || profile == "default" {
		return "", fmt.Errorf("%q is not a named omp profile", profile)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".omp", "profiles", profile, "agent"), nil
}

func (r Runner) Args(s agentrpc.SessionSpec) []string {
	args := []string{"--mode", "rpc", "--session-dir", s.SessionDir}
	if s.ForkFrom != "" {
		args = append(args, "--fork", s.ForkFrom)
	} else {
		args = append(args, "--model", s.Model, "--system-prompt", s.SystemPromptFile)
	}
	args = append(args, "--trusted-extension", r.Extension)
	for _, ext := range r.ExtraExtensions {
		if ext = strings.TrimSpace(ext); ext != "" {
			args = append(args, "--trusted-extension", ext)
		}
	}
	return append(args, "--no-skills", "--no-rules", "--no-lsp")
}

func (r Runner) Run(ctx context.Context, s agentrpc.SessionSpec) (agentrpc.SessionResult, error) {
	env := []string{"OMP_PROFILE=" + r.Profile}
	if len(s.Meta) > 0 {
		env = append(env, "MEERKAT_META="+string(s.Meta))
	}
	return RunSession(ctx, SessionSpec{
		Options:            Options{Bin: r.Bin, Args: r.Args(s), Dir: s.Cwd, Env: append(env, s.Env...)},
		Opening:            s.Opening,
		Continue:           s.Continue,
		CompletionTools:    s.CompletionTools,
		MaxContinuePrompts: s.MaxContinuePrompts,
		ReadyTimeout:       r.ReadyTimeout,
		ExitGrace:          r.ExitGrace,
		MaxDuration:        s.MaxDuration,
		OnReady:            s.OnReady,
	})
}
