import type { AgendaNode, IssueGroup, IssueHeading, IssueStatus, SettledMode } from "meerkat-native";
import { say } from "./index";
import { queueState } from "./common";

export const issues = {
  list: () => say("列表", "List"),
  graph: () => say("依赖图", "Graph"),
  fit: () => say("适应", "Fit"),
  detail: () => say("打开详情", "Open details"),
  github: () => say("在 GitHub 打开", "Open on GitHub"),
  agenda: () => say("议程", "Agenda"),
  title: () => say("标题", "Title"),
  progress: () => say("进度", "Progress"),
  deps: () => say("依赖", "Dependencies"),
  updated: () => say("更新", "Updated"),
  human: () => say("人类", "Human"),
  state: () => say("状态", "State"),
  humanOnly: () => say("仅人类议题", "Human issues only"),
  settled: () => say("已了结", "Settled"),
  on: (on: boolean) => on ? say("开", "On") : say("关", "Off"),
  search: () => say("筛选议程号或标题", "Filter by agenda number or title"),
  empty: () => say("没有符合筛选的议题", "No issue matches the filters"),
  select: () => say("选中一个议题，查看它的状态与依赖", "Select an issue to see its state and dependencies"),
  prerequisites: () => say("前置", "Prerequisites"),
  blocks: () => say("阻塞", "Blocks"),
  ignored: () => say("不计入的 Blocked by", "Blocked by, not counted"),
  notes: () => say("议会备注", "Council notes"),
  none: () => say("无", "None"),
  expand: () => say("展开", "Expand"),
  folded: (n: number) => say(`${n} 个已了结议题已折叠`, `${n} settled ${n === 1 ? "issue" : "issues"} folded`),
  column: (i: number, n: number) =>
    i ? say(`等前置 · ${n}`, `Blocked · ${n}`) : say(`可推进 · ${n}`, `Can proceed · ${n}`),
  count: (n: number, total: number) => say(`${n} 个未了结 · 共 ${total}`, `${n} unsettled · ${total} in all`),
  implemented: (n: AgendaNode) => say(`已实现 ${n.completed}/${n.total}`, `Implemented ${n.completed}/${n.total}`),
  panel: (p: NonNullable<AgendaNode["panel"]>) =>
    say(
      `第 ${p.round} 轮 · 已投 ${p.votes.length}/${p.votes.length + p.pending.length}`,
      `Round ${p.round} · voted ${p.votes.length}/${p.votes.length + p.pending.length}`,
    ),
  summary: (p: NonNullable<AgendaNode["panel"]>) =>
    say(
      `第 ${p.round} 轮${p.version === null ? "" : ` · 草案 v${p.version}`} · 已投 ${p.votes.length}/${
        p.votes.length + p.pending.length
      }`,
      `Round ${p.round}${p.version === null ? "" : ` · draft v${p.version}`} · voted ${p.votes.length}/${
        p.votes.length + p.pending.length
      }`,
    ),
  proposer: (name: string) => say(`提出者 ${name}`, `proposed by ${name}`),
  why: () => say("为什么还没开始", "Why it has not started"),
  waitsNothing: () =>
    say(
      "前置都已了结，等议会下一轮召集。",
      "Every prerequisite is settled; waiting for the council's next round.",
    ),
  waitsOn: (agenda: string, state: string) =>
    say(`等 ${agenda} 定案（${agenda} ${state}）。`, `Waits for ${agenda} to be decided (${agenda}: ${state}).`),
  pending: () => say("待投", "Pending"),
  voted: () => say("已投", "Voted"),
  kind: (human: boolean) => human ? say("人类议题", "Human issue") : say("议程议题", "Agenda issue"),
  zoomIn: () => say("放大", "Zoom in"),
  zoomOut: () => say("缩小", "Zoom out"),
};

export function groupName(g: IssueGroup | null): string {
  switch (g) {
    case null:
      return say("全部", "All");
    case "attention":
      return say("需要处理", "Needs action");
    case "deliberating":
      return say("在审", "Deliberating");
    case "ready":
      return say("可召集", "Ready to convene");
    case "waiting":
      return say("等待", "Waiting");
    case "closed":
      return issues.settled();
  }
  return g satisfies never;
}
export function settledName(s: SettledMode): string {
  switch (s) {
    case "fold":
      return say("折叠", "Fold");
    case "show":
      return say("显示", "Show");
    case "hide":
      return say("隐藏", "Hide");
  }
  return s satisfies never;
}
const unset = (field: string) => say(`未设 ${field}`, `${field} not set`);
export function heading(h: IssueHeading, field: string): string {
  switch (h.kind) {
    case "council":
      return groupName(h.group);
    case "status":
      return h.name ?? unset(field);
    case "issueClosed":
      return queueState("closed");
  }
  return h satisfies never;
}
export function stateName(s: IssueStatus, field: string): string {
  switch (s.kind) {
    case "queue":
      return queueState(s.state);
    case "project": {
      const name = s.status ?? unset(field);
      switch (s.why) {
        case "unlisted":
          return say(`${name}（议会队列未列出）`, `${name} (not in the council queue)`);
        case "unreachable":
          return say(`${name}（议会不可达）`, `${name} (council unreachable)`);
      }
      return s.why satisfies never;
    }
  }
  return s satisfies never;
}
