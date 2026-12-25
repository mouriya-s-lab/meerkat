import type { NeedAction, NeedSubject, OverviewProgram, OverviewProgress, OverviewVerdict, OverviewView } from "meerkat-native";
import { queue, telemetry } from "./auth";
import { apiName, failure, parts, program, queueState, sessionKind, status } from "./common";
import { names, plural, say, sentence, thousands } from "./index";
import { agoOf, clock, hm, span } from "./time";

export const overview = {
  human: () => say("人类", "Human"),
  needs: () => say("需要你处理", "Needs you"), nothing: () => say("没有需要你处理的事", "Nothing needs you"),
  queue: () => say("议会队列", "Council queue"), allIssues: () => say("全部议题", "All issues"),
  emptyQueue: () => say("议会队列里没有未了结的议题", "No unsettled agenda issue in the council queue"),
  unsettled: (n: number) => say(`${n} 个未了结`, `${n} unsettled`),
  programs: () => say("程序", "Programs"), total: () => say("总数", "Total"),
  hours: (h: number) => say(`${h} 小时`, `${h} hours`),
  bases: () => say("守护基座", "Guardian bases"), noBases: () => say("守护程序没有基座", "The guardians have no bases"),
  basesNote: (r: number, n: number, s: number) => say(`${r}/${n} 就绪${s ? ` · ${s} 过期` : ""}`, `${r}/${n} ready${s ? ` · ${s} stale` : ""}`),
  oldest: () => say("最久未预热", "Longest since warmed"),
  errors: () => say("会话错误", "Session errors"), noErrors: () => say("这段时间没有会话出错", "No session failed in this period"),
  errorsNote: (h: number, n: number) => say(`${h} 小时 · ${n} 个会话`, `${h} h · ${n} ${plural(n, "session", "sessions")}`),
  view: () => say("查看", "View"), expand: () => say("展开", "Expand"), now: () => say("现在", "Now"),
  bucket: (n: number, f: number) => say(`总数 ${n} · 失败 ${f}`, `Total ${n} · Failed ${f}`),
  rewarm: () => say("重新预热", "Rewarm"), cancel: () => say("取消", "Cancel"), confirm: () => say("重新预热基座？", "Rewarm the base?"),
  rewarmDetail: (g: string, r: string, m: string) => say(`守护者：${g}\n仓库：${r}\n模型：${m}\n\n会清空该基座的缓存前缀，后续分叉首轮要重新读入。`, `Guardian: ${g}\nRepository: ${r}\nModel: ${m}\n\nThis clears the base's cached prefix; the next forks read it in again on their first turn.`),
};

export function statusSentence(v: OverviewView): string {
  const c = v.programs[0].online, g = v.programs[1].online;
  const head = c && g ? say("运行正常。议会与守护在线", "Running normally. Council and guardians are online; ") :
    (!c && !g ? say("议会与守护不可达。", "Council and guardians unreachable; ") : !c ? say("议会不可达。", "Council unreachable; ") : say("守护不可达。", "Guardians unreachable; "));
  let motion: string;
  switch (v.motion) {
    case "moving": motion = say(`${c && g ? "，" : ""}议会队列在推进；`, "the council queue is moving; "); break;
    case "idle": motion = say(`${c && g ? "，" : ""}议会队列没有在审的议题；`, "no agenda issue is in deliberation; "); break;
    case null: motion = c && g ? say("；", "") : ""; break;
    default: return v.motion satisfies never;
  }
  const items: string[] = [];
  if (v.failures) items.push(say(`${v.failures} 类失败`, `${v.failures} ${plural(v.failures, "kind of failure", "kinds of failure")}`));
  if (v.asks) items.push(say(`${v.asks} 个询问已提为议题`, `${v.asks} ${plural(v.asks, "ask escalated", "asks escalated")}`));
  if (v.stale) items.push(say(`${v.stale} 个基座过期`, `${v.stale} ${plural(v.stale, "stale base", "stale bases")}`));
  if (v.low) items.push(status.rateLow());
  return head + motion + (items.length ? say(`最近 ${v.hours} 小时有 ${sentence(items)} 等你处理。`, `waiting for you from the last ${v.hours} hours: ${sentence(items)}.`) : say("没有需要你处理的事。", "nothing needs you."));
}

export function needTitle(s: NeedSubject): string {
  switch (s.kind) {
    case "agenda": return say(`${s.agenda} 审议失败`, `${s.agenda} deliberation failed`);
    case "health": return say(`${program(s.program)}程序不可达`, `${program(s.program)} program unreachable`);
    case "sessions": {
      const k = sessionKind(s.task), p = program(s.program);
      if (s.count === 1 && s.about) return say(`${s.about} ${k}会话失败`, `${s.about} ${k} session failed`);
      return say(`${p}${k}会话失败`, `${p} ${k} ${plural(s.count, "session", "sessions")} failed`);
    }
    case "escalation": return say(`询问已提为议题 ${s.agenda}，等你确认`, `Ask escalated to ${s.agenda}, waiting for your confirmation`);
    case "baseFailed": return say(`基座 ${s.name} 预热失败`, `Base ${s.name} failed to warm`);
    case "baseStale":
      return s.freshness === "rewarmRecommended"
        ? say(`基座 ${s.name} 建议重热`, `Base ${s.name}: rewarm recommended`)
        : say(`基座 ${s.name} 过期`, `Base ${s.name} is stale`);
    case "forkDegraded": return say(`基座 ${s.name} 分叉降级`, `Base ${s.name}: fork degraded`);
    case "signedOut": return say(`${s.name} 未登录`, `${s.name} is signed out`);
    case "authBroken": return say(`${names(s.programs.map(program))}的凭据库无法读取`, `${names(s.programs.map(program))} credential store unreadable`);
    case "rate": return say(`GitHub ${apiName(s.api)} 余量低`, `GitHub ${apiName(s.api)} allowance low`);
  }
  return s satisfies never;
}

export function needMeta(s: NeedSubject): string {
  switch (s.kind) {
    case "agenda": return [s.title, s.note].filter(Boolean).join(" · ");
    case "health": return `${failure(s.error).split("\n")[0]} · ${parts.lastLoaded(s.last === null ? null : clock(s.last))}`;
    case "sessions": return [s.count > 1 ? s.issues : s.causes[0]?.line, s.models].filter(Boolean).join(" · ");
    case "escalation": return say(`来自 ${s.issue} 的第 ${s.ask} 个询问`, `Ask ${s.ask} from ${s.issue}`);
    case "baseFailed": return s.line;
    case "baseStale": return s.reason;
    case "forkDegraded": return telemetry.forkDegradedDetail();
    case "signedOut": return say(`${names(s.programs.map(program))}调用 ${s.runtime} 时会失败，请重新登录`, `${names(s.programs.map(program))} cannot use ${s.runtime} until you sign in again`);
    case "authBroken": return s.message;
    case "rate": return say(`剩 ${thousands(s.remaining)} / ${thousands(s.limit)} · ${hm(s.reset)} 重置`, `${thousands(s.remaining)} / ${thousands(s.limit)} left · resets ${hm(s.reset)}`);
  }
  return s satisfies never;
}

export function actionLabel(a: NeedAction, s: NeedSubject): string {
  switch (a.kind) {
    case "agenda": return s.kind === "escalation" ? say(`打开 ${s.agenda}`, `Open ${s.agenda}`) : say("打开议题", "Open issue");
    case "implementation": return say("打开实现", "Open implementation");
    case "session": return say("查看会话", "View session");
    case "sessionGroup": return say(`查看 ${a.count} 个会话`, `View ${a.count} sessions`);
    case "retry": return parts.retry();
    case "rewarm": return overview.rewarm();
    case "retryPanel": return queue.retry();
    case "signIn": return say("前往认证", "Open Authentication");
  }
  return a satisfies never;
}

export function verdict(v: OverviewVerdict): string {
  switch (v.kind) {
    case "project": return status.fallback(v.status ?? status.statusUnset(v.field), v.unreachable ? "unreachable" : "unlisted");
    case "failed": case "interrupted": case "blocked": case "held": case "ready": case "deliberating": return queueState(v.kind);
  }
  return v satisfies never;
}

export function progress(p: OverviewProgress): string {
  switch (p.kind) {
    case "round": return say(`第 ${p.round} 轮 · 已投 ${p.voted}/${p.seats}`, `Round ${p.round} · voted ${p.voted}/${p.seats}`);
    case "implemented": return say(`实现 ${p.done}/${p.total}`, `Implemented ${p.done}/${p.total}`);
    case "note": return p.line;
  }
  return p satisfies never;
}

export function programLine(p: OverviewProgram, now: number): string {
  if (!p.online) return status.unreachable();
  const up = p.started === null ? "" : say(` · 运行 ${span(agoOf(p.started, now))}`, ` · up ${span(agoOf(p.started, now))}`);
  const n = p.work ?? "—";
  return `${status.online()}${up} · ${p.program === "council" ? say(`在审 ${n}`, `Deliberating ${n}`) : say(`询问进行中 ${n}`, `Asks running ${n}`)}`;
}
