import { Text, View } from "nsh";
import { Button } from "nsh/base";
import type { OverviewNode } from "meerkat-native";
import { overview, progress, verdict } from "../../i18n/overview";
import { agoOf, span } from "../../i18n/time";
import { now } from "../../state/console";
import { openDetail, showIssues } from "../../state/nav";
import { Source } from "../runtime/Panels";
import { Chip, Empty, Hairline, Panel, Small, TextButton } from "../ui";

export function Queue(props: { rows: OverviewNode[] | null }) {
  return <Panel title={overview.queue()} trailing={<TextButton label={overview.allIssues()} onPress={() => showIssues("list")} />}>
    <Source id="queue" rows={4} /><Source id="project" />
    <If when={props.rows}>{rows => <View><View class="px-4 pb-2"><Small>{overview.unsettled(rows().length)}</Small></View>
      <Each of={rows()} key={r => r.issue}>{r => <View><Hairline /><Button accessibilityLabel={r().title} class="flex-row flex-wrap items-center gap-2 px-4 py-2 hover:bg-accent" onPress={() => openDetail(r().issue)}>
        <Small class="w-10 tabular-nums">{r().agenda}</Small><View class="min-w-[120px] flex-1"><Text class="font-medium">{r().title}</Text><Small>{verdict(r().verdict)}</Small></View>
        <If when={r().human}><Chip role="human">{overview.human()}</Chip></If>
        <If when={r().progress}>{p => <Small class="max-w-[176px] tabular-nums">{progress(p())}</Small>}</If>
        <Small class="max-w-16">{r().waits.length ? `← ${r().waits.join(", ")}` : r().blocks.length ? `→ ${r().blocks.join(", ")}` : ""}</Small>
        <Small class="w-12 tabular-nums">{r().updated === null ? "" : span(agoOf(r().updated!, now()))}</Small>
      </Button></View>}</Each><If when={!rows().length}><Empty>{overview.emptyQueue()}</Empty></If>
    </View>}</If>
  </Panel>;
}
