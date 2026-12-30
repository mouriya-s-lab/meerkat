import type { ImplEvent, ImplGroupId, ImplPull, FailureView } from "meerkat-native";
import { failure } from "./common";
import { say } from "./index";
import { agoOf, hm, span } from "./time";

export function groupName(id: ImplGroupId): string {
  switch (id) {
    case "waiting": return say("等答复", "Awaiting reply");
    case "running": return say("进行中", "In progress");
    case "todo": return say("待办", "To do");
    case "done": return say("完成", "Done");
  }
  return id satisfies never;
}

export function pull(p: ImplPull): string {
  const state = { open: say("打开", "open"), closed: say("已关闭", "closed"), merged: say("已合并", "merged") } satisfies Record<ImplPull["state"], string>;
  return `PR #${p.number} ${state[p.state]}`;
}

export function questionHead(e: Extract<ImplEvent, {kind: "question"}>): string {
  const at = e.post.at;
  const head = `${say("提问", "Question")} Q${e.number} · ${at === null ? "" : hm(at)}`;
  if (at === null) return head;
  const taken = e.escalation?.post.at ?? (e.outcome.kind === "waiting" ? null : e.outcome.post.at);
  if (taken === null) return head;
  const d = span(agoOf(at, taken));
  return `${head} · ${e.escalation ? say(`${d}后提为议题`, `escalated after ${d}`) : say(`${d}受理`, `taken in ${d}`)}`;
}

export const impl = {
  select: () => say("选中一个实现 issue，查看它的标记时间线", "Select an implementation issue to see its marker timeline"),
  empty: () => say("Project 里没有实现 issue", "The Project has no implementation issue"),
  body: () => say("正文", "Body"),
  noBody: () => say("正文为空", "The body is empty"),
  timeline: () => say("时间线", "Timeline"),
  noMarkers: () => say("这个 issue 上还没有标记", "This issue has no markers yet"),
  comment: () => say("评论", "Comment"),
  invalid: () => say("无法读取的标记", "Unreadable marker"),
  github: () => say("在 GitHub 打开", "Open on GitHub"),
  agent: () => say("实现 Agent", "Implementation agent"),
  question: () => say("Agent 提问", "Agent asks"),
  reply: () => say("问答答复", "QA reply"),
  from: (s: string) => say(`来自 ${s}`, `from ${s}`),
  escalated: (s: string) => say(`提为议题 ${s}`, `Escalated to ${s}`),
  councilReply: (s: string) => say(`议会答复（${s} 定案）`, `Council reply (${s} decided)`),
  waiting: (s?: string) => s ? say(`等待 ${s} 定案`, `Waiting for ${s} to be decided`) : say("等待问答受理", "Waiting for QA"),
  waits: (s?: string) => s ? say(`提问已提为议题 ${s}`, `Question escalated to ${s}`) : say("提问等问答", "Question waiting for QA"),
  waited: (s: string) => say(`已等 ${s}`, `waited ${s}`),
  questions: (n: number) => say(`${n} 个提问`, `${n} open questions`),
  running: (s: string) => say(`实现 Agent 运行 ${s}`, `implementation agent running ${s}`),
  failed: (e: FailureView) => say(`读取评论失败：${failure(e)}`, `Could not load the comments: ${failure(e)}`),
  started: (first: boolean) => first ? say("开始实现", "Implementation started") : say("恢复实现", "Implementation resumed"),
  session: (id: string, host: string, pid: number) => say(`会话 ${id} · ${host} · pid ${pid}`, `session ${id} · ${host} · pid ${pid}`),
  replaces: (s: string) => say(`取代 ${s}`, `Replaces ${s}`),
  replaced: (s: string) => say(`被 ${s} 取代`, `Replaced by ${s}`),
  superseded: () => say("已取代", "Superseded"),
};
