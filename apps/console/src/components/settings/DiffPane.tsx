import type { SettingsFile } from "meerkat-native";
import { View } from "nsh";
import { DiffView } from "nsh/base";
import { ST } from "../../i18n/settings";
import { Small } from "../ui";

export function DiffPane(props: { file: SettingsFile }) {
  return <View class="gap-2">
    <If when={props.file.branchText === props.file.text}><Small>{ST.sameAsBranch()}</Small></If>
    <DiffView testID={`settings-diff-${props.file.path}`} class="h-96 w-full rounded-(--radius-panel) border border-border"
      oldValue={props.file.branchText} newValue={props.file.text} language={props.file.language} />
  </View>;
}
