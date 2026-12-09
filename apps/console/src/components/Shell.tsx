import { computed, keymap, platform, Text, View, windowSize } from "nsh";
import { Button, TitleBar } from "nsh/base";
import { Icon, type Count, type IconName, type ProgramStatus, type RateView } from "meerkat-native";
import { pageTitle, PAGES, program, shell, status, type Page } from "../i18n/common";
import { hm } from "../i18n/time";
import { lastRefresh, now, settings, shellView } from "../state/console";
import { PALETTE_KEY, refreshAll, togglePalette } from "../state/commands";
import { go, page } from "../state/nav";
import { Hairline, IconButton, Meter, roleText, Title } from "./ui";
import { Palette } from "./Palette";
import { OverviewPage } from "../pages/Overview";
import { IssuesPage } from "../pages/Issues";
import { ImplementationsPage } from "../pages/Implementations";
import { SessionsPage } from "../pages/Sessions";
import { RuntimePage } from "../pages/Runtime";
import { SettingsPage } from "../pages/Settings";

const ICONS: Record<Page, IconName> = {
  overview: "overview",
  issues: "graph",
  implementations: "code",
  sessions: "sessions",
  runtime: "runtime",
  settings: "config",
};

type Group = "none" | "council" | "run";

const GROUPS: Record<Page, Group> = {
  overview: "none",
  issues: "council",
  implementations: "council",
  sessions: "council",
  runtime: "run",
  settings: "run",
};

function groupTitle(group: Group): string | null {
  switch (group) {
    case "none":
      return null;
    case "council":
      return shell.groupCouncil();
    case "run":
      return shell.groupRun();
  }
}

export const WIDE = 900;

function countOf(target: Page): Count | null {
  return shellView()?.counts[target] ?? null;
}

function CountLabel(props: { target: Page }) {
  return (
    <If when={countOf(props.target)}>
      {(count) => (
        <Text class={`text-(length:--text-small) tabular-nums ${roleText(count().tone)}`}>{String(count().n)}</Text>
      )}
    </If>
  );
}

function NavRow(props: { target: Page }) {
  const selected = () => page() === props.target;
  return (
    <Button
      testID={`nav-${props.target}`}
      role="tab"
      selected={selected()}
      accessibilityLabel={pageTitle(props.target)}
      class="h-7 flex-row items-center gap-2 rounded-(--radius-control) px-2 hover:bg-accent selected:bg-nav-selected focus-visible:outline-2 focus-visible:outline-ring"
      onPress={() => go(props.target)}
    >
      <Icon name={ICONS[props.target]} color={selected() ? "foreground" : "ink-2"} />
      <Text class={`flex-1 text-(length:--text-body) ${selected() ? "font-medium text-foreground" : "text-ink-2"}`}>{pageTitle(props.target)}</Text>
      <CountLabel target={props.target} />
    </Button>
  );
}

function SearchButton() {
  return (
    <Button
      testID="search"
      accessibilityLabel={shell.searchHint()}
      class="h-(--control) flex-row items-center gap-2 rounded-(--radius-control) border border-border bg-background/60 px-2 hover:border-border-strong"
      onPress={togglePalette}
    >
      <Icon name="search" color="ink-3" size={14} />
      <Text class="flex-1 text-(length:--text-body) text-ink-3">{shell.searchHint()}</Text>
      <Text class="text-(length:--text-small) text-ink-3">{keymap.label(PALETTE_KEY)}</Text>
    </Button>
  );
}

function ProgramLine(props: { status: ProgramStatus }) {
  const reach = () => props.status.reach;
  return (
    <View class="h-6 flex-row items-center gap-2">
      <View
        class={`size-2 rounded-full ${reach() === "online" ? "bg-ok" : reach() === "unreachable" ? "bg-fail" : "border border-ink-4"}`}
      />
      <Text class="text-(length:--text-small) text-ink-2">{program(props.status.program)}</Text>
      <View class="flex-1" />
      <Text
        class="line-clamp-1 text-(length:--text-small) tabular-nums text-ink-3"
        tooltip={<Text class="text-(length:--text-small)">{props.status.version ?? ""}</Text>}
      >
        {reach() === "checking" ? shell.checking() : reach() === "unreachable" && !props.status.shortVersion ? status.unreachable() : (props.status.shortVersion ?? "")}
      </Text>
    </View>
  );
}

function RateBlock(props: { rate: RateView | null }) {
  return (
    <If
      when={props.rate}
      else={
        <View class="flex-row items-center">
          <Text class="flex-1 text-(length:--text-small) text-ink-3">{shell.githubApi()}</Text>
          <Text class="text-(length:--text-small) text-ink-3">{shell.unknown()}</Text>
        </View>
      }
    >
      {(rate) => (
        <View testID="rate" class="gap-1">
          <View class="flex-row items-center gap-2">
            <Text class="flex-1 text-(length:--text-small) text-ink-3">{shell.githubApi()}</Text>
            <If when={rate().low}>
              <Icon name="alert" color="warn" size={14} />
            </If>
            <Text class="text-(length:--text-small) tabular-nums text-ink-3">{shell.allowance(rate().remaining, rate().limit)}</Text>
          </View>
          <Meter fill={rate().fill} role={rate().low ? "warn" : "ok"} />
          <Text class="text-(length:--text-small) tabular-nums text-ink-3">{shell.resets(hm(rate().resetMs))}</Text>
        </View>
      )}
    </If>
  );
}

function Sidebar() {
  return (
    <View
      testID="sidebar"
      macos={{ backdrop: { material: "sidebar", blending: "behindWindow" } }}
      class={`w-(--sidebar-width) shrink-0 border-r border-border ${platform.os === "macos" ? "bg-transparent" : "bg-sidebar"}`}
    >
      <TitleBar class="h-(--toolbar)" />
      <View class="gap-1 px-3">
        <SearchButton />
        <View class="h-2" />
        <Each of={PAGES}>
          {(target, index) => (
            <View class="gap-1">
              <If when={GROUPS[target()] !== "none" && (index() === 0 || GROUPS[PAGES[index() - 1]] !== GROUPS[target()])}>
                <Text class="px-2 pt-3 pb-1 text-(length:--text-small) font-medium text-ink-3">{groupTitle(GROUPS[target()]) ?? ""}</Text>
              </If>
              <NavRow target={target()} />
            </View>
          )}
        </Each>
      </View>
      <View class="flex-1" />
      <Hairline />
      <View class="gap-1 px-4 py-3">
        <Each of={shellView()?.programs ?? []}>{(status) => <ProgramLine status={status()} />}</Each>
        <View class="h-1" />
        <RateBlock rate={shellView()?.rate ?? null} />
      </View>
    </View>
  );
}

function CompactNav() {
  return (
    <TitleBar class="min-h-(--toolbar) flex-row flex-wrap items-center gap-2 border-b border-border bg-sidebar px-3">
      <Text class="text-(length:--text-heading) font-semibold tracking-[-0.02em] text-foreground">{shell.appName()}</Text>
      <View class="flex-1 flex-row gap-1" role="tablist">
        <Each of={PAGES}>
          {(target) => (
            <Button
              testID={`tab-${target()}`}
              role="tab"
              selected={page() === target()}
              accessibilityLabel={pageTitle(target())}
              class="h-(--control) flex-row items-center gap-1 rounded-(--radius-control) px-2 hover:bg-accent selected:bg-nav-selected"
              onPress={() => go(target())}
            >
              <Text class={`text-(length:--text-body) ${page() === target() ? "font-medium text-foreground" : "text-ink-2"}`}>{pageTitle(target())}</Text>
              <CountLabel target={target()} />
            </Button>
          )}
        </Each>
      </View>
      <IconButton icon="search" label={shell.searchHint()} onPress={togglePalette} />
    </TitleBar>
  );
}

function PageToolbar(props: { wide: boolean }) {
  const content = () => (
    <>
      <Title>{pageTitle(page())}</Title>
      <If when={page() === "sessions"}>
        <Text class="text-(length:--text-small) text-ink-3">{shell.lastHours(settings()?.sessionFailureHours ?? 24)}</Text>
      </If>
      <View class="flex-1" />
      <Text testID="updated" class="text-(length:--text-small) tabular-nums text-ink-3">{shell.updated(lastRefresh(), now())}</Text>
      <IconButton icon="refresh" label={shell.refresh()} onPress={refreshAll} />
    </>
  );
  return (
    <If
      when={props.wide}
      else={<View class="h-(--toolbar) shrink-0 flex-row items-center gap-3 border-b border-border px-6">{content()}</View>}
    >
      <TitleBar class="h-(--toolbar) shrink-0 flex-row items-center gap-3 border-b border-border px-6">{content()}</TitleBar>
    </If>
  );
}

function PageBody() {
  return (
    <View class="min-h-0 min-w-0 flex-1">
      <If when={page() === "overview"}>
        <OverviewPage />
      </If>
      <If when={page() === "issues"}>
        <IssuesPage />
      </If>
      <If when={page() === "implementations"}>
        <ImplementationsPage />
      </If>
      <If when={page() === "sessions"}>
        <SessionsPage />
      </If>
      <If when={page() === "runtime"}>
        <RuntimePage />
      </If>
      <If when={page() === "settings"}>
        <SettingsPage />
      </If>
    </View>
  );
}

export function Shell() {
  const wide = computed(() => windowSize().width >= WIDE);
  return (
    <View class="flex-1 bg-background font-sans text-foreground">
      <If
        when={wide()}
        else={
          <View class="flex-1">
            <CompactNav />
            <PageToolbar wide={false} />
            <PageBody />
          </View>
        }
      >
        <View class="flex-1 flex-row">
          <Sidebar />
          <View class="min-w-0 flex-1 bg-background">
            <PageToolbar wide />
            <PageBody />
          </View>
        </View>
      </If>
      <Palette />
    </View>
  );
}
