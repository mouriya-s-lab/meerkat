import type { SettingsField } from "meerkat-native";
import { Text, View } from "nsh";
import { problemText, readerName } from "../../i18n/settings";

export function InlineIssues(props: { field: SettingsField }) {
  return <If when={props.field.issues.length > 0}>
    <View testID={`issue-${props.field.path}`} class="gap-1 rounded-(--radius-control) bg-fail-subtle px-2 py-1">
      <Each of={props.field.issues} key="index">{issue => <View class="flex-row flex-wrap items-center gap-2">
        <Text class="text-(length:--text-small) font-semibold text-fail-text">{readerName(issue().reader)}</Text>
        <Text class="font-mono text-(length:--text-mono) text-fail-text">{issue().key}</Text>
        <Text class="text-(length:--text-small) text-fail-text">{problemText(issue().message)}</Text>
      </View>}</Each>
    </View>
  </If>;
}
