package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mouriya-s-lab/meerkat/packages/omprpc/fakeomp"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/checkout/origintest"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config/configtest"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/github"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/sessions"
)

func TestMain(m *testing.M) {
	if os.Getenv("FAKE_OMP_PLAN") != "" {
		os.Exit(fakeomp.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

type pendingQuestion struct {
	repo     string
	issue    github.Issue
	question github.Comment
}

func (g pendingQuestion) Issue(context.Context, string, int) (github.Issue, error) {
	return g.issue, nil
}

func (g pendingQuestion) OpenIssues(_ context.Context, repo string) ([]github.Issue, error) {
	if repo != g.repo {
		return nil, nil
	}
	return []github.Issue{g.issue}, nil
}

func (g pendingQuestion) Comments(_ context.Context, repo string, n int) ([]github.Comment, error) {
	if repo != g.repo || n != g.issue.Number {
		return nil, nil
	}
	return []github.Comment{g.question}, nil
}

func TestQuestionsPendingAtStartRunOnceTheirPrewarmIsWarm(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_OMP_PLAN", "complete")
	t.Setenv("FAKE_OMP_DELAY_MS", "300")
	cfg := configtest.Example(t, exe)
	git := origintest.Redirect(t)
	for _, p := range cfg.Prewarms {
		origintest.New(t, git, p.Repo).Commit(t, p.Branch, "README.md", "v1")
	}
	repo := cfg.Repos.Code[0].Repo
	gh := pendingQuestion{
		repo:     repo,
		issue:    github.Issue{Number: 4, Title: "t", Body: "b"},
		question: github.Comment{ID: 901, Body: "Which file is the entry point?\n\n<!-- meerkat:question {\"v\":1,\"tier\":\"simple\",\"session\":\"w\"} -->"},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, err := newServices(ctx, cfg, gh, sessions.Runners{OMP: sessions.OMPRunner(cfg.Runtime.OMP)})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.start(ctx); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(60 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		files, err := sessions.Matching(filepath.Join(cfg.Runtime.SessionsDir, "question"), func(m *sessions.Meta) bool {
			return m.Kind == sessions.KindQuestion && m.Question == gh.question.ID
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(files) > 0 {
			if _, done := files[0].CompletedAt(cfg.Goals.Question.CompletionTools); done {
				if want := fmt.Sprintf("%s#%d", repo, gh.issue.Number); files[0].Meta.Ref != want {
					t.Fatalf("question session ref = %q, want %s", files[0].Meta.Ref, want)
				}
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("question %d on %s never ran after its prewarm warmed", gh.question.ID, repo)
		}
	}
	cancel()
	s.wait()
}

func TestResolveAuthDir(t *testing.T) {
	t.Run("fallback when unset", func(t *testing.T) {
		t.Setenv("MEERKAT_AUTH_DIR", "")
		if got := resolveAuthDir("/fallback/omp"); got != "/fallback/omp" {
			t.Fatalf("resolveAuthDir = %q, want %q", got, "/fallback/omp")
		}
	})

	t.Run("fallback when whitespace", func(t *testing.T) {
		t.Setenv("MEERKAT_AUTH_DIR", "  \t\n ")
		if got := resolveAuthDir("/fallback/omp"); got != "/fallback/omp" {
			t.Fatalf("resolveAuthDir = %q, want %q", got, "/fallback/omp")
		}
	})

	t.Run("uses trimmed env var", func(t *testing.T) {
		t.Setenv("MEERKAT_AUTH_DIR", " /var/lib/meerkat-auth ")
		if got := resolveAuthDir("/fallback/omp"); got != "/var/lib/meerkat-auth" {
			t.Fatalf("resolveAuthDir = %q, want %q", got, "/var/lib/meerkat-auth")
		}
	})
}
