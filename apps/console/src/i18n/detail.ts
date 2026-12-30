import type {
  AgendaDiff,
  AgendaEvent,
  AgendaField,
  AgendaOutcome,
  AgendaReviewEvent,
  AgendaSession,
  AgendaStance,
  AgendaStep,
} from "meerkat-native";
import { sessionKind } from "./common";
import { say } from "./index";

export const reviewEvent = (e: AgendaReviewEvent) =>
  ({
    started: say("开始", "Started"),
    resumed: say("恢复", "Resumed"),
    blocked: say("等前置", "Blocked"),
    failed: say("失败", "Failed"),
    interrupted: say("中断", "Interrupted"),
  })[e];
export const detail = {
  decision: () => say("决策", "Decision"),
  undecided: () => say("尚未定案", "Not decided yet"),
  votes: () => say("表决", "Votes"),
  row: () => say("决策行", "Decision row"),
  body: () => say("正文", "Body"),
  noDraft: () => say("还没有草案", "No draft yet"),
  sessions: () => say("评审会话", "Council sessions"),
  noSessions: () =>
    say("议会最近的会话里没有这个议题的会话", "The council's recent sessions include none for this issue"),
  classification: () => say("分类意见", "Classification"),
  citation: () => say("引用", "Citation"),
  counterexample: () => say("反例", "Counterexample"),
  rulings: () => say("裁决", "Rulings"),
  ruled: (s: string) => say(`裁决：${s}`, `Ruled: ${s}`),
  revisionWhy: (d: AgendaDiff) =>
    say(
      `修订理由：第 ${d.round} 轮${d.objectors.length ? ` ${d.objectors.join("、")} 反对` : "没有席位反对"}${
        d.rulers.length ? ` · 由 ${d.rulers.join("、")} 仲裁` : ""
      }`,
      `Why revised: ${
        d.objectors.length ? `${d.objectors.join(", ")} opposed` : "no seat opposed"
      } in round ${d.round}${d.rulers.length ? ` · ruled by ${d.rulers.join(", ")}` : ""}`,
    ),
  diff: () => say("草案变更", "Draft changes"),
  unchanged: (id: string) => say(`${id} 未变`, `${id} unchanged`),
  invalid: () => say("无法读取的标记", "Unreadable markers"),
  relates: () => say("关系", "Relations"),
  impl: () => say("实现", "Implementations"),
  supersedes: () => say("取代", "Supersedes"),
  round: (n: number) => say(`第 ${n} 轮`, `Round ${n}`),
  step: (s: AgendaStep) => {
    switch (s.kind) {
      case "draft":
        return say(`第 ${s.round} 轮 · 草案 v${s.version}`, `Round ${s.round} · draft v${s.version}`);
      case "revision":
        return say(`修订 v${s.from} → v${s.to}`, `Revision v${s.from} → v${s.to}`);
    }
    return s satisfies never;
  },
  session: (s: AgendaSession) => [sessionKind(s.kind), s.seat].filter(Boolean).join(" · "),
  comment: () => say("评论", "Comment"),
  noReason: () => say("投票评论在标记之上没有正文", "The vote comment has no text above its marker"),
  event: (e: AgendaEvent) => {
    switch (e.kind) {
      case "superseded":
        return say(`被 ${e.by} 取代`, `Superseded by ${e.by}`);
      case "review":
        return [reviewEvent(e.event), e.prereq, e.error].filter(Boolean).join(" · ");
    }
    return e satisfies never;
  },
  field: (f: AgendaField) =>
    ({
      what: say("内容", "What"),
      where: say("位置", "Where"),
      how: say("做法", "How"),
      tradeoff: say("取舍", "Trade-off"),
      category: say("分类", "Category"),
    })[f],
  outcome: (o: AgendaOutcome) =>
    ({ passed: say("通过", "Passed"), rejected: say("未通过", "Rejected"), withdrawn: say("撤回", "Withdrawn") })[o],
};
export const glyph = { approve: "✓", oppose: "✕", veto: "⊘", counterexample: "?", pending: "·" } satisfies Record<
  AgendaStance,
  string
>;
export const stance = (s: AgendaStance) =>
  ({
    approve: say("赞成", "Approve"),
    oppose: say("反对", "Oppose"),
    veto: say("否决", "Veto"),
    counterexample: detail.counterexample(),
    pending: say("未投", "Not voted"),
  })[s];
export const cellLabel = (seat: string, row: string, s: AgendaStance) => `${seat} · ${row} · ${stance(s)}`;
