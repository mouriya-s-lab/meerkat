import { Text, View } from "nsh";
import type { SettingsConflict } from "meerkat-native";
import { say } from "../../i18n";
import { keepDraft, reload } from "../../state/settings";
import { TextButton } from "../ui";

export function Conflict(props: { path: string; conflict: SettingsConflict }) {
  return <View class="gap-2 rounded-(--radius-control) bg-warn-subtle px-3 py-2">
    <Text class="text-(length:--text-body) text-warn-text">{props.conflict.dismissed ? say("冲突 · 已保留草稿", "Conflict · draft kept") :
      say("分支上的文件已更改。重新加载可将草稿应用到最新版本。", "File conflict: the branch changed. Reload to rebase your draft.")}</Text>
    <View class="flex-row gap-2">
      <TextButton testID={`conflict-reload-${props.path}`} label={say("重新加载", "Reload")} onPress={() => void reload(props.path)} />
      <If when={!props.conflict.dismissed}><TextButton testID={`conflict-keep-${props.path}`} label={say("保留草稿", "Keep draft")} onPress={() => keepDraft(props.path)} /></If>
    </View>
  </View>;
}
