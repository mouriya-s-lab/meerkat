import { computed, Text, View } from "nsh";
import { Button } from "nsh/base";
import type { SettingsFileEntry } from "meerkat-native";
import { say } from "../../i18n";
import { selectedOther } from "../../state/settings";
import { Empty, Panel } from "../ui";
import { FileSection } from "./FileSection";

export function OtherFiles(props: { files: SettingsFileEntry[] }) {
  const selected = computed(() => props.files.find(f => f.path === selectedOther())?.path ?? null);
  return <View class="gap-4">
    <Panel><Each of={props.files} key={f => f.path}>{f => <Button testID={`settings-other-${f().path}`}
      class="min-h-(--row) flex-row items-center gap-2 px-3 hover:bg-accent selected:bg-selected" selected={selected() === f().path}
      onPress={() => selectedOther.set(f().path)}>
      <Text class="flex-1 font-mono text-(length:--text-mono) text-ink-2">{f().path}</Text>
      <If when={f().dirty}><Text class="text-run-text">●</Text></If>
      <If when={f().conflict}><Text class="text-warn-text">{say("冲突", "Conflict")}</Text></If>
    </Button>}</Each></Panel>
    <If when={selected()} else={<Empty>{props.files.length ? say("选择文件以编辑", "Choose a file to edit") : say("没有其他文件", "No other files")}</Empty>}>
      {path => <FileSection path={path()} />}
    </If>
  </View>;
}
