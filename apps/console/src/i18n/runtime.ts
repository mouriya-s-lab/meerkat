import type { Reach, RewarmView, RuntimeDelta, RuntimeForkRead, RuntimePrewarm } from "meerkat-native";
import { failure, freshnessLabel, prewarmState, shell, status } from "./common";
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
  prewarms: () => say("预热会话", "Prewarm sessions"),
  noPrewarms: () => say("问答服务没有预热会话", "QA has no prewarm sessions"),
  select: () => say("选中一个预热会话，查看它的状态与分叉会话", "Select a prewarm session to see its state and its forked sessions"),
  oldest: () => say("最久未预热", "Longest since warmed"),
  forks: (h: number) => say(`最近 ${h} 小时的分叉会话`, `Forked sessions, last ${h} hours`),
  forksShort: (h: number) => say(`分叉 ${h}h`, `Forks ${h}h`),
  model: () => say("模型", "Model"), state: () => say("状态", "State"), warmed: () => say("预热于", "Warmed"),
  incremental: () => say("增量同步", "Incremental"),
  lag: () => say("代码滞后", "Code lag"),
  forkRead: () => say("分叉补读比例", "Fork read ratio"),
  note: () => say("说明", "Note"),
  prewarmId: () => say("预热会话", "Prewarm"), sessionId: () => say("预热会话 ID", "Prewarm session"),
  reasonLabel: (p: RuntimePrewarm) => {
    switch (p.freshness) {
      case "rewarmRecommended": return freshnessLabel("rewarmRecommended");
      case "stale": return status.stale();
      case "incremental": return freshnessLabel("incremental");
      case "fresh": return rt.note();
      case null: return p.stale ? status.stale() : rt.note();
    }
    return p.freshness satisfies never;
  },
  stateOf: (p: RuntimePrewarm) => {
    const label = prewarmState(p.state);
    if (p.state === "ready" && p.freshness) {
      switch (p.freshness) {
        case "fresh": return label;
        case "incremental": return label + say(" · 增量同步", " · incremental");
        case "rewarmRecommended": return label + say(" · 建议重新预热", " · rewarm recommended");
        case "stale": return label + say(" · 过期", " · stale");
      }
      return p.freshness satisfies never;
    }
    return label + (p.stale ? say(" · 过期", " · stale") : "");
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
    if (d.prewarmCommit && d.headCommit && d.prewarmCommit !== d.headCommit) {
      return `${summary} · ${d.prewarmCommit.slice(0, 7)} → ${d.headCommit.slice(0, 7)}`;
    }
    return summary;
  },
  forkReadShort: (r: RuntimeForkRead | null) => {
    if (!r || r.forkSamples <= 0 || r.prewarmReadBytes <= 0 || !Number.isFinite(r.avgForkReadRatio)) return "—";
    return formatRatio(r.avgForkReadRatio);
  },
  forkReadDetail: (r: RuntimeForkRead | null) => {
    if (!r || (r.prewarmReadBytes <= 0 && r.forkSamples <= 0)) {
      return say("暂无分叉补读样本", "No fork read samples yet");
    }
    const tokens = r.prewarmContextTokens > 0
      ? say(`（${thousands(r.prewarmContextTokens)} tokens）`, ` (${thousands(r.prewarmContextTokens)} tokens)`)
      : "";
    const volume = say(`预热 ${formatBytes(r.prewarmReadBytes)}${tokens}`, `prewarm ${formatBytes(r.prewarmReadBytes)}${tokens}`);
    if (r.forkSamples <= 0) {
      return `${volume} · ${say("暂无分叉样本", "no fork samples")}`;
    }
    if (r.prewarmReadBytes <= 0) {
      return `${volume} · ${say("无预热读入基准", "no prewarm read baseline")}`;
    }
    return `${volume} · ${say(
      `均值 ${formatRatio(r.avgForkReadRatio)} · 峰值 ${formatRatio(r.maxForkReadRatio)}（${r.forkSamples} 次分叉）`,
      `avg ${formatRatio(r.avgForkReadRatio)} · max ${formatRatio(r.maxForkReadRatio)} (${r.forkSamples} ${plural(r.forkSamples, "fork", "forks")})`,
    )}`;
  },
  lastFailure: () => say("上次预热失败", "Last warm failed"),
  rewarm: () => say("重新预热", "Rewarm"), confirm: () => say("重新预热会话？", "Rewarm this prewarm session?"), cancel: () => say("取消", "Cancel"),
  detail: (p: RuntimePrewarm) => say(`问答角色：${p.agent}\n仓库：${p.repo}\n模型：${p.model}\n\n会清空该预热会话的缓存前缀，后续分叉首轮要重新读入。`, `QA agent: ${p.agent}\nRepository: ${p.repo}\nModel: ${p.model}\n\nThis clears the prewarm session's cached prefix; the next forks read it in again on their first turn.`),
  sending: () => say("正在请求重新预热…", "Asking for a rewarm…"),
  forkCount: (n: number, failed: number) => say(`${n} 个`, `${n}`) + (failed ? say(` · ${failed} 失败`, ` · ${failed} failed`) : ""),
  all: (n: number) => say(`在会话页查看全部 ${n} 个`, `View all ${n} on the Sessions page`),
  services: () => say("服务", "Services"), up: (duration: string) => say(`运行 ${duration}`, `up ${duration}`),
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
    case "warming": return say("该预热会话已在预热，请等它完成", "This prewarm session is warming already; wait for it to finish");
    case "unknown": return say("问答服务没有这个预热会话", "QA has no such prewarm session");
    case "failed": return say("请求失败：", "Request failed: ") + failure(outcome.error);
    case "notReady": return say("控制台尚未就绪", "The console is not ready");
  }
  return outcome satisfies never;
}
