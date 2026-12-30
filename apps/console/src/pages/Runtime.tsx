import { computed, platform, Scroll, signal, View, windowSize } from "nsh";
import { AlertDialog, createNavStack, NavPage, NavStack, ResizablePanel, ResizablePanelGroup, SplitView } from "nsh/base";
import { Runtime, type RewarmView } from "meerkat-native";
import { AuthPanel } from "../components/runtime/Auth";
import { Prewarms, Inspector, type RewarmActions } from "../components/runtime/Prewarms";
import { Limits, Programs } from "../components/runtime/Panels";
import { Empty, TextButton } from "../components/ui";
import { shell } from "../i18n/common";
import { rewarmResult, rt } from "../i18n/runtime";
import { meerkat, now, revision, rewarm } from "../state/console";

const outcomes = signal<ReadonlyMap<string, RewarmView | "sending">>(new Map());

export function RuntimePage() {
  const selected = signal<string | null>(null);
  const compact = computed(() => windowSize().width < 900);
  const data = computed(() => { revision(); return Runtime.view(meerkat, now()); });
  const current = computed(() => data()?.prewarms.find(p => p.id === selected()) ?? data()?.prewarms[0]);
  const actions: RewarmActions = {
    busy: p => p.state === "warming" || outcomes().get(p.id) === "sending",
    answer: id => {
      const result = outcomes().get(id);
      return result === "sending" ? rt.sending() : result ? rewarmResult(result) : "";
    },
    ask: async prewarm => {
      const response = await AlertDialog.show({ title: rt.confirm(), description: rt.detail(prewarm), closeOnEscape: true,
        actions: [{ id: "cancel", label: rt.cancel(), role: "cancel" }, { id: "rewarm", label: rt.rewarm(), role: "destructive" }] });
      const p = data()?.prewarms.find(item => item.id === prewarm.id);
      if (response.action !== "rewarm" || !p || actions.busy(p)) return;
      outcomes.update(previous => new Map(previous).set(p.id, "sending"));
      const result = await rewarm(p.id);
      outcomes.update(previous => new Map(previous).set(p.id, result));
    },
  };
  const List = () => <Scroll class="flex-1"><If when={data()}>{d => <View class="gap-4 p-3">
    <AuthPanel stores={d().auth} />
    <Prewarms data={d()} actions={actions} selected={current()?.id} choose={id => selected.set(id)} /><Programs data={d()} /><Limits data={d()} />
  </View>}</If></Scroll>;
  const Detail = () => <Scroll class="flex-1">
    <If when={compact()}><TextButton label={shell.back()} onPress={() => selected.set(null)} /></If>
    <If when={current()} else={<Empty>{rt.select()}</Empty>}>{p => <Inspector prewarm={p()} hours={data()!.hours} actions={actions} />}</If>
  </Scroll>;
  if (platform.os === "ios") {
    const list = createNavStack(["prewarms"]);
    const detail = createNavStack(["inspector"]);
    return <SplitView testID="page-runtime" class="flex-1" columnVisibility={compact() && selected() ? "detailOnly" : "all"}
      onColumnVisibilityChange={e => { if (e.columnVisibility !== "detailOnly" && compact()) selected.set(null); }}
      sidebar={<NavStack state={list}>{() => <NavPage><List /></NavPage>}</NavStack>}
      detail={<NavStack state={detail}>{() => <NavPage><Detail /></NavPage>}</NavStack>} />;
  }
  return <View testID="page-runtime" class="flex-1"><If when={compact()} else={
    <ResizablePanelGroup class="flex-1" handleClass="bg-border"><ResizablePanel minSize={320}><List /></ResizablePanel>
      <ResizablePanel size={352} minSize={220}><Detail /></ResizablePanel></ResizablePanelGroup>
  }><If when={selected()} else={<List />}><Detail /></If></If></View>;
}
