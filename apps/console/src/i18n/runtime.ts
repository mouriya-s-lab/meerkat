import type { Reach, RewarmView, RuntimeBase } from "meerkat-native";
import { baseState, failure, shell, status } from "./common";
import { plural, say } from "./index";

export const rt = {
  bases: () => say("守护基座", "Guardian bases"),
  noBases: () => say("守护程序没有基座", "The guardians have no bases"),
  select: () => say("选中一个基座，查看它的状态与分叉会话", "Select a base to see its state and its forked sessions"),
  oldest: () => say("最久未预热", "Longest since warmed"),
  forks: (h: number) => say(`最近 ${h} 小时的分叉会话`, `Forked sessions, last ${h} hours`),
  forksShort: (h: number) => say(`分叉 ${h}h`, `Forks ${h}h`),
  model: () => say("模型", "Model"), state: () => say("状态", "State"), warmed: () => say("预热于", "Warmed"),
  baseId: () => say("基座", "Base"), sessionId: () => say("基座会话", "Base session"),
  stateOf: (b: RuntimeBase) => baseState(b.state) + (b.stale ? say(" · 过期", " · stale") : ""),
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
