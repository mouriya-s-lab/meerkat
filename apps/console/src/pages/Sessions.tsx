import { computed, horizontalSizeClass, keymap, platform, signal, View, windowSize } from "nsh";
import { createNavStack, NavPage, NavStack, ResizablePanel, ResizablePanelGroup, SplitView } from "nsh/base";
import { Sessions } from "meerkat-native";
import { Inspector } from "../components/sessions/Inspector";
import { select, selected, SessionTable } from "../components/sessions/Table";
import { meerkat, now, revision } from "../state/console";
import { openSession, paletteOpen, sessionFilter } from "../state/nav";

export function SessionsPage() {
  const query = signal("");
  const data = computed(() => { revision(); return Sessions.view(meerkat, now(), { ...sessionFilter(), query: query(), open: openSession() }); });
  const narrow = computed(() => windowSize().width < 900 || horizontalSizeClass() === "compact");
  function step(dir: number) {
    const rows = data()?.rows;
    if (!rows?.length || paletteOpen()) return;
    const index = rows.findIndex(selected);
    select(rows[index < 0 ? 0 : Math.max(0, Math.min(rows.length - 1, index + dir))]);
  }
  keymap.bind("j", () => step(1), { when: "notEditing", repeat: true });
  keymap.bind("k", () => step(-1), { when: "notEditing", repeat: true });
  const List = () => <If when={data()}>{v => <SessionTable view={v()} query={query()} search={v => query.set(v)} />}</If>;
  const Detail = () => <Inspector facts={data()?.inspector ?? null} narrow={narrow()} />;
  if (platform.os === "ios") {
    const list = createNavStack(["list"]), detail = createNavStack(["inspector"]);
    return <SplitView testID="page-sessions" class="flex-1" columnVisibility={narrow() && openSession() ? "detailOnly" : "all"}
      onColumnVisibilityChange={e => { if (narrow() && e.columnVisibility !== "detailOnly") openSession.set(null); }}
      sidebar={<NavStack state={list}>{() => <NavPage><List /></NavPage>}</NavStack>}
      detail={<NavStack state={detail}>{() => <NavPage><Detail /></NavPage>}</NavStack>} />;
  }
  return <View testID="page-sessions" class="flex-1"><If when={narrow()} else={
    <ResizablePanelGroup class="flex-1" handleClass="bg-border group-hover:bg-selection">
      <ResizablePanel minSize={340}><List /></ResizablePanel>
      <ResizablePanel size={372} minSize={340} fixed><Detail /></ResizablePanel>
    </ResizablePanelGroup>
  }><If when={openSession()} else={<List />}><Detail /></If></If></View>;
}
