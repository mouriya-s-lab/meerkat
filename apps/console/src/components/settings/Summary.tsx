import { Text, View } from "nsh";
import type { SettingsIssue } from "meerkat-native";
import { say } from "../../i18n";
import { problemText, readerName } from "../../i18n/settings";
import { Heading } from "../ui";

export function Summary(props: { issues: SettingsIssue[]; testID: string }) {
  return <If when={props.issues.length > 0}><View testID={props.testID} class="gap-1 rounded-(--radius-panel) bg-fail-subtle px-4 py-3">
    <Heading>{say("需要处理的问题", "Issues to resolve")}</Heading>
    <Each of={props.issues} key="index">{issue => <View class="gap-0.5 py-1">
      <Text class="font-mono text-(length:--text-small) text-fail-text">{[readerName(issue().reader), issue().file, issue().key].filter(Boolean).join(" · ")}</Text>
      <Text class="text-(length:--text-body) text-fail-text">{problemText(issue().message)}</Text>
    </View>}</Each>
  </View></If>;
}
