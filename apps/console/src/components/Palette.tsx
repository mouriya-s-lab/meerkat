import { computed, keymap, signal, Text, View } from "nsh";
import { Command, Dialog, type CommandItem } from "nsh/base";
import { Icon } from "meerkat-native";
import { chooseLang, lang } from "../i18n";
import { queue } from "../i18n/auth";
import { PAGES, palette, sessionKind, type Page } from "../i18n/common";
import { paletteData, rebuildQueue, rewarm } from "../state/console";
import { PAGE_KEYS, REFRESH_KEY, refreshAll } from "../state/commands";
import { go, openDetail, paletteOpen, showIssues, showSession, type ProgramId } from "../state/nav";

const PER_GROUP = 6;

type Action =
  | { kind: "issue"; key: string }
  | { kind: "session"; program: ProgramId; id: string }
  | { kind: "go"; page: Page }
  | { kind: "refresh" }
  | { kind: "show"; view: "list" | "graph" }
  | { kind: "rewarm"; prewarm: string }
  | { kind: "rebuildQueue" }
  | { kind: "lang"; lang: "zh" | "en" };

const query = signal("");

function run(action: Action): void {
  query.set("");
  paletteOpen.set(false);
  switch (action.kind) {
    case "issue":
      openDetail(action.key);
      return;
    case "session":
      showSession({ program: action.program, id: action.id });
      return;
    case "go":
      go(action.page);
      return;
    case "refresh":
      refreshAll();
      return;
    case "show":
      showIssues(action.view);
      return;
    case "rewarm":
      void rewarm(action.prewarm);
      return;
    case "rebuildQueue":
      showIssues("list");
      void rebuildQueue();
      return;
    case "lang":
      chooseLang(action.lang);
      return;
  }
}

type Entry = { item: CommandItem; action: Action };

const entries = computed<Entry[]>(() => {
  const q = query().trim().toLowerCase().replace(/^#/, "");
  const matches = (text: string) => q === "" || text.toLowerCase().includes(q);
  const data = paletteData();
  const out: Entry[] = [];
  const issues = (data?.issues ?? [])
    .filter((issue) =>
      q === "" ? !issue.closed : matches(issue.agenda) || matches(issue.title) || String(issue.number) === q,
    )
    .slice(0, PER_GROUP);
  for (const issue of issues) {
    out.push({
      item: { id: `issue:${issue.key}`, label: `${issue.agenda}  ${issue.title}`, group: palette.groupIssues() },
      action: { kind: "issue", key: issue.key },
    });
  }
  const sessions = (data?.sessions ?? [])
    .filter((session) => matches(session.id) || matches(`${session.kind} ${session.subject}`))
    .slice(0, q === "" ? 3 : PER_GROUP);
  for (const session of sessions) {
    out.push({
      item: {
        id: `session:${session.program}:${session.id}`,
        label: `${sessionKind(session.kind)} · ${session.subject}`,
        group: palette.groupSessions(),
      },
      action: { kind: "session", program: session.program, id: session.id },
    });
  }
  const commands: Entry[] = [
    ...PAGES.map<Entry>((page) => ({
      item: { id: `go:${page}`, label: palette.goTo(page), shortcut: PAGE_KEYS[page] },
      action: { kind: "go", page },
    })),
    { item: { id: "show:list", label: palette.showList() }, action: { kind: "show", view: "list" } },
    { item: { id: "show:graph", label: palette.showGraph() }, action: { kind: "show", view: "graph" } },
    { item: { id: "refresh", label: palette.refreshNow(), shortcut: REFRESH_KEY }, action: { kind: "refresh" } },
    { item: { id: "rebuild-queue", label: queue.rebuild() }, action: { kind: "rebuildQueue" } },
    ...(data?.prewarms ?? []).map<Entry>((prewarm) => ({
      item: { id: `rewarm:${prewarm}`, label: palette.rewarm(prewarm) },
      action: { kind: "rewarm", prewarm },
    })),
    {
      item: { id: "lang:zh", label: palette.language("中文"), checked: lang() === "zh" },
      action: { kind: "lang", lang: "zh" },
    },
    {
      item: { id: "lang:en", label: palette.language("English"), checked: lang() === "en" },
      action: { kind: "lang", lang: "en" },
    },
  ];
  for (const command of commands) {
    if (matches(command.item.label)) out.push({ item: { ...command.item, group: palette.groupCommands() }, action: command.action });
  }
  return out;
});

export function Palette() {
  const choose = (id: string) => {
    const entry = entries().find((e) => e.item.id === id);
    if (entry) run(entry.action);
  };
  return (
    <Dialog
      open={paletteOpen()}
      animation="fade"
      accessibilityLabel={palette.hint()}
      onOpenChange={(event) => paletteOpen.set(event.open)}
      backdropClass="bg-black/20"
      class="mt-[84px] w-[60%] min-w-[564px] max-w-[720px] self-center overflow-hidden rounded-(--radius-panel) border border-border bg-popover shadow-xl"
    >
      <Command
        testID="palette"
        items={entries().map((e) => e.item)}
        query={query()}
        onQueryChange={(event) => query.set(event.query)}
        filterable={false}
        autoFocus
        placeholder={palette.hint()}
        accessibilityLabel={palette.hint()}
        searchPrefix={<Icon name="search" color="ink-3" />}
        searchBarClass="h-12 flex-row items-center gap-2 border-b border-border px-4"
        searchClass="flex-1 text-(length:--text-body) text-popover-foreground"
        listClass="max-h-[420px] py-1"
        groupClass="px-4 pt-2 pb-1"
        itemClass="group mx-1 h-(--row) flex-row items-center rounded-(--radius-control) px-3 focus:bg-selected checked:font-medium"
        renderItem={(entry) => (
          <View class="flex-1 flex-row items-center gap-2">
            <Text class="line-clamp-1 flex-1 text-(length:--text-body) text-popover-foreground">{entry.label}</Text>
            <If when={entry.checked}>
              <Icon name="check" color="ink-2" size={14} />
            </If>
            <If when={entry.shortcut}>
              {(shortcut) => <Text class="text-(length:--text-small) tabular-nums text-ink-3">{keymap.label(shortcut())}</Text>}
            </If>
          </View>
        )}
        renderGroup={(group) => <Text class="text-(length:--text-small) font-medium text-ink-3">{group.heading}</Text>}
        empty={<Text class="px-4 py-6 text-(length:--text-body) text-ink-3">{palette.noResults()}</Text>}
        footer={
          <View class="h-8 flex-row items-center gap-4 border-t border-border px-4">
            <Text class="text-(length:--text-small) text-ink-3">{`↑↓ ${palette.hintMove()}`}</Text>
            <Text class="text-(length:--text-small) text-ink-3">{`↩ ${palette.hintOpen()}`}</Text>
            <Text class="text-(length:--text-small) text-ink-3">esc</Text>
          </View>
        }
        onSelect={(event) => choose(event.id)}
        onCancel={() => paletteOpen.set(false)}
      />
    </Dialog>
  );
}
