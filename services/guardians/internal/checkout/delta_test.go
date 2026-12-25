package checkout

import (
	"context"
	"fmt"
	"slices"
	"testing"
)

func TestDeltaCleanBehindAddModifyRenameDelete(t *testing.T) {
	o := origin(t)
	c1 := o.Commit(t, "main", "README.md", "v1")
	o.Commit(t, "main", "old.txt", "keep")
	cBase := o.Commit(t, "main", "move.txt", "move me with enough unique content for git rename detection")

	m := New(t.TempDir())
	_, _, relBase := synced(t, m, "main")
	relBase()

	clean, err := m.Delta(context.Background(), "o/r", cBase, cBase, DefaultMaxDeltaFiles)
	if err != nil {
		t.Fatal(err)
	}
	if clean.Kind != DeltaClean || clean.BaseCommit != cBase || clean.HeadCommit != cBase || clean.CommitsBehind != 0 || len(clean.Files) != 0 {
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

	d, err := m.Delta(context.Background(), "o/r", cBase, cHead, DefaultMaxDeltaFiles)
	if err != nil {
		t.Fatal(err)
	}
	if d.Kind != DeltaBehind || d.BaseCommit != cBase || d.HeadCommit != cHead || d.CommitsBehind != 4 || d.Truncated || d.TotalFiles != 4 {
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
	cBase := o.Commit(t, "main", "base.txt", "base")
	var cHead string
	for i := range 5 {
		cHead = o.Commit(t, "main", fmt.Sprintf("f%d.txt", i), fmt.Sprintf("body-%d", i))
	}
	m := New(t.TempDir())
	_, _, rel := synced(t, m, "main")
	defer rel()

	d, err := m.Delta(context.Background(), "o/r", cBase, cHead, 3)
	if err != nil {
		t.Fatal(err)
	}
	if d.Kind != DeltaBehind || !d.Truncated || d.TotalFiles != 5 || len(d.Files) != 3 || d.CommitsBehind != 5 {
		t.Fatalf("truncated delta = %+v", d)
	}
}

func TestDeltaDivergedOnForcePush(t *testing.T) {
	o := origin(t)
	cBase := o.Commit(t, "main", "README.md", "v1")
	m := New(t.TempDir())
	_, _, rel1 := synced(t, m, "main")
	rel1()

	cOrphan := o.ForcePushOrphan(t, "main", "FRESH.md", "rewritten history")
	_, _, rel2 := synced(t, m, "main")
	defer rel2()

	d, err := m.Delta(context.Background(), "o/r", cBase, cOrphan, DefaultMaxDeltaFiles)
	if err != nil {
		t.Fatal(err)
	}
	if d.Kind != DeltaDiverged || d.BaseCommit != cBase || d.HeadCommit != cOrphan || len(d.Files) != 0 {
		t.Fatalf("diverged delta = %+v", d)
	}
}

func TestLocalDeltaNonBlockingWithoutFetch(t *testing.T) {
	o := origin(t)
	cBase := o.Commit(t, "main", "README.md", "v1")
	m := New(t.TempDir())
	_, _, rel := synced(t, m, "main")
	rel()

	cRemote := o.Commit(t, "main", "README.md", "v2")
	d, ok, err := m.LocalDelta(context.Background(), "o/r", cBase, cRemote, DefaultMaxDeltaFiles)
	if err != nil {
		t.Fatal(err)
	}
	if ok || d.Kind != DeltaBehind || d.BaseCommit != cBase || d.HeadCommit != cRemote {
		t.Fatalf("LocalDelta before fetch = (%+v, %v), want unsynced Behind", d, ok)
	}

	_, _, rel2 := synced(t, m, "main")
	defer rel2()
	d, ok, err = m.LocalDelta(context.Background(), "o/r", cBase, cRemote, DefaultMaxDeltaFiles)
	if err != nil {
		t.Fatal(err)
	}
	if !ok || d.Kind != DeltaBehind || d.CommitsBehind != 1 || len(d.Files) != 1 || d.Files[0].Path != "README.md" {
		t.Fatalf("LocalDelta after fetch = (%+v, %v)", d, ok)
	}
}
