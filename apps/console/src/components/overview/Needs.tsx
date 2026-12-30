import { computed, signal, Text, View } from "nsh";
import { Button, Dialog } from "nsh/base";
import type { NeedAction, NeedSubject, OverviewNeed, RewarmView } from "meerkat-native";
import { noticeText } from "../../i18n/auth";
import { actionLabel, needMeta, needTitle, overview } from "../../i18n/overview";
import { rt, rewarmResult } from "../../i18n/runtime";
import { ago } from "../../i18n/time";
import { fetchSource, now, retryNotices, retryReview, rewarm } from "../../state/console";
import { focusFailed, go, openDetail, openImplementation, showSession } from "../../state/nav";
import { Chip, Empty, Hairline, Heading, Num, Panel, Small, TextButton } from "../ui";

function NeedRow(props: { need: OverviewNeed; act: (a: NeedAction) => void; busy: boolean; result: string }) {
  const expanded = signal(false);
  const group = computed(() => { const s = props.need.subject; return s.kind === "sessions" && s.count > 1 ? s : null; });
  const origin = computed(() => { const s = props.need.subject; return s.kind === "escalation" ? s.origin : null; });
  return <View><Hairline /><View class="flex-row flex-wrap items-center gap-2 px-4 py-2">
    <View class={`w-0.5 self-stretch ${props.need.failure ? "bg-fail" : "bg-warn"}`} />
    <View class="min-w-[132px] flex-1 gap-1"><Text class="font-medium">{needTitle(props.need.subject)}</Text>
      <Small>{needMeta(props.need.subject)}</Small><If when={origin()}>{a => <TextButton label={actionLabel(a(), props.need.subject)} onPress={() => props.act(a())} />}</If>
      <If when={group()}>{g => <View class="flex-row items-center gap-2"><Chip role="fail">{String(g().count)}</Chip>
        <View class="h-5 flex-row items-end gap-px"><Each of={g().spark} key="index">{v => <View class={v() ? "w-0.5 bg-fail" : "w-0.5 bg-ink-4"} style={{ height: v() ? 20 * v() / Math.max(1, ...g().spark) : 1 }} />}</Each></View>
        <Button accessibilityLabel={overview.expand()} accessibilityState={{ expanded: expanded() }} onPress={() => expanded.set(!expanded())}><Small>{overview.expand()}</Small></Button>
      </View>}</If><If when={props.result}><Small>{props.result}</Small></If>
    </View><Small class="tabular-nums">{props.need.at === null ? "" : ago(props.need.at, now())}</Small>
    <If when={props.need.secondary}>{a => <TextButton testID={secondaryId(a())} disabled={props.busy} label={actionLabel(a(), props.need.subject)} onPress={() => props.act(a())} />}</If>
    <If when={props.need.action}>{a => <TextButton primary={a().kind === "agenda" || a().kind === "signIn"} disabled={props.busy} label={actionLabel(a(), props.need.subject)} onPress={() => props.act(a())} />}</If>
  </View><If when={expanded() ? group() : null}>{g => <View class="bg-muted px-4"><Each of={g().causes} key={c => c.line}>{c => <View><Hairline /><View class="flex-row items-center gap-2 py-1">
    <Text class="flex-1 font-mono text-(length:--text-small)">{c().line}</Text><Num>{`×${c().count}`}</Num><Small>{c().issues}</Small><Small>{c().last === null ? "" : ago(c().last!, now())}</Small>
  </View></View>}</Each></View>}</If></View>;
}

export function Needs(props: { rows: OverviewNeed[] }) {
  const confirm = signal<Extract<NeedAction, { kind: "rewarm" }> | null>(null);
  const outcomes = signal<ReadonlyMap<string, RewarmView | "sending">>(new Map());
  function act(a: NeedAction) {
    switch (a.kind) {
      case "agenda": return openDetail(a.issue);
      case "implementation": return openImplementation(a.issue);
      case "session": return showSession({ program: a.program, id: a.id });
      case "sessionGroup": return focusFailed(a.program, a.task);
      case "retry": return void fetchSource(a.source);
      case "rewarm": return void confirm.set(a);
      case "retryReview": return void retryReview(a.issue);
      case "signIn": return go("runtime");
    }
    return a satisfies never;
  }
  function retried(n: OverviewNeed): string {
    const a = n.secondary;
    const notice = a?.kind === "retryReview" ? retryNotices().get(a.issue) : undefined;
    return notice ? noticeText(notice, "retry") : "";
  }
  async function send() {
    const a = confirm(); confirm.set(null);
    if (!a || outcomes().get(a.id) === "sending") return;
    outcomes.update(prev => new Map(prev).set(a.id, "sending"));
    const result = await rewarm(a.id);
    outcomes.update(prev => new Map(prev).set(a.id, result));
  }
  return <Panel title={overview.needs()} trailing={<Num>{props.rows.length}</Num>}>
    <Each of={props.rows} key={r => needKey(r.subject)}>{r => {
      const outcome = computed(() => { const a = r().action; return a?.kind === "rewarm" ? outcomes().get(a.id) : undefined; });
      const message = computed(() => { const o = outcome(); return o === "sending" ? rt.sending() : o ? rewarmResult(o) : retried(r()); });
      return <NeedRow need={r()} act={act} busy={outcome() === "sending"} result={message()} />;
    }}</Each><If when={!props.rows.length}><Empty>{overview.nothing()}</Empty></If>
    <Dialog open={!!confirm()} animation="none" onOpenChange={e => { if (!e.open) confirm.set(null); }} accessibilityLabel={rt.confirm()} class="m-4 max-w-[460px] self-center rounded-(--radius-panel) border border-border bg-popover p-4">
      <If when={confirm()}>{a => <View class="gap-3"><Heading>{rt.confirm()}</Heading><Text>{overview.rewarmDetail(a().agent, a().repo, a().model)}</Text>
        <View class="flex-row justify-end gap-2"><TextButton label={rt.cancel()} onPress={() => confirm.set(null)} /><TextButton primary label={rt.rewarm()} onPress={() => void send()} /></View>
      </View>}</If>
    </Dialog>
  </Panel>;
}

function secondaryId(a: NeedAction): string | undefined {
  return a.kind === "retryReview" ? `need-retry-review-${a.issue}` : undefined;
}

function needKey(s: NeedSubject): string {
  switch (s.kind) {
    case "agenda": return `agenda:${s.agenda}`;
    case "escalation": return `${s.issue}:${s.question}`;
    case "sessions": return `${s.program}:${s.task}`;
    case "health": return s.program;
    case "prewarmFailed": case "prewarmStale": case "summaryFallback": return `${s.kind}:${s.name}`;
    case "signedOut": return `${s.kind}:${s.runtime}:${s.name}:${s.programs.join(",")}`;
    case "authBroken": return `${s.kind}:${s.programs.join(",")}`;
    case "rate": return s.api;
  }
  return s satisfies never;
}
