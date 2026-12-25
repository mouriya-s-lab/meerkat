import { Text, View } from "nsh";
import { Button } from "nsh/base";
import type { RuntimeBase, RuntimeView } from "meerkat-native";
import { cacheDetail, cacheHit, telemetry } from "../../i18n/auth";
import { baseState, freshnessLabel, sessionState, status } from "../../i18n/common";
import { rt } from "../../i18n/runtime";
import { ago, clock, seconds, took } from "../../i18n/time";
import { now, sourceState } from "../../state/console";
import { go, showSession } from "../../state/nav";
import { CacheHit, Chip, Empty, Hairline, Heading, Num, Panel, type Role, Small, TextButton } from "../ui";
import { Source, Summary } from "./Panels";

export type RewarmActions = { busy: (b: RuntimeBase) => boolean; ask: (b: RuntimeBase) => void; answer: (id: string) => string };
const short = (s: string) => s.slice(s.lastIndexOf("/") + 1);

function baseRole(b: RuntimeBase): Role {
  if (b.state === "failed") return "fail";
  if (b.stale) return "warn";
  if (b.state === "warming") return "run";
  if (b.freshness === "incremental") return "neutral";
  return "ok";
}

function RewarmButton(props: { base: RuntimeBase; actions: RewarmActions; inspector?: boolean }) {
  return <TextButton testID={`${props.inspector ? "inspector-rewarm" : "rewarm"}-${props.base.id}`} label={props.actions.busy(props.base) ? baseState("warming") : rt.rewarm()} disabled={props.actions.busy(props.base)} onPress={() => props.actions.ask(props.base)} />;
}

export function Bases(props: { data: RuntimeView; selected?: string; choose: (id: string) => void; actions: RewarmActions }) {
  return <Panel title={rt.bases()}><Source id="bases" rows={4} /><Source id="guardiansSessions" /><Summary data={props.data} /><Hairline />
    <If when={!props.data.bases.length && sourceState("bases").loaded}><Empty>{rt.noBases()}</Empty></If>
    <Each of={props.data.bases}>{(b, index) => <View>
      <If when={index() === 0 || props.data.bases[index()-1]?.repo !== b().repo || props.data.bases[index()-1]?.guardian !== b().guardian}>
        <View class="flex-row flex-wrap items-center gap-2 bg-secondary px-3 py-1"><Text class="font-semibold">{b().repo}</Text><Small>{b().guardian}</Small></View>
      </If>
      <View class={`flex-row flex-wrap items-center gap-2 px-3 py-2 ${props.selected === b().id ? "bg-selected" : ""}`}>
        <Button testID={`base-${b().id}`} accessibilityLabel={`${b().repo} ${b().model}`} class="min-w-[120px] flex-1 items-start" onPress={() => props.choose(b().id)}>
          <View class="flex-row flex-wrap items-center gap-2">
            <Text class="font-mono">{short(b().model)}</Text>
            <If when={b().state === "ready" && b().freshness && b().freshness !== "fresh"}>
              <View testID={`freshness-${b().id}`}><Chip role={b().stale ? "warn" : "neutral"}>{freshnessLabel(b().freshness!)}</Chip></View>
            </If>
          </View>
          <Small>{rt.stateOf(b())}</Small>
          <If when={b().delta && (b().delta!.commitsBehind > 0 || b().delta!.changedFiles > 0 || b().delta!.diverged || !b().delta!.synced)}>
            <View testID={`delta-${b().id}`}><Small>{rt.deltaSummary(b().delta!)}</Small></View>
          </If>
          <If when={b().forkDegraded}><View testID={`fork-degraded-${b().id}`}><Chip role="warn">{telemetry.forkDegraded()}</Chip></View></If>
          <If when={b().error || b().staleReason}><Small>{b().error ?? b().staleReason}</Small></If>
          <If when={props.actions.answer(b().id)}>{answer => <Small>{answer()}</Small>}</If>
        </Button>
        <View class="gap-1"><Small>{rt.warmed()}</Small><Num>{b().warmedMs === null ? "—" : ago(b().warmedMs!, now())}</Num></View>
        <View class="gap-1"><Small>{rt.forksShort(props.data.hours)}</Small><Num>{b().forkCount}</Num></View>
        <If when={b().reload !== null || b().delta !== null}>
          <View class="items-start gap-1" testID={`reload-${b().id}`}><Small>{rt.reload()}</Small><Num>{rt.reloadShort(b().reload)}</Num></View>
        </If>
        <View class="items-start gap-1"><Small>{telemetry.cacheHit()}</Small><CacheHit testID={`cache-hit-${b().id}`} usage={b().usage} /></View>
        <RewarmButton base={b()} actions={props.actions} />
      </View><Hairline />
    </View>}</Each>
  </Panel>;
}

function Fact(props: { label: string; value: string; testID?: string }) {
  return <View class="gap-1" testID={props.testID}><Small>{props.label}</Small><Text class="select-text font-mono tabular-nums">{props.value}</Text></View>;
}

export function Inspector(props: { base: RuntimeBase; hours: number; actions: RewarmActions }) {
  return <View class="gap-3 p-4"><Small>{props.base.guardian}</Small><Heading>{`${short(props.base.repo)} · ${short(props.base.model)}`}</Heading>
    <View class="flex-row flex-wrap gap-2"><View testID={`inspector-freshness-${props.base.id}`}><Chip role={baseRole(props.base)}>{rt.stateOf(props.base)}</Chip></View>
      <If when={props.base.forkDegraded}><Chip role="warn">{telemetry.forkDegraded()}</Chip></If></View>
    <If when={props.base.forkDegraded}><Small>{telemetry.forkDegradedDetail()}</Small></If>
    <If when={props.base.delta}>{delta => <Fact testID={`inspector-delta-${props.base.id}`} label={rt.lag()} value={rt.deltaDetail(delta())} />}</If>
    <If when={props.base.reload !== null || props.base.delta !== null}>
      <Fact testID={`inspector-reload-${props.base.id}`} label={rt.reload()} value={rt.reloadDetail(props.base.reload)} />
    </If>
    <If when={props.base.usage}>{usage => <Fact label={telemetry.cacheHit()} value={`${cacheHit(usage())} · ${cacheDetail(usage())}`} />}</If>
    <Fact label={rt.warmed()} value={(props.base.warmedAt ? seconds(props.base.warmedAt) : "—") + (props.base.warmedMs === null ? "" : ` · ${ago(props.base.warmedMs, now())}`)} />
    <If when={props.base.staleReason}><Fact testID={`inspector-stale-reason-${props.base.id}`} label={props.base.freshness === "rewarmRecommended" ? freshnessLabel("rewarmRecommended") : status.stale()} value={props.base.staleReason} /></If>
    <If when={props.base.error}>{error => <Text class="select-text text-fail-text">{error()}</Text>}</If>
    <If when={props.base.lastFailure}>{last => <Fact label={rt.lastFailure()} value={[seconds(last().at),last().error].filter(Boolean).join(" · ")} />}</If>
    <Fact label={rt.baseId()} value={props.base.id} /><Fact label={rt.sessionId()} value={props.base.session ?? "—"} />
    <View class="items-start"><RewarmButton inspector base={props.base} actions={props.actions} /></View>
    <If when={props.actions.answer(props.base.id)}>{answer => <Small>{answer()}</Small>}</If><Hairline />
    <Heading>{rt.forks(props.hours)}</Heading><Num>{rt.forkCount(props.base.forkCount, props.base.failedForks)}</Num>
    <Each of={props.base.forks}>{f => <Button class="items-start gap-1 rounded-(--radius-control) py-1 hover:bg-accent" onPress={() => showSession({ program: "guardians", id: f().id })}>
      <Small class="tabular-nums">{[clock(f().startedAt), sessionState(f().state), f().durationMs === null ? "" : took(f().durationMs!)].filter(Boolean).join(" · ")}</Small><Text>{f().subject}</Text>
      <If when={f().error}>{error => <Small class="text-fail-text">{error()}</Small>}</If>
    </Button>}</Each>
    <If when={props.base.forkCount > props.base.forks.length}><TextButton label={rt.all(props.base.forkCount)} onPress={() => go("sessions")} /></If>
  </View>;
}
