package proxy

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/bases"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/checkout"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/sessions"
)

func TestReadResolvesTheConfiguredRepoName(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{
		Runtime:   config.Runtime{SessionsDir: dir},
		Guardians: []config.Guardian{{ID: "g", Prompt: "/p", Tools: []string{"read"}}},
		Bases:     []config.Base{{ID: config.BaseID("g", "o/code", "m1"), Guardian: "g", Repo: "o/code", Model: "m1"}},
		Routes:    []config.Route{{Repo: "o/code", Guardian: "g", Tiers: config.Tiers{Simple: "m1", Complex: "m1"}}},
		Goals:     config.Goals{Base: config.Goal{Tools: []string{"meerkat_base_ready"}}},
		Repos:     config.Repos{Code: []config.CodeRepo{{Repo: "o/code", Cwd: "/w"}}},
	}
	reg := sessions.NewRegistry(cfg.LaunchLink)
	r := New(cfg, reg, bases.New(context.Background(), cfg, reg, checkout.New(filepath.Join(dir, "checkouts"))))
	_, err := r.Read(context.Background(), Request{Seat: "s", Model: "m1", Repo: " O/Code ", Question: "q", Agenda: "o/a#1"})
	var rejected *RejectedError
	if !errors.As(err, &rejected) || rejected.Reason != BaseNotReady {
		t.Fatalf("err = %v, want the configured base of o/code found and not ready", err)
	}
}
