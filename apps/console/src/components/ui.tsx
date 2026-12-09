import { type JSX, Text, View } from "nsh";
import { Button } from "nsh/base";
import { Icon, type IconName, type SourceState, type Tone, type UsageView } from "meerkat-native";
import { cacheDetail, cacheHit, telemetry } from "../i18n/auth";
import { failure, parts } from "../i18n/common";
import { clock } from "../i18n/time";

export type Role = Tone | "ok" | "run" | "wait" | "human";

export function roleText(role: Role): string {
  switch (role) {
    case "neutral":
      return "text-ink-3";
    case "warn":
      return "text-warn-text";
    case "fail":
      return "text-fail-text";
    case "ok":
      return "text-ok-text";
    case "run":
      return "text-run-text";
    case "wait":
      return "text-wait-text";
    case "human":
      return "text-human-text";
  }
}

export function roleFill(role: Role): string {
  switch (role) {
    case "neutral":
      return "bg-secondary";
    case "warn":
      return "bg-warn-subtle";
    case "fail":
      return "bg-fail-subtle";
    case "ok":
      return "bg-ok-subtle";
    case "run":
      return "bg-run-subtle";
    case "wait":
      return "bg-wait-subtle";
    case "human":
      return "bg-human-subtle";
  }
}

export function roleInk(role: Role): string {
  switch (role) {
    case "neutral":
      return "ink-3";
    case "warn":
      return "warn";
    case "fail":
      return "fail";
    case "ok":
      return "ok";
    case "run":
      return "run";
    case "wait":
      return "wait";
    case "human":
      return "human";
  }
}

export function roleBar(role: Role): string {
  switch (role) {
    case "neutral":
      return "bg-ink-3";
    case "warn":
      return "bg-warn";
    case "fail":
      return "bg-fail";
    case "ok":
      return "bg-ok";
    case "run":
      return "bg-run";
    case "wait":
      return "bg-wait";
    case "human":
      return "bg-human";
  }
}

export function Title(props: { children: string }) {
  return <Text class="text-(length:--text-title) font-semibold tracking-[-0.02em] text-foreground">{props.children}</Text>;
}

export function Heading(props: { children: string }) {
  return <Text class="text-(length:--text-heading) font-semibold tracking-[-0.02em] text-foreground">{props.children}</Text>;
}

export function Small(props: { children: string; class?: string }) {
  return <Text class={`text-(length:--text-small) text-ink-3 ${props.class ?? ""}`}>{props.children}</Text>;
}

export function Num(props: { children: string | number; class?: string }) {
  return <Text class={`tabular-nums ${props.class ?? ""}`}>{String(props.children)}</Text>;
}

export function Hairline(props: { vertical?: boolean }) {
  return <View class={props.vertical ? "w-px self-stretch bg-border" : "h-px w-full bg-border"} />;
}

export function Panel(props: { title?: string; trailing?: JSX.Element; children?: JSX.Element; class?: string }) {
  return (
    <View class={`rounded-(--radius-panel) border border-border bg-card ${props.class ?? ""}`}>
      <If when={props.title}>
        <View class="min-h-(--row) flex-row items-center gap-2 px-4 pt-3 pb-2">
          <View class="flex-1">
            <Heading>{props.title ?? ""}</Heading>
          </View>
          {props.trailing}
        </View>
      </If>
      {props.children}
    </View>
  );
}

export function IconButton(props: { icon: IconName; label: string; onPress: () => void; disabled?: boolean }) {
  return (
    <Button
      class="size-(--control) items-center justify-center rounded-(--radius-control) hover:bg-accent focus-visible:outline-2 focus-visible:outline-ring disabled:opacity-45"
      accessibilityLabel={props.label}
      tooltip={<Text class="text-(length:--text-small)">{props.label}</Text>}
      disabled={props.disabled}
      onPress={props.onPress}
    >
      <Icon name={props.icon} color="ink-2" />
    </Button>
  );
}

export function TextButton(props: { label: string; onPress: () => void; disabled?: boolean; primary?: boolean; testID?: string }) {
  return (
    <Button
      testID={props.testID}
      class={`h-(--control) flex-row items-center rounded-(--radius-control) px-3 focus-visible:outline-2 focus-visible:outline-ring disabled:opacity-45 ${
        props.primary ? "bg-primary hover:opacity-90" : "border border-input bg-background hover:bg-accent"
      }`}
      disabled={props.disabled}
      onPress={props.onPress}
    >
      <Text class={`text-(length:--text-body) font-medium ${props.primary ? "text-primary-foreground" : "text-foreground"}`}>{props.label}</Text>
    </Button>
  );
}

export function Chip(props: { role: Role; children: string }) {
  return (
    <View class={`rounded-(--radius-chip) px-1.5 py-0.5 ${roleFill(props.role)}`}>
      <Text class={`text-(length:--text-small) font-medium ${roleText(props.role)}`}>{props.children}</Text>
    </View>
  );
}

export function Meter(props: { fill: number; role: Role }) {
  return (
    <View class="h-(--space-1) w-full overflow-hidden rounded-full bg-secondary">
      <View class={`h-full rounded-full ${roleBar(props.role)}`} style={{ width: `${Math.round(Math.min(1, Math.max(0, props.fill)) * 100)}%` }} />
    </View>
  );
}

export function Skeleton(props: { rows: number }) {
  return (
    <View class="gap-1 px-4 py-2">
      <Each of={Array.from({ length: props.rows }, (_, i) => i)}>
        {(i) => <View class="h-(--row) justify-center"><View class={`h-3 rounded-(--radius-chip) bg-secondary ${i() % 2 === 0 ? "w-3/5" : "w-2/5"}`} /></View>}
      </Each>
    </View>
  );
}

export function SourceBar(props: { state: SourceState; rows?: number; onRetry: () => void }) {
  return (
    <If when={props.state.error} else={<If when={!props.state.loaded && (props.rows ?? 0) > 0}><Skeleton rows={props.rows ?? 0} /></If>}>
      {(error) => (
        <View class="mx-4 my-2 flex-row items-start gap-2 rounded-(--radius-control) bg-fail-subtle px-3 py-2">
          <Icon name="cross" color="fail" size={14} />
          <View class="flex-1 gap-0.5">
            <Text class="line-clamp-1 text-(length:--text-body) text-fail-text">{failure(error())}</Text>
            <Text class="text-(length:--text-small) tabular-nums text-ink-3">{parts.lastLoaded(props.state.at === null ? null : clock(props.state.at))}</Text>
          </View>
          <Button class="rounded-(--radius-control) px-2 py-0.5 hover:bg-accent" onPress={props.onRetry}>
            <Text class="text-(length:--text-small) font-medium text-foreground">{parts.retry()}</Text>
          </Button>
        </View>
      )}
    </If>
  );
}

export function CacheHit(props: { usage: UsageView | null; testID?: string }) {
  return (
    <If when={props.usage} else={<Text class="text-(length:--text-small) tabular-nums text-ink-3">—</Text>}>
      {(usage) => (
        <View testID={props.testID} accessibilityLabel={`${telemetry.cacheHit()} ${cacheHit(usage())}`}
          tooltip={<Text class="text-(length:--text-small) tabular-nums">{cacheDetail(usage())}</Text>}
          class="rounded-(--radius-chip) bg-secondary px-1.5 py-0.5">
          <Text class="text-(length:--text-small) font-medium tabular-nums text-foreground">{cacheHit(usage())}</Text>
        </View>
      )}
    </If>
  );
}

export function Empty(props: { children: string }) {
  return (
    <View class="items-center justify-center px-4 py-6">
      <Text class="text-(length:--text-body) text-ink-3">{props.children}</Text>
    </View>
  );
}
