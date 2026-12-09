import type { SettingsColumn, SettingsRow } from "meerkat-native";
import { Scroll, View } from "nsh";
import { fieldLabel, ST } from "../../i18n/settings";
import { edit } from "../../state/settings";
import { Small, TextButton } from "../ui";
import { FieldRow } from "./Form";

export function Table(props: { filePath: string; path: string; columns: SettingsColumn[]; rows: SettingsRow[] }) {
  return <View class="gap-2">
    <Scroll horizontal><View class="min-w-full">
      <View class="flex-row items-center gap-2 rounded-(--radius-control) bg-sunken px-2 py-1">
        <Each of={props.columns} key="index">{column => <Small class="min-w-32 flex-1">{fieldLabel(column().label)}</Small>}</Each>
        <View class="w-20" />
      </View>
      <Each of={props.rows} key={r => r.path}>{row => <View class="flex-row items-start gap-2 border-b border-border px-2 py-2">
        <Each of={row().cells} key="index">{cell => <View class="min-w-32 flex-1">
          <FieldRow filePath={props.filePath} field={cell()} cell />
        </View>}</Each>
        <View class="w-20"><TextButton label={ST.remove()} testID={`remove-${row().path}`}
          onPress={() => edit(props.filePath, { kind: "remove", path: row().path })} /></View>
      </View>}</Each>
    </View></Scroll>
    <View class="items-end"><TextButton label={ST.addRow()} testID={`add-${props.path}`}
      onPress={() => edit(props.filePath, { kind: "add", path: props.path })} /></View>
  </View>;
}
