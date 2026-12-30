package prewarms

import (
	"fmt"
	"strings"

	"github.com/mouriya-s-lab/meerkat/services/qa/internal/checkout"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/sessions"
)

func AppendDeltaNotice(opening string, d checkout.Delta) string {
	notice := formatDeltaNotice(d)
	if notice == "" {
		return opening
	}
	if strings.HasSuffix(opening, "\n") {
		return opening + "\n" + notice
	}
	return opening + "\n\n" + notice
}

func formatDeltaNotice(d checkout.Delta) string {
	switch d.Kind {
	case "", checkout.DeltaClean:
		return ""
	case checkout.DeltaBehind:
		var b strings.Builder
		fmt.Fprintf(&b, "仓库增量提示：预热会话建立于提交 `%s`，当前工作目录已更新至提交 `%s`（滞后 %d 个提交）。\n", short(d.PrewarmCommit), short(d.HeadCommit), d.CommitsBehind)
		b.WriteString("仓库主干架构与未变更文件沿用预热会话认知；涉及以下变更文件时，必须先用 read 读取当前工作目录中的最新内容再引用路径与行号；标记为 D 的文件已删除，不可再引用。\n")
		if len(d.Files) > 0 {
			b.WriteString("变更文件清单：\n")
			for _, f := range d.Files {
				if f.Status == checkout.FileRenamed && f.OldPath != "" {
					fmt.Fprintf(&b, "- %s %s -> %s\n", f.Status, f.OldPath, f.Path)
				} else {
					fmt.Fprintf(&b, "- %s %s\n", f.Status, f.Path)
				}
			}
		}
		if d.Truncated {
			fmt.Fprintf(&b, "（变更文件过多，仅列出前 %d / 共 %d 个；未列出文件同样可能已变化，引用前请先重读当前工作目录确认。）\n", len(d.Files), d.TotalFiles)
		}
		return b.String()
	case checkout.DeltaDiverged:
		return fmt.Sprintf("仓库增量提示：预热会话提交 `%s` 不是当前提交 `%s` 的祖先（分支历史已分叉或被强推），无法提供可靠增量文件清单；引用任何代码路径或行号前请先直接读取当前工作目录核对。\n", short(d.PrewarmCommit), short(d.HeadCommit))
	case checkout.DeltaSyncFailed:
		return fmt.Sprintf("仓库增量提示：同步远端分支失败（%s），当前工作目录仍停留在预热会话提交 `%s`，不代表远端最新提交；作答时请明确说明依据的是该预热快照。\n", d.SyncError, short(d.PrewarmCommit))
	default:
		panic(fmt.Sprintf("unhandled delta kind %q", d.Kind))
	}
}

func ApplyDeltaMeta(meta *sessions.Meta, d checkout.Delta) {
	if meta == nil {
		return
	}
	switch d.Kind {
	case "", checkout.DeltaClean:
		meta.HeadCommit = d.HeadCommit
	case checkout.DeltaBehind:
		meta.HeadCommit = d.HeadCommit
		meta.CommitsBehind = d.CommitsBehind
		count := d.TotalFiles
		if count == 0 {
			count = len(d.Files)
		}
		meta.ChangedFileCount = count
	case checkout.DeltaDiverged:
		meta.HeadCommit = d.HeadCommit
	case checkout.DeltaSyncFailed:
	default:
		panic(fmt.Sprintf("unhandled delta kind %q", d.Kind))
	}
}
