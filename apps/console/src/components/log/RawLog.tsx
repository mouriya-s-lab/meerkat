import { Text, View } from "nsh";
import type { RawLogView } from "meerkat-native";
import { logText } from "../../i18n/log";

export function RawLog(props: { raw: RawLogView }) {
  return (
    <View class="gap-2">
      <If when={props.raw.skippedBytes > 0}>
        <Text class="select-text text-warn-text tabular-nums">{logText.rawSkipped(props.raw.skippedBytes, props.raw.totalBytes)}</Text>
      </If>
      <Text class="select-text font-mono text-ink-2">{props.raw.text}</Text>
    </View>
  );
}
