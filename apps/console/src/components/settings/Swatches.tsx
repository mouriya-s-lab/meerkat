import type { SettingsSwatchRow } from "meerkat-native";
import { Text, View } from "nsh";
import { ST } from "../../i18n/settings";
import { Small } from "../ui";
import { FieldRow } from "./Form";

export function Swatches(props: { filePath: string; rows: SettingsSwatchRow[] }) {
  return <View>
    <View class="flex-row items-center gap-2 bg-sunken px-2 py-1">
      <View class="flex-1" /><Small class="flex-1">{ST.light()}</Small><Small class="flex-1">{ST.dark()}</Small>
    </View>
    <Each of={props.rows} key={row => row.token}>{row => <View class="flex-row items-start gap-2 border-b border-border px-2 py-1">
      <Text class="flex-1 font-mono text-(length:--text-mono) text-ink-2">{row().token}</Text>
      <FieldRow filePath={props.filePath} field={row().light} cell />
      <FieldRow filePath={props.filePath} field={row().dark} cell />
    </View>}</Each>
  </View>;
}
