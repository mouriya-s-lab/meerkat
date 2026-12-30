import { Text, View } from "nsh";
import type { OverviewView } from "meerkat-native";
import { freshnessLabel, pageTitle, program, sessionState, status } from "../../i18n/common";
import { overview, programLine } from "../../i18n/overview";
import { ago } from "../../i18n/time";
import { now } from "../../state/console";
import { go } from "../../state/nav";
import { Histogram } from "../Histogram";
import { Source } from "../runtime/Panels";
import { Chip, Empty, Hairline, Num, Panel, Small, TextButton } from "../ui";

function Figure(props: { name: string; value: number; id: string }) {
  return <View class="flex-1" testID={props.id}><Num class="text-(length:--text-num) font-medium">{props.value}</Num><Small>{props.name}</Small></View>;
}

export function Rail(props: { data: OverviewView }) {
  return <View class="gap-4 p-4">
    <Panel title={overview.services()}><Source id="councilHealth" /><Source id="qaHealth" />
      <Each of={props.data.programs} key={p => p.program}>{p => <View><Hairline /><View class="flex-row items-center gap-2 px-4 py-2">
        <View class="flex-1"><Text class="font-medium">{program(p().program)}</Text><Small>{programLine(p(), now())}</Small></View>
        <If when={p().short}>{v => <View tooltip={<Text>{p().version}</Text>}><Small class="font-mono">{v()}</Small></View>}</If>
      </View></View>}</Each>
    </Panel>
    <Panel title={pageTitle("sessions")} trailing={<TextButton label={overview.view()} onPress={() => go("sessions")} />}>
      <Source id="councilSessions" /><Source id="qaSessions" /><View class="gap-3 px-4 pb-3">
        <Small>{overview.hours(props.data.hours)}</Small><View class="flex-row">
          <Figure name={overview.total()} value={props.data.activity.total} id="overview-total" />
          <Figure name={sessionState("running")} value={props.data.activity.running} id="overview-running" />
          <Figure name={sessionState("failed")} value={props.data.activity.failed} id="overview-failed" />
        </View><Histogram data={props.data.activity.histogram} />
      </View>
    </Panel>
    <Panel title={overview.prewarms()} trailing={<TextButton label={overview.view()} onPress={() => go("runtime")} />}>
      <Source id="prewarms" rows={3} /><If when={props.data.prewarms}>{b => <View>
        <View class="px-4 pb-2"><Small class="tabular-nums">{overview.prewarmsNote(b().ready, b().total, b().stale)}</Small>
          <If when={b().oldest !== null}><Small>{`${overview.oldest()} · ${ago(b().oldest!, now())}`}</Small></If></View>
        <Each of={b().rows}>{r => <View><Hairline /><View class="flex-row flex-wrap items-center gap-2 px-4 py-2"><View class="flex-1"><Text>{r().repo}</Text><Small>{r().model}</Small></View>
          <If when={r().stale}><Chip role="warn">{r().freshness === "rewarmRecommended" ? freshnessLabel("rewarmRecommended") : status.stale()}</Chip></If>
          <If when={!r().stale && r().freshness === "incremental"}><Chip role="neutral">{freshnessLabel("incremental")}</Chip></If><Small>{r().warmed === null ? "" : ago(r().warmed!, now())}</Small>
        </View></View>}</Each><If when={!b().total}><Empty>{overview.noPrewarms()}</Empty></If>
      </View>}</If>
    </Panel>
    <Panel title={overview.errors()}><View class="px-4 pb-2"><Small>{overview.errorsNote(props.data.hours, props.data.activity.failed)}</Small></View>
      <Each of={props.data.activity.errors} key={r => r.line}>{r => <View><Hairline /><View class="flex-row items-start gap-3 px-4 py-2">
        <Text class="flex-1 font-mono text-(length:--text-small)">{r().line}</Text><Num>{`×${r().count}`}</Num>
      </View></View>}</Each><If when={!props.data.activity.errors.length}><Empty>{overview.noErrors()}</Empty></If>
    </Panel>
  </View>;
}
