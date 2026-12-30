import { cleanup, computed, effect, windowSize, keymap, platform, Scroll, signal, Text, View } from "nsh";
import { Button, createNavStack, NavPage, NavStack, ResizablePanel, ResizablePanelGroup, SplitView, Tab, Tabs, TextView } from "nsh/base";
import { Icon, Implementations, type ImplGroupId, type ImplementationRow } from "meerkat-native";
import { AgendaLink, External, eventLine } from "../components/implementations/Timeline";
import { Empty, Hairline, Heading, IconButton, Num, Small, SourceBar, Title } from "../components/ui";
import { shell } from "../i18n/common";
import { groupName, impl, pull } from "../i18n/implementations";
import { agoOf, short, span } from "../i18n/time";
import { fetchSource, loadComments, meerkat, now, revision, sourceState } from "../state/console";
import { paletteOpen, selectedImplementation } from "../state/nav";

function Row(props: { row: ImplementationRow; onPress: () => void }) {
  return <View class="gap-1 px-2 py-1">
    <Button accessibilityLabel={props.row.title} accessibilityState={{ selected: selectedImplementation() === props.row.key }} class={`items-start gap-1 rounded-(--radius-control) px-2 py-2 hover:bg-accent ${selectedImplementation() === props.row.key ? "bg-accent" : ""}`} onPress={props.onPress}>
      <Text class="line-clamp-2 font-semibold tracking-[-0.02em]">{props.row.title}</Text>
      <Small>{props.row.key}</Small>
      <If when={props.row.openQuestions > 0}><Small class="tabular-nums">{[impl.waits(props.row.council?.label), ...(props.row.openQuestions > 1 ? [impl.questions(props.row.openQuestions)] : []), ...(props.row.since === null ? [] : [impl.waited(span(agoOf(props.row.since, now())))])].join(" · ")}</Small></If>
      <If when={props.row.group === "running" && props.row.lastAgent !== null}><Small class="tabular-nums">{impl.running(span(agoOf(props.row.lastAgent!, now())))}</Small></If>
      <If when={props.row.superseded}><Small>{impl.superseded()}</Small></If>
      <Each of={props.row.pulls}>{p => <Small>{pull(p())}</Small>}</Each>
      <If when={props.row.error}>{e => <Text class="text-fail-text">{impl.failed(e())}</Text>}</If>
    </Button>
    <If when={props.row.parent}>{p => <AgendaLink link={p()} label={impl.from(p().label)} />}</If>
    <Hairline />
  </View>;
}

function Inspector() {
  const tab = signal<"timeline" | "body">("timeline");
  const detail = computed(() => {
    revision();
    const key = selectedImplementation();
    return key ? Implementations.detail(meerkat, key, now()) : null;
  });
  let requested: string | null = null;
  effect(() => {
    const d = detail();
    const key = d && !d.held && !d.comments ? d.row.key : null;
    if (key === requested) return;
    requested = key;
    if (key) void loadComments(key);
  });
  return <Scroll class="flex-1 bg-background"><If when={detail()} else={<Empty>{impl.select()}</Empty>}>{d => <View class="gap-3 p-4">
    <Title>{d().row.title}</Title><Small>{`${d().row.key} · ${groupName(d().row.group)} · ${short(d().updated)}`}</Small>
    <If when={d().row.parent}>{p => <AgendaLink link={p()} label={impl.from(p().label)} />}</If>
    <External label={impl.github()} url={d().url} />
    <Tabs orientation="horizontal" class="self-start flex-row rounded-(--radius-control) bg-secondary p-1">
      <Tab class="rounded-(--radius-control) px-2 py-1 selected:bg-background" selected={tab() === "timeline"} onPress={() => tab.set("timeline")}><Text>{impl.timeline()}</Text></Tab>
      <Tab class="rounded-(--radius-control) px-2 py-1 selected:bg-background" selected={tab() === "body"} onPress={() => tab.set("body")}><Text>{impl.body()}</Text></Tab>
    </Tabs><Hairline />
    <If when={tab() === "timeline"} else={<If when={d().body} else={<Empty>{impl.noBody()}</Empty>}>{body => <TextView selectable markdown={body()} />}</If>}>
    <If when={d().held ? null : d().comments}>{state => <SourceBar state={state()} rows={3} onRetry={() => void loadComments(d().row.key)} />}</If>
    <If when={d().timeline?.length === 0}><Empty>{impl.noMarkers()}</Empty></If>
    <Each of={d().timeline ?? []}>{e => eventLine(e())}</Each>
    </If>
  </View>}</If></Scroll>;
}

export function ImplementationsPage() {
  const view = computed(() => { revision(); return Implementations.view(meerkat, now()); });
  const folded = signal<Record<ImplGroupId, boolean>>({ waiting: false, running: false, todo: false, done: true });
  function step(direction: number) {
    if (paletteOpen()) return;
    const rows = view()?.groups.filter(g => !folded()[g.id]).flatMap(g => g.rows) ?? [];
    if (!rows.length) return;
    const i = rows.findIndex(r => r.key === selectedImplementation());
    selectedImplementation.set(rows[Math.max(0, Math.min(rows.length - 1, i + direction))].key);
  }
  cleanup(keymap.bind({ j: () => step(1), k: () => step(-1) }, { when: "notEditing" }));
  const List = () => <Scroll testID="impl-list" class="flex-1 bg-background">
      <SourceBar state={sourceState("project")} rows={4} onRetry={() => void fetchSource("project")} />
      <SourceBar state={sourceState("implementations")} onRetry={() => void fetchSource("implementations")} />
      <If when={view()?.groups.length === 0}><Empty>{impl.empty()}</Empty></If>
      <Each of={view()?.groups ?? []}>{g => <View>
        <Button accessibilityLabel={groupName(g().id)} accessibilityState={{ expanded: !folded()[g().id] }} class="min-h-(--row) flex-row items-center gap-2 bg-secondary px-3" onPress={() => folded.update(f => ({ ...f, [g().id]: !f[g().id] }))}>
          <Icon name={folded()[g().id] ? "chevronRight" : "chevronDown"} color="ink-3" /><Heading>{groupName(g().id)}</Heading><Num>{g().count}</Num>
        </Button>
        <If when={!folded()[g().id]}><Each of={g().rows}>{r => <Row row={r()} onPress={() => selectedImplementation.set(r().key)} />}</Each></If>
      </View>}</Each>
    </Scroll>;
  const compact = () => windowSize().width < 900;
  const Detail = () => <View class="min-w-0 flex-1"><If when={compact()}><IconButton icon="arrowLeft" label={shell.back()} onPress={() => selectedImplementation.set(null)} /></If><Inspector /></View>;
  if (platform.os === "ios") {
    const list = createNavStack(["list"]), detail = createNavStack(["inspector"]);
    return <SplitView testID="page-implementations" class="flex-1" columnVisibility={compact() && selectedImplementation() ? "detailOnly" : "all"} onColumnVisibilityChange={e => { if (compact() && e.columnVisibility !== "detailOnly") selectedImplementation.set(null); }}
      sidebar={<NavStack state={list}>{() => <NavPage><List /></NavPage>}</NavStack>}
      detail={<NavStack state={detail}>{() => <NavPage><Detail /></NavPage>}</NavStack>}
    />;
  }
  return <View testID="page-implementations" class="flex-1"><If when={compact()} else={
    <ResizablePanelGroup class="flex-1" handleClass="bg-border">
      <ResizablePanel minSize={260} size={380}><List /></ResizablePanel>
      <ResizablePanel minSize={280}><Detail /></ResizablePanel>
    </ResizablePanelGroup>
  }><If when={selectedImplementation()} else={<List />}><Detail /></If></If></View>;
}
