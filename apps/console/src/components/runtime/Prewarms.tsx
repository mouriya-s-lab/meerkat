import { Text, View } from "nsh";
import { Button } from "nsh/base";
import type { RuntimePrewarm, RuntimeView } from "meerkat-native";
import { cacheDetail, cacheHit, telemetry } from "../../i18n/auth";
import { freshnessLabel, prewarmState, sessionState } from "../../i18n/common";
import { rt } from "../../i18n/runtime";
import { ago, clock, seconds, took } from "../../i18n/time";
import { now, sourceState } from "../../state/console";
import { go, showSession } from "../../state/nav";
import { CacheHit, Chip, Empty, Hairline, Heading, Num, Panel, type Role, Small, TextButton } from "../ui";
import { Source, Summary } from "./Panels";

export type RewarmActions = { busy: (p: RuntimePrewarm) => boolean; ask: (p: RuntimePrewarm) => void; answer: (id: string) => string };
const short = (s: string) => s.slice(s.lastIndexOf("/") + 1);

function prewarmRole(p: RuntimePrewarm): Role {
  if (p.state === "failed") return "fail";
  if (p.stale) return "warn";
  if (p.state === "warming") return "run";
  if (p.freshness === "incremental") return "neutral";
  return "ok";
}

function RewarmButton(props: { prewarm: RuntimePrewarm; actions: RewarmActions; inspector?: boolean }) {
  return <TextButton testID={`${props.inspector ? "inspector-rewarm" : "rewarm"}-${props.prewarm.id}`} label={props.actions.busy(props.prewarm) ? prewarmState("warming") : rt.rewarm()} disabled={props.actions.busy(props.prewarm)} onPress={() => props.actions.ask(props.prewarm)} />;
}

export function Prewarms(props: { data: RuntimeView; selected?: string; choose: (id: string) => void; actions: RewarmActions }) {
  return <Panel title={rt.prewarms()}><Source id="prewarms" rows={4} /><Source id="qaSessions" /><Summary data={props.data} /><Hairline />
    <If when={!props.data.prewarms.length && sourceState("prewarms").loaded}><Empty>{rt.noPrewarms()}</Empty></If>
    <Each of={props.data.prewarms}>{(p, index) => <View>
      <If when={index() === 0 || props.data.prewarms[index()-1]?.repo !== p().repo || props.data.prewarms[index()-1]?.agent !== p().agent}>
        <View class="flex-row flex-wrap items-center gap-2 bg-secondary px-3 py-1"><Text class="font-semibold">{p().repo}</Text><Small>{p().agent}</Small></View>
      </If>
      <View class={`flex-row flex-wrap items-center gap-2 px-3 py-2 ${props.selected === p().id ? "bg-selected" : ""}`}>
        <Button testID={`prewarm-${p().id}`} accessibilityLabel={`${p().repo} ${p().model}`} class="min-w-[120px] flex-1 items-start" onPress={() => props.choose(p().id)}>
          <View class="flex-row flex-wrap items-center gap-2">
            <Text class="font-mono">{short(p().model)}</Text>
            <If when={p().state === "ready" && p().freshness && p().freshness !== "fresh"}>
              <View testID={`freshness-${p().id}`}><Chip role={p().stale ? "warn" : "neutral"}>{freshnessLabel(p().freshness!)}</Chip></View>
            </If>
          </View>
          <Small>{rt.stateOf(p())}</Small>
          <If when={p().delta && (p().delta!.commitsBehind > 0 || p().delta!.changedFiles > 0 || p().delta!.diverged || !p().delta!.synced)}>
            <View testID={`delta-${p().id}`}><Small>{rt.deltaSummary(p().delta!)}</Small></View>
          </If>
          <If when={p().summaryFallback}><View testID={`summary-fallback-${p().id}`}><Chip role="warn">{telemetry.summaryFallback()}</Chip></View></If>
          <If when={p().error || p().staleReason}><Small>{p().error ?? p().staleReason}</Small></If>
          <If when={props.actions.answer(p().id)}>{answer => <Small>{answer()}</Small>}</If>
        </Button>
        <View class="gap-1"><Small>{rt.warmed()}</Small><Num>{p().warmedMs === null ? "—" : ago(p().warmedMs!, now())}</Num></View>
        <View class="gap-1"><Small>{rt.forksShort(props.data.hours)}</Small><Num>{p().forkCount}</Num></View>
        <If when={p().forkRead !== null || p().delta !== null}>
          <View class="items-start gap-1" testID={`fork-read-${p().id}`}><Small>{rt.forkRead()}</Small><Num>{rt.forkReadShort(p().forkRead)}</Num></View>
        </If>
        <View class="items-start gap-1"><Small>{telemetry.cacheHit()}</Small><CacheHit testID={`cache-hit-${p().id}`} usage={p().usage} /></View>
        <RewarmButton prewarm={p()} actions={props.actions} />
      </View><Hairline />
    </View>}</Each>
  </Panel>;
}

function Fact(props: { label: string; value: string; testID?: string }) {
  return <View class="gap-1" testID={props.testID}><Small>{props.label}</Small><Text class="select-text font-mono tabular-nums">{props.value}</Text></View>;
}

export function Inspector(props: { prewarm: RuntimePrewarm; hours: number; actions: RewarmActions }) {
  return <View class="gap-3 p-4"><Small>{props.prewarm.agent}</Small><Heading>{`${short(props.prewarm.repo)} · ${short(props.prewarm.model)}`}</Heading>
    <View class="flex-row flex-wrap gap-2"><View testID={`inspector-freshness-${props.prewarm.id}`}><Chip role={prewarmRole(props.prewarm)}>{rt.stateOf(props.prewarm)}</Chip></View>
      <If when={props.prewarm.summaryFallback}><Chip role="warn">{telemetry.summaryFallback()}</Chip></If></View>
    <If when={props.prewarm.summaryFallback}><Small>{telemetry.summaryFallbackDetail()}</Small></If>
    <If when={props.prewarm.delta}>{delta => <Fact testID={`inspector-delta-${props.prewarm.id}`} label={rt.lag()} value={rt.deltaDetail(delta())} />}</If>
    <If when={props.prewarm.forkRead !== null || props.prewarm.delta !== null}>
      <Fact testID={`inspector-fork-read-${props.prewarm.id}`} label={rt.forkRead()} value={rt.forkReadDetail(props.prewarm.forkRead)} />
    </If>
    <If when={props.prewarm.usage}>{usage => <Fact label={telemetry.cacheHit()} value={`${cacheHit(usage())} · ${cacheDetail(usage())}`} />}</If>
    <Fact label={rt.warmed()} value={(props.prewarm.warmedAt ? seconds(props.prewarm.warmedAt) : "—") + (props.prewarm.warmedMs === null ? "" : ` · ${ago(props.prewarm.warmedMs, now())}`)} />
    <If when={props.prewarm.staleReason}><Fact testID={`inspector-stale-reason-${props.prewarm.id}`} label={rt.reasonLabel(props.prewarm)} value={props.prewarm.staleReason} /></If>
    <If when={props.prewarm.error}>{error => <Text class="select-text text-fail-text">{error()}</Text>}</If>
    <If when={props.prewarm.lastFailure}>{last => <Fact label={rt.lastFailure()} value={[seconds(last().at),last().error].filter(Boolean).join(" · ")} />}</If>
    <Fact label={rt.prewarmId()} value={props.prewarm.id} /><Fact label={rt.sessionId()} value={props.prewarm.session ?? "—"} />
    <View class="items-start"><RewarmButton inspector prewarm={props.prewarm} actions={props.actions} /></View>
    <If when={props.actions.answer(props.prewarm.id)}>{answer => <Small>{answer()}</Small>}</If><Hairline />
    <Heading>{rt.forks(props.hours)}</Heading><Num>{rt.forkCount(props.prewarm.forkCount, props.prewarm.failedForks)}</Num>
    <Each of={props.prewarm.forks}>{f => <Button class="items-start gap-1 rounded-(--radius-control) py-1 hover:bg-accent" onPress={() => showSession({ program: "qa", id: f().id })}>
      <Small class="tabular-nums">{[clock(f().startedAt), sessionState(f().state), f().durationMs === null ? "" : took(f().durationMs!)].filter(Boolean).join(" · ")}</Small><Text>{f().subject}</Text>
      <If when={f().error}>{error => <Small class="text-fail-text">{error()}</Small>}</If>
    </Button>}</Each>
    <If when={props.prewarm.forkCount > props.prewarm.forks.length}><TextButton label={rt.all(props.prewarm.forkCount)} onPress={() => go("sessions")} /></If>
  </View>;
}
