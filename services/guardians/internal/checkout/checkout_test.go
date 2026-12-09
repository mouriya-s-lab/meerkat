package checkout

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/checkout/origintest"
)

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func exists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Stat(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return err == nil
}

func origin(t *testing.T) *origintest.Repo {
	t.Helper()
	return origintest.New(t, origintest.Redirect(t), "o/r")
}

func synced(t *testing.T, m *Manager, branch string) (string, string, func()) {
	t.Helper()
	dir, commit, release, err := m.Sync(context.Background(), "o/r", branch)
	if err != nil {
		t.Fatal(err)
	}
	return dir, commit, release
}

func TestSyncLeavesEarlierCommitsTreesAlone(t *testing.T) {
	o := origin(t)
	c1 := o.Commit(t, "main", "README.md", "v1")
	m := New(t.TempDir())
	dir1, got1, _ := synced(t, m, "main")
	if got1 != c1 || read(t, filepath.Join(dir1, "README.md")) != "v1" {
		t.Fatalf("first sync = %s at %s, want %s with v1", dir1, got1, c1)
	}
	c2 := o.Commit(t, "main", "README.md", "v2")
	dir2, got2, _ := synced(t, m, "main")
	if got2 != c2 || dir2 == dir1 || read(t, filepath.Join(dir2, "README.md")) != "v2" {
		t.Fatalf("second sync = %s at %s, want a new tree at %s with v2", dir2, got2, c2)
	}
	if got := read(t, filepath.Join(dir1, "README.md")); got != "v1" {
		t.Fatalf("tree of the first sync now reads %q, want v1", got)
	}
}

func TestSyncKeepsBranchesApart(t *testing.T) {
	o := origin(t)
	o.Commit(t, "main", "README.md", "main")
	o.Commit(t, "dev", "README.md", "dev")
	m := New(t.TempDir())
	mainDir, _, _ := synced(t, m, "main")
	devDir, _, _ := synced(t, m, "dev")
	if got := read(t, filepath.Join(mainDir, "README.md")); got != "main" {
		t.Fatalf("main tree reads %q after syncing dev", got)
	}
	if got := read(t, filepath.Join(devDir, "README.md")); got != "dev" {
		t.Fatalf("dev tree reads %q", got)
	}
}

func TestCheckoutRestoresAMissingCheckout(t *testing.T) {
	o := origin(t)
	c1 := o.Commit(t, "main", "README.md", "v1")
	root := t.TempDir()
	m := New(root)
	synced(t, m, "main")
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	dir, _, err := m.Checkout(context.Background(), "o/r", c1)
	if err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(dir, "README.md")); got != "v1" {
		t.Fatalf("restored tree reads %q, want v1", got)
	}
}

func TestCheckoutFetchesACommitTheCloneLacks(t *testing.T) {
	o := origin(t)
	o.Commit(t, "main", "README.md", "v1")
	m := New(t.TempDir())
	synced(t, m, "main")
	c2 := o.Commit(t, "main", "README.md", "v2")
	dir, _, err := m.Checkout(context.Background(), "o/r", c2)
	if err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(dir, "README.md")); got != "v2" {
		t.Fatalf("tree reads %q, want v2", got)
	}
}

func TestCheckoutRejectsANonCommit(t *testing.T) {
	m := New(t.TempDir())
	if _, _, err := m.Checkout(context.Background(), "o/r", "--upload-pack=x"); err == nil || !strings.Contains(err.Error(), "not a commit id") {
		t.Fatalf("err = %v, want not a commit id", err)
	}
}

func TestRemoteHeadNeedsNoCheckout(t *testing.T) {
	o := origin(t)
	c1 := o.Commit(t, "main", "README.md", "v1")
	m := New(t.TempDir())
	if got, err := m.RemoteHead(context.Background(), "o/r", "main"); err != nil || got != c1 {
		t.Fatalf("RemoteHead = %q, %v; want %s", got, err, c1)
	}
}

func TestRemoteHeadDoesNotKeepTheCallersCancellation(t *testing.T) {
	o := origin(t)
	c1 := o.Commit(t, "main", "README.md", "v1")
	m := New(t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := m.RemoteHead(ctx, "o/r", "main"); err != context.Canceled {
		t.Fatalf("RemoteHead(cancelled) err = %v, want context.Canceled", err)
	}
	if got, err := m.RemoteHead(context.Background(), "o/r", "main"); err != nil || got != c1 {
		t.Fatalf("RemoteHead after a cancelled caller = %q, %v; want %s", got, err, c1)
	}
}

func TestPruneKeepsLeasedAndKeptTrees(t *testing.T) {
	o := origin(t)
	o.Commit(t, "main", "README.md", "v1")
	m := New(t.TempDir())
	old, _, releaseOld := synced(t, m, "main")
	releaseOld()
	o.Commit(t, "main", "README.md", "v2")
	leased, _, releaseLeased := synced(t, m, "main")
	o.Commit(t, "main", "README.md", "v3")
	kept, c3, releaseKept := synced(t, m, "main")
	releaseKept()
	if err := m.Prune(context.Background(), "o/r", []string{c3}); err != nil {
		t.Fatal(err)
	}
	if exists(t, old) || !exists(t, leased) || !exists(t, kept) {
		t.Fatalf("after prune: old %v, leased %v, kept %v; want false, true, true", exists(t, old), exists(t, leased), exists(t, kept))
	}
	releaseLeased()
	releaseLeased()
	if err := m.Prune(context.Background(), "o/r", []string{c3}); err != nil {
		t.Fatal(err)
	}
	if exists(t, leased) || !exists(t, kept) {
		t.Fatalf("after release: leased %v, kept %v; want false, true", exists(t, leased), exists(t, kept))
	}
	if list := origintest.Git(t, kept, "worktree", "list"); strings.Contains(list, leased) || strings.Contains(list, old) {
		t.Fatalf("worktree list still names pruned trees:\n%s", list)
	}
}
