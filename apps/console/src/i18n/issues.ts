import type { AgendaNode, FinishedMode, IssueGroup, IssueHeading, IssueStatus } from "meerkat-native";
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
  user: () => say("用户", "User"),
  state: () => say("状态", "State"),
  userOnly: () => say("仅用户议题", "User issues only"),
  finished: () => say("已完结", "Finished"),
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
  folded: (n: number) => say(`${n} 个已完结议题已折叠`, `${n} finished ${n === 1 ? "issue" : "issues"} folded`),
  column: (i: number, n: number) =>
    i ? say(`等前置 · ${n}`, `Blocked · ${n}`) : say(`可推进 · ${n}`, `Can proceed · ${n}`),
  count: (n: number, total: number) => say(`${n} 个未完结 · 共 ${total}`, `${n} unfinished · ${total} in all`),
  implemented: (n: AgendaNode) => say(`已实现 ${n.completed}/${n.total}`, `Implemented ${n.completed}/${n.total}`),
  review: (r: NonNullable<AgendaNode["review"]>) =>
    say(
      `第 ${r.round} 轮 · 已投 ${r.votes.length}/${r.votes.length + r.pending.length}`,
      `Round ${r.round} · voted ${r.votes.length}/${r.votes.length + r.pending.length}`,
    ),
  summary: (r: NonNullable<AgendaNode["review"]>) =>
    say(
      `第 ${r.round} 轮${r.version === null ? "" : ` · 草案 v${r.version}`} · 已投 ${r.votes.length}/${
        r.votes.length + r.pending.length
      }`,
      `Round ${r.round}${r.version === null ? "" : ` · draft v${r.version}`} · voted ${r.votes.length}/${
        r.votes.length + r.pending.length
      }`,
    ),
  proposer: (name: string) => say(`提出者 ${name}`, `proposed by ${name}`),
  why: () => say("为什么还没开始", "Why it has not started"),
  waitsNothing: () =>
    say(
      "前置都已完结，等议会下一轮评审。",
      "Every prerequisite is finished; waiting for the council's next round.",
    ),
  waitsOn: (agenda: string, state: string) =>
    say(`等 ${agenda} 定案（${agenda} ${state}）。`, `Waits for ${agenda} to be decided (${agenda}: ${state}).`),
  pending: () => say("待投", "Pending"),
  voted: () => say("已投", "Voted"),
  kind: (user: boolean) => user ? say("用户议题", "User issue") : say("方案议题", "Proposal"),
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
      return say("评审中", "Deliberating");
    case "ready":
      return say("待评审", "Ready");
    case "waiting":
      return say("等待", "Waiting");
    case "closed":
      return issues.finished();
  }
  return g satisfies never;
}
export function finishedName(s: FinishedMode): string {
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
