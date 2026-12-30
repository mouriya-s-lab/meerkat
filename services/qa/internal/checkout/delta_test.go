package checkout

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
)

func TestDeltaCleanBehindAddModifyRenameDelete(t *testing.T) {
	o := origin(t)
	c1 := o.Commit(t, "main", "README.md", "v1")
	o.Commit(t, "main", "old.txt", "keep")
	cPrewarm := o.Commit(t, "main", "move.txt", "move me with enough unique content for git rename detection")

	m := New(t.TempDir())
	_, _, relPrewarm := synced(t, m, "main")
	relPrewarm()

	clean, err := m.Delta(context.Background(), "o/r", cPrewarm, cPrewarm, DefaultMaxDeltaFiles)
	if err != nil {
		t.Fatal(err)
	}
	if clean.Kind != DeltaClean || clean.PrewarmCommit != cPrewarm || clean.HeadCommit != cPrewarm || clean.CommitsBehind != 0 || len(clean.Files) != 0 {
		t.Fatalf("clean delta = %+v", clean)
	}

	o.Commit(t, "main", "README.md", "v2")
	o.Commit(t, "main", "added/new.go", "package added\n")
	o.Rename(t, "main", "move.txt", "moved/renamed.txt")
	cHead := o.Delete(t, "main", "old.txt")

	_, syncedCommit, relHead := synced(t, m, "main")
	defer relHead()
	if syncedCommit != cHead {
		t.Fatalf("synced commit = %s, want %s", syncedCommit, cHead)
	}

	d, err := m.Delta(context.Background(), "o/r", cPrewarm, cHead, DefaultMaxDeltaFiles)
	if err != nil {
		t.Fatal(err)
	}
	if d.Kind != DeltaBehind || d.PrewarmCommit != cPrewarm || d.HeadCommit != cHead || d.CommitsBehind != 4 || d.Truncated || d.TotalFiles != 4 {
		t.Fatalf("behind delta = %+v", d)
	}
	want := []ChangedFile{
		{Status: FileModified, Path: "README.md"},
		{Status: FileAdded, Path: "added/new.go"},
		{Status: FileRenamed, Path: "moved/renamed.txt", OldPath: "move.txt"},
		{Status: FileDeleted, Path: "old.txt"},
	}
	for _, w := range want {
		if !slices.Contains(d.Files, w) {
			t.Fatalf("delta files = %+v, missing %+v", d.Files, w)
		}
	}
	if c1 == "" {
		t.Fatal("c1 empty")
	}
}

func TestDeltaTruncatesAtMaxFiles(t *testing.T) {
	o := origin(t)
	cPrewarm := o.Commit(t, "main", "prewarm.txt", "prewarm")
	var cHead string
	for i := range 5 {
		cHead = o.Commit(t, "main", fmt.Sprintf("f%d.txt", i), fmt.Sprintf("body-%d", i))
	}
	m := New(t.TempDir())
	_, _, rel := synced(t, m, "main")
	defer rel()

	d, err := m.Delta(context.Background(), "o/r", cPrewarm, cHead, 3)
	if err != nil {
		t.Fatal(err)
	}
	if d.Kind != DeltaBehind || !d.Truncated || d.TotalFiles != 5 || len(d.Files) != 3 || d.CommitsBehind != 5 {
		t.Fatalf("truncated delta = %+v", d)
	}
}

func TestDeltaDivergedOnForcePush(t *testing.T) {
	o := origin(t)
	cPrewarm := o.Commit(t, "main", "README.md", "v1")
	m := New(t.TempDir())
	_, _, rel1 := synced(t, m, "main")
	rel1()

	cOrphan := o.ForcePushOrphan(t, "main", "FRESH.md", "rewritten history")
	_, _, rel2 := synced(t, m, "main")
	defer rel2()

	d, err := m.Delta(context.Background(), "o/r", cPrewarm, cOrphan, DefaultMaxDeltaFiles)
	if err != nil {
		t.Fatal(err)
	}
	if d.Kind != DeltaDiverged || d.PrewarmCommit != cPrewarm || d.HeadCommit != cOrphan || len(d.Files) != 0 {
		t.Fatalf("diverged delta = %+v", d)
	}
}

func TestLocalDeltaNonBlockingWithoutFetch(t *testing.T) {
	o := origin(t)
	cPrewarm := o.Commit(t, "main", "README.md", "v1")
	m := New(t.TempDir())
	_, _, rel := synced(t, m, "main")
	rel()

	cRemote := o.Commit(t, "main", "README.md", "v2")
	d, ok, err := m.LocalDelta(context.Background(), "o/r", cPrewarm, cRemote, DefaultMaxDeltaFiles)
	if err != nil {
		t.Fatal(err)
	}
	if ok || d.Kind != DeltaBehind || d.PrewarmCommit != cPrewarm || d.HeadCommit != cRemote {
		t.Fatalf("LocalDelta before fetch = (%+v, %v), want unsynced Behind", d, ok)
	}

	_, _, rel2 := synced(t, m, "main")
	defer rel2()
	d, ok, err = m.LocalDelta(context.Background(), "o/r", cPrewarm, cRemote, DefaultMaxDeltaFiles)
	if err != nil {
		t.Fatal(err)
	}
	if !ok || d.Kind != DeltaBehind || d.CommitsBehind != 1 || len(d.Files) != 1 || d.Files[0].Path != "README.md" {
		t.Fatalf("LocalDelta after fetch = (%+v, %v)", d, ok)
	}
}

func TestStableBranchWorktreeReusesCwdAndOverflowsWhenLeased(t *testing.T) {
	o := origin(t)
	o.Commit(t, "main", "AGENTS.md", "rules")
	o.Commit(t, "main", "stale.txt", "drop me")
	c1 := o.Commit(t, "main", "README.md", "v1")
	m := New(t.TempDir())

	warmDir, got1, relWarm, err := m.SyncStable(context.Background(), "o/r", "main")
	if err != nil {
		t.Fatal(err)
	}
	if got1 != c1 || read(t, filepath.Join(warmDir, "README.md")) != "v1" {
		t.Fatalf("SyncStable = %s @ %s", warmDir, got1)
	}
	relWarm()

	o.Delete(t, "main", "stale.txt")
	c2 := o.Commit(t, "main", "README.md", "v2")
	fork1Dir, got2, relFork1, err := m.SyncForFork(context.Background(), "o/r", "main")
	if err != nil {
		t.Fatal(err)
	}
	if got2 != c2 || fork1Dir != warmDir {
		t.Fatalf("SyncForFork when idle = %s @ %s, want stable dir %s @ %s", fork1Dir, got2, warmDir, c2)
	}
	if read(t, filepath.Join(fork1Dir, "README.md")) != "v2" {
		t.Fatalf("stable dir README = %q, want v2", read(t, filepath.Join(fork1Dir, "README.md")))
	}
	if exists(t, filepath.Join(fork1Dir, "stale.txt")) {
		t.Fatalf("deleted file stale.txt lingered in stable worktree")
	}

	c3 := o.Commit(t, "main", "README.md", "v3")
	fork2Dir, got3, relFork2, err := m.SyncForFork(context.Background(), "o/r", "main")
	if err != nil {
		t.Fatal(err)
	}
	if got3 != c3 || fork2Dir == warmDir {
		t.Fatalf("concurrent SyncForFork = %s @ %s, want isolated overflow dir != %s", fork2Dir, got3, warmDir)
	}
	if read(t, filepath.Join(fork1Dir, "README.md")) != "v2" {
		t.Fatalf("leased stable dir mutated to %q", read(t, filepath.Join(fork1Dir, "README.md")))
	}
	if read(t, filepath.Join(fork2Dir, "README.md")) != "v3" {
		t.Fatalf("overflow dir README = %q, want v3", read(t, filepath.Join(fork2Dir, "README.md")))
	}

	relFork1()
	relFork2()

	fork3Dir, got3b, relFork3, err := m.SyncForFork(context.Background(), "o/r", "main")
	if err != nil {
		t.Fatal(err)
	}
	defer relFork3()
	if got3b != c3 || fork3Dir != warmDir || read(t, filepath.Join(fork3Dir, "README.md")) != "v3" {
		t.Fatalf("SyncForFork after release = %s @ %s, want stable dir %s with v3", fork3Dir, got3b, warmDir)
	}
}
