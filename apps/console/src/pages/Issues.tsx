import { computed, horizontalSizeClass, keymap, platform, signal, View, windowSize } from "nsh";
import {
  createNavStack,
  Input,
  NavPage,
  NavStack,
  ResizablePanel,
  ResizablePanelGroup,
  SplitView,
} from "nsh/base";
import { type FinishedMode, type IssueGroup, Issues } from "meerkat-native";
import { AgendaDetail } from "../components/detail/AgendaDetail";
import { IssueGraph } from "../components/issues/Graph";
import { Inspector } from "../components/issues/Inspector";
import { Action, IssueList } from "../components/issues/List";
import { Empty, Skeleton, Small, SourceBar } from "../components/ui";
import { noticeText, queue } from "../i18n/auth";
import { shell } from "../i18n/common";
import { finishedName, groupName, issues } from "../i18n/issues";
import { fetchSource, meerkat, now, rebuildNotice, rebuildQueue, revision, settings, sourceState } from "../state/console";
import { issueView, openedAgenda, paletteOpen, selectedIssue } from "../state/nav";

const group = signal<IssueGroup | null>(null);
const groups: (IssueGroup | null)[] = [null, "attention", "deliberating", "ready", "waiting", "closed"];
const finishedOverride = signal<FinishedMode | null>(null);
const userOverride = signal<boolean | null>(null);
const query = signal("");

function IssuesBrowser() {
  const finished = computed(() => finishedOverride() ?? (settings()?.hideDecided ? "fold" : "show"));
  const user = computed(() => userOverride() ?? settings()?.userOnly ?? false);
  const data = computed(() => {
    revision();
    return Issues.view(meerkat, now(), user(), {
      group: group(),
      finished: finished(),
      query: query(),
      selected: selectedIssue(),
    });
  });
  const expand = () => finishedOverride.set("show");
  const narrow = computed(() => windowSize().width < 900 || horizontalSizeClass() === "compact");
  const list = createNavStack(["issues"]);
  const facts = createNavStack(["inspector"]);
  function step(dir: number) {
    const v = data();
    if (!v || paletteOpen() || openedAgenda()) return;
    const rows = v.groups.flatMap((g) => g.rows);
    if (!rows.length) return;
    const at = rows.findIndex((i) => v.nodes[i].key === selectedIssue());
    selectedIssue.set(v.nodes[rows[at < 0 ? 0 : Math.max(0, Math.min(rows.length - 1, at + dir))]].key);
  }
  keymap.bind("j", () => step(1), { when: "notEditing", repeat: true });
  keymap.bind("k", () => step(-1), { when: "notEditing", repeat: true });
  const Main = () => (
    <If when={data()} else={<Skeleton rows={8} />}>
      {(v) => (
        <If when={issueView() === "list"} else={<IssueGraph view={v()} expand={expand} />}>
          <IssueList view={v()} expand={expand} />
        </If>
      )}
    </If>
  );
  const Facts = () => (
    <If when={data()}>
      {(v) => (
        <If when={v().inspector} else={<Empty>{issues.select()}</Empty>}>
          {(info) => <Inspector view={v()} info={info()} />}
        </If>
      )}
    </If>
  );
  return (
    <View class="flex-1">
      <View class="min-h-(--toolbar) flex-row flex-wrap items-center gap-2 border-b border-border px-3 py-2">
        <Action
          icon="list"
          label={issues.list()}
          active={issueView() === "list"}
          onPress={() => issueView.set("list")}
        />
        <Action
          icon="graph"
          label={issues.graph()}
          active={issueView() === "graph"}
          onPress={() => issueView.set("graph")}
        />
        <Action
          label={`${issues.state()} · ${groupName(group())}`}
          onPress={() => group.set(groups[(groups.indexOf(group()) + 1) % groups.length])}
        />
        <Action
          label={`${issues.finished()} · ${finishedName(finished())}`}
          onPress={() =>
            finishedOverride.set(finished() === "fold" ? "show" : finished() === "show" ? "hide" : "fold")}
        />
        <Action
          id="user-only"
          label={`${issues.userOnly()} · ${issues.on(user())}`}
          active={user()}
          onPress={() => userOverride.set(!user())}
        />
        <Action
          id="rebuild-queue"
          icon="refresh"
          label={queue.rebuild()}
          onPress={() => void rebuildQueue()}
        />
        <If when={rebuildNotice()}>
          {(n) => <Small>{noticeText(n(), "rebuild")}</Small>}
        </If>
        <View class="flex-1" />
        <If when={data()}>
          {(v) => <Small class="tabular-nums">{issues.count(v().open, v().nodes.length)}</Small>}
        </If>
        <Input
          testID="issues-search"
          class="h-(--control) w-48 rounded-(--radius-control) border border-input px-2 text-foreground"
          placeholder={issues.search()}
          value={query()}
          onChange={(e) => query.set(e.value)}
        />
      </View>
      <SourceBar state={sourceState("project")} onRetry={() => void fetchSource("project")} />
      <SourceBar state={sourceState("queue")} onRetry={() => void fetchSource("queue")} />
      <If
        when={platform.os === "ios"}
        else={
          <If
            when={narrow()}
            else={
              <ResizablePanelGroup class="flex-1" handleClass="bg-border">
                <ResizablePanel minSize={300}>
                  <Main />
                </ResizablePanel>
                <ResizablePanel minSize={230} size={340}>
                  <Facts />
                </ResizablePanel>
              </ResizablePanelGroup>
            }
          >
            <If when={selectedIssue()} else={<Main />}>
              <Action label={shell.back()} onPress={() => selectedIssue.set(null)} />
              <Facts />
            </If>
          </If>
        }
      >
        <SplitView
          class="flex-1"
          columnVisibility={narrow() && selectedIssue() ? "detailOnly" : "all"}
          onColumnVisibilityChange={(e) => {
            if (narrow() && e.columnVisibility !== "detailOnly") selectedIssue.set(null);
          }}
          sidebar={
            <NavStack state={list}>
              {() => (
                <NavPage>
                  <Main />
                </NavPage>
              )}
            </NavStack>
          }
          detail={
            <NavStack state={facts}>
              {() => (
                <NavPage>
                  <Facts />
                </NavPage>
              )}
            </NavStack>
          }
        />
      </If>
    </View>
  );
}
export function IssuesPage() {
  return (
    <View testID="page-issues" class="flex-1">
      <If when={openedAgenda()} else={<IssuesBrowser />}>{(key) => <AgendaDetail issue={key()} />}</If>
    </View>
  );
}
