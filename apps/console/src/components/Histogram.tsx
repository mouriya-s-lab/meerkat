import { Text, View } from "nsh";
import type { Histogram as HistogramDto, HistogramTick } from "meerkat-native";
import { overview } from "../i18n/overview";
import { hm } from "../i18n/time";
import { Small } from "./ui";

function label(tick: HistogramTick): string {
  switch (tick.kind) {
    case "now": return overview.now();
    case "hour": return hm(tick.at);
  }
  return tick satisfies never;
}

export function Histogram(props: { data: HistogramDto; height?: number }) {
  const height = () => props.height ?? 48;
  return <View class="gap-1">
    <View class="flex-row items-end gap-0.5" style={{ height: height() }}>
      <Each of={props.data.all} key="index">{(n, i) => <View class="flex-1 h-full justify-end" accessibilityLabel={overview.bucket(n(), props.data.failed[i()])} tooltip={<Text>{overview.bucket(n(), props.data.failed[i()])}</Text>}>
        <View class={n() ? "bg-border-strong" : "bg-ink-4"} style={{ height: n() ? height() * (n() - props.data.failed[i()]) / props.data.most : 1 }} />
        <View class="bg-fail" style={{ height: height() * props.data.failed[i()] / props.data.most }} />
      </View>}</Each>
    </View>
    <View class={`flex-row ${props.data.ticks.length === 1 ? "justify-end" : "justify-between"}`}>
      <Each of={props.data.ticks} key={t => t.index}>{t => <Small class="tabular-nums">{label(t())}</Small>}</Each>
    </View>
  </View>;
}
