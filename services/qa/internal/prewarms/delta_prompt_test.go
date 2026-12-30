package prewarms

import (
	"strings"
	"testing"

	"github.com/mouriya-s-lab/meerkat/services/qa/internal/checkout"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/sessions"
)

func TestAppendDeltaNoticeExhaustive(t *testing.T) {
	base := "original opening"
	if got := AppendDeltaNotice(base, checkout.Delta{Kind: checkout.DeltaClean, PrewarmCommit: "1111111222", HeadCommit: "1111111222"}); got != base {
		t.Fatalf("clean opening = %q, want unchanged %q", got, base)
	}

	behind := AppendDeltaNotice(base, checkout.Delta{
		Kind:          checkout.DeltaBehind,
		PrewarmCommit: "1111111aaa",
		HeadCommit:    "2222222bbb",
		CommitsBehind: 3,
		TotalFiles:    10,
		Truncated:     true,
		Files: []checkout.ChangedFile{
			{Status: checkout.FileAdded, Path: "a.go"},
			{Status: checkout.FileModified, Path: "b.go"},
			{Status: checkout.FileDeleted, Path: "c.go"},
			{Status: checkout.FileRenamed, OldPath: "old.go", Path: "new.go"},
		},
	})
	for _, want := range []string{
		"预热会话", "1111111", "2222222", "3",
		"- A a.go", "- M b.go", "- D c.go", "- R old.go -> new.go",
		"4 / 共 10", "read", "已删除",
	} {
		if !strings.Contains(behind, want) {
			t.Fatalf("behind notice missing %q:\n%s", want, behind)
		}
	}

	diverged := AppendDeltaNotice(base, checkout.Delta{
		Kind:          checkout.DeltaDiverged,
		PrewarmCommit: "1111111aaa",
		HeadCommit:    "3333333ccc",
	})
	for _, want := range []string{"预热会话", "1111111", "3333333", "分叉"} {
		if !strings.Contains(diverged, want) {
			t.Fatalf("diverged notice missing %q:\n%s", want, diverged)
		}
	}

	syncFailed := AppendDeltaNotice(base, checkout.Delta{
		Kind:          checkout.DeltaSyncFailed,
		PrewarmCommit: "1111111aaa",
		SyncError:     "remote offline",
	})
	for _, want := range []string{"预热快照", "1111111", "remote offline", "同步远端分支失败"} {
		if !strings.Contains(syncFailed, want) {
			t.Fatalf("syncFailed notice missing %q:\n%s", want, syncFailed)
		}
	}
}

func TestApplyDeltaMeta(t *testing.T) {
	var m sessions.Meta
	ApplyDeltaMeta(&m, checkout.Delta{
		Kind:          checkout.DeltaBehind,
		PrewarmCommit: "aaa",
		HeadCommit:    "bbb",
		CommitsBehind: 5,
		TotalFiles:    12,
		Files:         []checkout.ChangedFile{{Status: checkout.FileModified, Path: "x.go"}},
	})
	if m.HeadCommit != "bbb" || m.CommitsBehind != 5 || m.ChangedFileCount != 12 {
		t.Fatalf("behind meta = %+v", m)
	}

	var sf sessions.Meta
	ApplyDeltaMeta(&sf, checkout.Delta{Kind: checkout.DeltaSyncFailed, PrewarmCommit: "aaa", SyncError: "err"})
	if sf.HeadCommit != "" || sf.CommitsBehind != 0 || sf.ChangedFileCount != 0 {
		t.Fatalf("sync failed meta = %+v, want empty delta fields", sf)
	}
}
