import type { Reach, RewarmView, RuntimeBase, RuntimeDelta, RuntimeReload } from "meerkat-native";
import { baseState, failure, freshnessLabel, shell, status } from "./common";
import { plural, say, thousands } from "./index";

function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 B";
  if (bytes < 1024) return `${Math.round(bytes)} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

function formatRatio(ratio: number): string {
  if (!Number.isFinite(ratio) || ratio < 0) return "—";
  return `${Math.round(ratio * 100)}%`;
}

export const rt = {
  bases: () => say("守护基座", "Guardian bases"),
  noBases: () => say("守护程序没有基座", "The guardians have no bases"),
  select: () => say("选中一个基座，查看它的状态与分叉会话", "Select a base to see its state and its forked sessions"),
  oldest: () => say("最久未预热", "Longest since warmed"),
  forks: (h: number) => say(`最近 ${h} 小时的分叉会话`, `Forked sessions, last ${h} hours`),
  forksShort: (h: number) => say(`分叉 ${h}h`, `Forks ${h}h`),
  model: () => say("模型", "Model"), state: () => say("状态", "State"), warmed: () => say("预热于", "Warmed"),
  incremental: () => say("增量滞后", "Incremental"),
  lag: () => say("代码滞后", "Code lag"),
  reload: () => say("重读比例", "Reload ratio"),
  note: () => say("说明", "Note"),
  baseId: () => say("基座", "Base"), sessionId: () => say("基座会话", "Base session"),
  reasonLabel: (b: RuntimeBase) => {
    switch (b.freshness) {
      case "rewarmRecommended": return freshnessLabel("rewarmRecommended");
      case "stale": return status.stale();
      case "incremental": return freshnessLabel("incremental");
      case "fresh": return rt.note();
      case null: return b.stale ? status.stale() : rt.note();
    }
    return b.freshness satisfies never;
  },
  stateOf: (b: RuntimeBase) => {
    const base = baseState(b.state);
    if (b.state === "ready" && b.freshness) {
      switch (b.freshness) {
        case "fresh": return base;
        case "incremental": return base + say(" · 增量滞后", " · incremental");
        case "rewarmRecommended": return base + say(" · 建议重热", " · rewarm recommended");
        case "stale": return base + say(" · 过期", " · stale");
      }
      return b.freshness satisfies never;
    }
    return base + (b.stale ? say(" · 过期", " · stale") : "");
  },
  deltaSummary: (d: RuntimeDelta) => {
    if (d.diverged) return say("历史分叉", "History diverged");
    if (!d.synced) return say("远端已推进（待同步）", "Remote moved (unsynced)");
    if (d.commitsBehind > 0 || d.changedFiles > 0) {
      return say(
        `滞后 ${d.commitsBehind} 提交 · ${d.changedFiles} 文件`,
        `${d.commitsBehind} ${plural(d.commitsBehind, "commit", "commits")} behind · ${d.changedFiles} ${plural(d.changedFiles, "file", "files")}`,
      );
    }
    return say("已同步最新提交", "Up to date");
  },
  deltaDetail: (d: RuntimeDelta) => {
    const summary = rt.deltaSummary(d);
    if (d.baseCommit && d.headCommit && d.baseCommit !== d.headCommit) {
      return `${summary} · ${d.baseCommit.slice(0, 7)} → ${d.headCommit.slice(0, 7)}`;
    }
    return summary;
  },
  reloadShort: (r: RuntimeReload | null) => {
    if (!r || r.forkSamples <= 0 || r.baseReadBytes <= 0 || !Number.isFinite(r.avgReloadRatio)) return "—";
    return formatRatio(r.avgReloadRatio);
  },
  reloadDetail: (r: RuntimeReload | null) => {
    if (!r || (r.baseReadBytes <= 0 && r.forkSamples <= 0)) {
      return say("暂无重读样本", "No reload samples yet");
    }
    const tokens = r.baseContextTokens > 0
      ? say(`（${thousands(r.baseContextTokens)} tokens）`, ` (${thousands(r.baseContextTokens)} tokens)`)
      : "";
    const volume = say(`基座 ${formatBytes(r.baseReadBytes)}${tokens}`, `base ${formatBytes(r.baseReadBytes)}${tokens}`);
    if (r.forkSamples <= 0) {
      return `${volume} · ${say("暂无分叉样本", "no fork samples")}`;
    }
    if (r.baseReadBytes <= 0) {
      return `${volume} · ${say("无基座读入基准", "no base read baseline")}`;
    }
    return `${volume} · ${say(
      `均值 ${formatRatio(r.avgReloadRatio)} · 峰值 ${formatRatio(r.maxReloadRatio)}（${r.forkSamples} 次分叉）`,
      `avg ${formatRatio(r.avgReloadRatio)} · max ${formatRatio(r.maxReloadRatio)} (${r.forkSamples} ${plural(r.forkSamples, "fork", "forks")})`,
    )}`;
  },
  lastFailure: () => say("上次预热失败", "Last warm failed"),
  rewarm: () => say("重新预热", "Rewarm"), confirm: () => say("重新预热基座？", "Rewarm the base?"), cancel: () => say("取消", "Cancel"),
  detail: (b: RuntimeBase) => say(`守护者：${b.guardian}\n仓库：${b.repo}\n模型：${b.model}\n\n会清空该基座的缓存前缀，后续分叉首轮要重新读入。`, `Guardian: ${b.guardian}\nRepository: ${b.repo}\nModel: ${b.model}\n\nThis clears the base's cached prefix; the next forks read it in again on their first turn.`),
  sending: () => say("正在请求重新预热…", "Asking for a rewarm…"),
  forkCount: (n: number, failed: number) => say(`${n} 个`, `${n}`) + (failed ? say(` · ${failed} 失败`, ` · ${failed} failed`) : ""),
  all: (n: number) => say(`在会话页查看全部 ${n} 个`, `View all ${n} on the Sessions page`),
  programs: () => say("程序", "Programs"), up: (duration: string) => say(`运行 ${duration}`, `up ${duration}`),
  checked: (age: string) => say(`${age}检查`, `checked ${age}`), limits: () => say("限额", "Limits"),
  limited: (h: number, n: number) => say(`${h} 小时 ${n} 个会话`, `${n} ${plural(n, "session", "sessions")} in ${h} h`),
  limitedNote: () => say("会话错误里含 429 的会话数；模型供应商不公开余量", "Sessions whose errors contain 429; model providers do not publish their allowance"),
};

export function reachLabel(reach: Reach): string {
  switch (reach) {
    case "checking": return shell.checking();
    case "online": return status.online();
    case "unreachable": return status.unreachable();
  }
  return reach satisfies never;
}

export function rewarmResult(outcome: RewarmView): string {
  switch (outcome.kind) {
    case "started": return say("已开始重新预热", "Rewarm started");
    case "warming": return say("该基座已在预热，请等它完成", "This base is warming already; wait for it to finish");
    case "unknown": return say("守护程序没有这个基座", "The guardians have no such base");
    case "failed": return say("请求失败：", "Request failed: ") + failure(outcome.error);
    case "notReady": return say("控制台尚未就绪", "The console is not ready");
  }
  return outcome satisfies never;
}
