import { computed, Scroll, Text, View, windowSize } from "nsh";
import { ResizablePanel, ResizablePanelGroup } from "nsh/base";
import { Overview, type OverviewView } from "meerkat-native";
import { Needs } from "../components/overview/Needs";
import { Queue } from "../components/overview/Queue";
import { Rail } from "../components/overview/Rail";
import { statusSentence } from "../i18n/overview";
import { meerkat, now, revision } from "../state/console";

function Main(props: { data: OverviewView }) {
  return <View class="gap-4 p-4"><Text class="font-medium text-foreground">{statusSentence(props.data)}</Text>
    <Needs rows={props.data.needs} /><Queue rows={props.data.queue} />
  </View>;
}

export function OverviewPage() {
  const data = computed(() => { revision(); return Overview.view(meerkat, now()); });
  return <View testID="page-overview" class="flex-1"><If when={data()}>{d =>
    <If when={windowSize().width >= 1170} else={<Scroll class="flex-1"><Main data={d()} /><Rail data={d()} /></Scroll>}>
      <ResizablePanelGroup class="flex-1" handleClass="bg-border"><ResizablePanel minSize={360}><Scroll class="flex-1"><Main data={d()} /></Scroll></ResizablePanel>
        <ResizablePanel size={372} minSize={288} fixed><Scroll class="flex-1"><Rail data={d()} /></Scroll></ResizablePanel>
      </ResizablePanelGroup>
    </If>
  }</If></View>;
}
