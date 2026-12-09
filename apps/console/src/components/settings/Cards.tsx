import type { SettingsCard } from "meerkat-native";
import { signal, View } from "nsh";
import { Collapsible } from "nsh/base";
import { ST } from "../../i18n/settings";
import { edit } from "../../state/settings";
import { Heading, Panel, TextButton } from "../ui";
import { FieldRows } from "./Form";

function Card(props: { filePath: string; card: SettingsCard; collapsible: boolean }) {
  const expanded = signal(false);
  return <Panel>
    <View class="min-h-(--row) flex-row items-center gap-2 px-3 py-2">
      <View class="min-w-0 flex-1"><Heading>{props.card.title}</Heading></View>
      <If when={props.collapsible}><TextButton label={expanded() ? ST.collapse() : ST.expand()}
        onPress={() => expanded.update(value => !value)} /></If>
      <TextButton testID={`remove-${props.card.path}`} label={ST.remove()}
        onPress={() => edit(props.filePath, { kind: "remove", path: props.card.path })} />
    </View>
    <Collapsible open={!props.collapsible || expanded()} content={<FieldRows filePath={props.filePath} fields={props.card.fields} />} />
  </Panel>;
}

export function Cards(props: { filePath: string; path: string; items: SettingsCard[]; collapsible: boolean }) {
  return <View class="gap-2">
    <Each of={props.items} key={card => card.path}>{card => <Card filePath={props.filePath} card={card()} collapsible={props.collapsible} />}</Each>
    <View class="items-end"><TextButton label={ST.addItem()} testID={`add-${props.path}`}
      onPress={() => edit(props.filePath, { kind: "add", path: props.path })} /></View>
  </View>;
}
