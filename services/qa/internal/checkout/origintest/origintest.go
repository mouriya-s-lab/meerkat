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
	full := filepath.Join(r.work, file)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	Git(t, r.work, "add", file)
	Git(t, r.work, "commit", "-m", content)
	Git(t, r.work, "push", "--force", "origin", branch)
	return Git(t, r.work, "rev-parse", "HEAD")
}

func (r *Repo) Delete(t testing.TB, branch, file string) string {
	t.Helper()
	Git(t, r.work, "checkout", "-B", branch)
	Git(t, r.work, "rm", file)
	Git(t, r.work, "commit", "-m", "delete "+file)
	Git(t, r.work, "push", "--force", "origin", branch)
	return Git(t, r.work, "rev-parse", "HEAD")
}

func (r *Repo) Rename(t testing.TB, branch, oldFile, newFile string) string {
	t.Helper()
	Git(t, r.work, "checkout", "-B", branch)
	if err := os.MkdirAll(filepath.Dir(filepath.Join(r.work, newFile)), 0o755); err != nil {
		t.Fatal(err)
	}
	Git(t, r.work, "mv", oldFile, newFile)
	Git(t, r.work, "commit", "-m", "rename "+oldFile+" to "+newFile)
	Git(t, r.work, "push", "--force", "origin", branch)
	return Git(t, r.work, "rev-parse", "HEAD")
}

func (r *Repo) ForcePushOrphan(t testing.TB, branch, file, content string) string {
	t.Helper()
	Git(t, r.work, "checkout", "--orphan", branch+"-orphan")
	Git(t, r.work, "rm", "-rf", ".")
	full := filepath.Join(r.work, file)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	Git(t, r.work, "add", file)
	Git(t, r.work, "commit", "-m", "orphan "+content)
	Git(t, r.work, "branch", "-M", branch)
	Git(t, r.work, "push", "--force", "origin", branch)
	return Git(t, r.work, "rev-parse", "HEAD")
}

func (r *Repo) RemoveBare(t testing.TB) {
	t.Helper()
	if err := os.RemoveAll(r.bare); err != nil {
		t.Fatal(err)
	}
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
