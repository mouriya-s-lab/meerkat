package origintest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type Repo struct {
	bare, work string
}

func Redirect(t testing.TB) string {
	t.Helper()
	base := t.TempDir()
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url.file://"+base+"/.insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", "https://github.com/")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	return base
}

func New(t testing.TB, base, repo string) *Repo {
	t.Helper()
	r := &Repo{bare: filepath.Join(base, filepath.FromSlash(repo)+".git"), work: filepath.Join(t.TempDir(), "work")}
	if err := os.MkdirAll(r.bare, 0o755); err != nil {
		t.Fatal(err)
	}
	Git(t, r.bare, "init", "--bare")
	Git(t, filepath.Dir(r.work), "clone", r.bare, r.work)
	return r
}

func (r *Repo) Commit(t testing.TB, branch, file, content string) string {
	t.Helper()
	Git(t, r.work, "checkout", "-B", branch)
	if err := os.WriteFile(filepath.Join(r.work, file), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	Git(t, r.work, "add", file)
	Git(t, r.work, "commit", "-m", content)
	Git(t, r.work, "push", "--force", "origin", branch)
	return Git(t, r.work, "rev-parse", "HEAD")
}

func Git(t testing.TB, dir string, args ...string) string {
	t.Helper()
	args = append([]string{
		"-c", "user.name=t", "-c", "user.email=t@example.com",
		"-c", "init.defaultBranch=main", "-c", "commit.gpgsign=false",
	}, args...)
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}
