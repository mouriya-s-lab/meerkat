import { Text, View } from "nsh";
import type { RuntimeView, SourceId } from "meerkat-native";
import { prewarmState, program, shell, status } from "../../i18n/common";
import { rt, reachLabel } from "../../i18n/runtime";
import { ago, agoOf, hm, span } from "../../i18n/time";
import { fetchSource, now, sourceState } from "../../state/console";
import { Chip, Hairline, Meter, Num, Panel, Small, SourceBar } from "../ui";

export function Source(props: { id: SourceId; rows?: number }) {
  return <SourceBar state={sourceState(props.id)} rows={props.rows} onRetry={() => void fetchSource(props.id)} />;
}

function Figure(props: { label: string; value: string | number }) {
  return <View class="gap-1"><Num class="text-(length:--text-heading) font-semibold">{props.value}</Num><Small>{props.label}</Small></View>;
}

export function Summary(props: { data: RuntimeView }) {
  return <If when={sourceState("prewarms").loaded}><View class="flex-row flex-wrap gap-5 px-4 py-3">
    <Figure label={prewarmState("ready")} value={`${props.data.ready}/${props.data.prewarms.length}`} />
    <If when={props.data.incremental > 0}><Figure label={rt.incremental()} value={props.data.incremental} /></If>
    <Figure label={status.stale()} value={props.data.stale} />
    <Figure label={rt.oldest()} value={props.data.oldestWarm === null ? "—" : span(agoOf(props.data.oldestWarm, now()))} />
    <Figure label={rt.forks(props.data.hours)} value={props.data.forks} />
  </View></If>;
}

export function Programs(props: { data: RuntimeView }) {
  return <Panel title={rt.services()}><Each of={props.data.programs}>{(h) => <View>
    <Source id={h().program === "council" ? "councilHealth" : "qaHealth"} />
    <Hairline /><View class="flex-row flex-wrap items-center gap-2 px-4 py-2">
      <Text class="font-semibold">{program(h().program)}</Text>
      <Chip role={h().reach === "unreachable" ? "fail" : h().reach === "online" ? "ok" : "neutral"}>{reachLabel(h().reach)}</Chip>
      <Text class="font-mono tabular-nums">{h().shortVersion ?? ""}</Text>
      <Small class="tabular-nums">{h().uptimeMs === null ? "" : rt.up(span(agoOf(0, h().uptimeMs!)))}</Small>
      <Small class="tabular-nums">{h().checkedAt === null ? "" : rt.checked(ago(h().checkedAt!, now()))}</Small>
    </View></View>}</Each></Panel>;
}

function grouped(digits: string) { return digits.replace(/\B(?=(\d{3})+(?!\d))/g, ","); }

export function Limits(props: { data: RuntimeView }) {
  return <Panel title={rt.limits()}><Source id="rate" />
    <View class="flex-row flex-wrap gap-4 px-4 py-3"><Each of={["rest", "graphQl"] as const}>{(api) =>
      <View class="min-w-[140px] flex-1 gap-1"><Text class="font-semibold">{shell.githubBucket(api())}</Text>
        <If when={props.data.buckets.find(b => b.api === api())} else={<Small>{shell.unknown()}</Small>}>{(b) => <View class="gap-2">
          <Num>{`${grouped(b().remaining)} / ${grouped(b().limit)}`}</Num>
          <Meter role={b().low ? "warn" : "ok"} fill={b().limit === "0" ? 0 : 1 - b().usedShare} />
          <Small class="tabular-nums">{shell.resets(hm(b().reset * 1000))}</Small>
        </View>}</If>
      </View>}</Each></View><Hairline /><Source id="councilSessions" />
    <View class="gap-1 px-4 py-2"><Text class="font-semibold">LLM 429</Text>
      <Num>{rt.limited(props.data.hours, props.data.limitedSessions)}</Num><Small>{rt.limitedNote()}</Small></View>
  </Panel>;
}
