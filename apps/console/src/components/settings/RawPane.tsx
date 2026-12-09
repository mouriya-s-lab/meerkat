import type { SettingsFile } from "meerkat-native";
import { Editor } from "nsh/base";
import { setText } from "../../state/settings";

export function RawPane(props: { file: SettingsFile }) {
  return <Editor testID={`settings-raw-${props.file.path}`} class="h-96 w-full rounded-(--radius-panel) border border-border"
    accessibilityLabel={props.file.path} language={props.file.language} value={props.file.text} lineNumbers
    onChange={({ value }) => setText(props.file.path, value)} />;
}
