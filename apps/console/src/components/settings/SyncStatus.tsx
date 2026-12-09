import { Text, View } from "nsh";
import type { SettingsSync, SettingsSyncState } from "meerkat-native";
import { names, say } from "../../i18n";
import { failure } from "../../i18n/common";
import { readerName } from "../../i18n/settings";
import { pull } from "../../state/settings";
import { Hairline, Heading, type Role, roleText, Small, TextButton } from "../ui";

function syncLine(state: SettingsSyncState): { role: Role; text: string } {
  switch (state.kind) {
    case "same": return { role: "ok", text: say("一致", "Same") };
    case "unknown": return { role: "neutral", text: say("未知", "Unknown") };
    case "older": return { role: "warn", text: `${say("版本较旧", "Older")} · ${names(state.files)}` };
    case "unreachable": return { role: "fail", text: `${say("不可达", "Unreachable")} · ${failure(state.error)}` };
  }
  return state satisfies never;
}

export function SyncStatus(props: { sync: SettingsSync }) {
  const checkout = () => { const c = props.sync.checkout; return c.kind === "available" ? c : null; };
  return <View testID="settings-sync" class="gap-2 px-3 py-4">
    <Heading>{say("配置同步", "Configuration sync")}</Heading>
    <Each of={props.sync.programs} key={p => p.program}>{p => <View class="gap-0.5">
      <Text class="text-(length:--text-body) text-ink-2">{readerName(p().program)}</Text>
      <Text class={`text-(length:--text-small) ${roleText(syncLine(p().state).role)}`}>{syncLine(p().state).text}</Text>
    </View>}</Each>
    <If when={checkout()}>{c => <View class="gap-1"><Hairline />
      <Heading>{say("本地检出", "Local checkout")}</Heading>
      <Small>{c().behind === null ? say("落后数未知", "Distance unknown") : say(`落后 ${c().behind} 次提交`, `Behind: ${c().behind}`)}</Small>
      <If when={c().op === "checking"}><Small>{say("正在检查…", "Checking…")}</Small></If>
      <If when={(c().behind ?? 0) > 0 || c().op === "pulling"}>
        <TextButton testID="settings-pull" label={c().op === "pulling" ? say("拉取中…", "Pulling…") : say("拉取", "Pull")}
          disabled={c().op === "pulling"} onPress={pull} />
      </If>
      <If when={c().error}>{err => <Small class="text-fail-text">{failure(err())}</Small>}</If>
      <If when={c().pullError}>{err => <Small class="text-fail-text">{failure(err())}</Small>}</If>
    </View>}</If>
  </View>;
}
