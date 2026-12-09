import { Text, View } from "nsh";
import type { SettingsBlock, SettingsGate, SettingsView } from "meerkat-native";
import { names, say } from "../../i18n";
import { parts } from "../../i18n/common";
import { categoryName, readerName } from "../../i18n/settings";
import { category, recheck, save } from "../../state/settings";
import { type Role, roleText, Small, TextButton, Title } from "../ui";

function reason(block: SettingsBlock): string {
  switch (block.kind) {
    case "invalid": return say(`无效：${block.path}`, `Invalid: ${block.path}`);
    case "conflict": return say(`冲突：${block.path}`, `Conflict: ${block.path}`);
    case "rejected": return say(`${readerName(block.reader)} 拒绝`, `${readerName(block.reader)} rejected the draft`);
    case "unreachable": return say(`${readerName(block.reader)} 不可达`, `${readerName(block.reader)} unreachable`);
    case "noInput": return say(`${readerName(block.reader)} 缺少输入`, `No input for ${readerName(block.reader)}`);
  }
  return block satisfies never;
}

function gateLine(gate: SettingsGate): { role: Role; text: string } {
  switch (gate.kind) {
    case "clean": return { role: "neutral", text: say("无更改", "Clean") };
    case "checking": return { role: "run", text: say("检查中…", "Checking…") };
    case "pass": return { role: "ok", text: say("检查通过", "Pass") };
    case "saving": return { role: "run", text: say("保存中…", "Saving…") };
    case "blocked": return { role: "fail", text: `${say("保存受阻：", "Blocked: ")}${names(gate.reasons.map(reason))}` };
  }
  return gate satisfies never;
}

export function SaveBar(props: { view: SettingsView }) {
  const gate = () => gateLine(props.view.gate);
  return <View class="gap-1 border-b border-border bg-background px-4 py-3">
    <View class="flex-row flex-wrap items-center gap-2">
      <View class="flex-1"><Title>{categoryName(category())}</Title><Small class="font-mono">{`${props.view.branch} @ ${props.view.head?.slice(0, 7) ?? "—"}`}</Small></View>
      <TextButton testID="settings-retry" label={parts.retry()} onPress={recheck} />
      <TextButton testID="settings-save" primary label={say("保存", "Save")} disabled={props.view.gate.kind !== "pass"} onPress={save} />
    </View>
    <Text testID="settings-gate" class={`text-(length:--text-small) ${roleText(gate().role)}`}>{gate().text}</Text>
    <If when={props.view.moved}><Small class="text-warn-text">{say("分支已有更新，请重试以读取新版本。", "The branch has changed. Retry to load the new head.")}</Small></If>
  </View>;
}
