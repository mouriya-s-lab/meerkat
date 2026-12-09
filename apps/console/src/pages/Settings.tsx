import { computed, Scroll, Text, View } from "nsh";
import { Toast } from "nsh/base";
import { Categories } from "../components/settings/Categories";
import { FileSection } from "../components/settings/FileSection";
import { OtherFiles } from "../components/settings/OtherFiles";
import { SaveBar } from "../components/settings/SaveBar";
import { Summary } from "../components/settings/Summary";
import { SyncStatus } from "../components/settings/SyncStatus";
import { Hairline, Skeleton, Small, TextButton } from "../components/ui";
import { say } from "../i18n";
import { failure } from "../i18n/common";
import { editErrorText } from "../i18n/settings";
import { category, editNotice, recheck, settingsView } from "../state/settings";

export function SettingsPage() {
  void recheck();
  const selected = computed(() => settingsView()?.categories.find(c => c.id === category()));
  const listingError = computed(() => { const listing = settingsView()?.listing; return listing?.kind === "failed" ? listing.error : null; });
  return <View testID="page-settings" class="flex-1 flex-row bg-sunken">
    <If when={settingsView()} else={<Skeleton rows={4} />}>{view => <>
      <View class="w-(--sidebar-width) border-r border-border bg-sidebar"><Scroll class="flex-1">
        <Categories categories={view().categories} /><Hairline /><SyncStatus sync={view().sync} />
      </Scroll></View>
      <View class="flex-1"><SaveBar view={view()} />
        <If when={editNotice()}>{err => <Toast accessibilityLabel={editErrorText(err())} onDismissRequest={() => editNotice.set(null)}
          class="flex-row items-center gap-2 bg-fail-subtle px-4 py-2"><Text class="flex-1 text-fail-text">{editErrorText(err())}</Text>
          <TextButton label={say("关闭", "Dismiss")} onPress={() => editNotice.set(null)} /></Toast>}</If>
        <Scroll class="flex-1"><View class="gap-5 p-4">
          <If when={listingError()}>{err => <Small class="text-fail-text">{failure(err())}</Small>}</If>
          <Summary testID="settings-summary" issues={view().summary} />
          <If when={view().head !== null} else={<If when={!listingError()}><Skeleton rows={3} /></If>}>
            <If when={selected()}>{c => <If when={c().id === "other"} else={
              <Each of={c().files} key={f => f.path}>{f => <FileSection path={f().path} />}</Each>
            }><OtherFiles files={c().files} /></If>}</If>
          </If>
        </View></Scroll>
      </View>
    </>}</If>
  </View>;
}
