import { Scroll, Text, View } from "nsh";
import { Button } from "nsh/base";
import { type AgendaNode, Icon, type IconName, type IssuesView } from "meerkat-native";
import { heading, issues, stateName } from "../../i18n/issues";
import { ago } from "../../i18n/time";
import { now } from "../../state/console";
import { selectedIssue } from "../../state/nav";
import { Chip, Empty, Small } from "../ui";

export function Action(
  props: { label: string; onPress: () => void; active?: boolean; id?: string; icon?: IconName; text?: string },
) {
  return (
    <Button
      testID={props.id}
      accessibilityLabel={props.label}
      accessibilityState={{ selected: props.active }}
      onPress={props.onPress}
      class={`min-h-(--control) flex-row items-center gap-1 justify-center rounded-(--radius-control) border px-2 hover:bg-accent focus-visible:outline-ring ${
        props.active ? "border-selection bg-selected" : "border-border bg-background"
      }`}
    >
      <If when={props.icon}>{(icon) => <Icon name={icon()} color="ink-2" size={14} />}</If>
      <Text class="text-(length:--text-small) text-foreground">{props.text ?? props.label}</Text>
    </Button>
  );
}

export function progress(n: AgendaNode) {
  if (n.status.kind === "queue" && n.status.state === "deliberating" && n.review) return issues.review(n.review);
  if (n.total) return issues.implemented(n);
  if (n.status.kind === "queue" && (n.status.state === "failed" || n.status.state === "interrupted")) {
    return n.notes[0]?.split("\n")[0] ?? "";
  }
  return "";
}

function deps(view: IssuesView, node: AgendaNode) {
  const labels = (ids: number[]) => ids.map((i) => view.nodes[i].agenda).join(" ");
  return node.waits.length
    ? `← ${labels(node.waits)}`
    : node.blocksOpen.length
    ? `→ ${labels(node.blocksOpen)}`
    : "";
}

function Row(props: { view: IssuesView; node: AgendaNode }) {
  const n = () => props.node;
  const selected = () => selectedIssue() === n().key;
  return (
    <Button
      testID={`issue-row-${n().key}`}
      accessibilityLabel={n().title}
      accessibilityState={{ selected: selected() }}
      onPress={() => selectedIssue.set(n().key)}
      class={`min-h-(--row) flex-row items-center gap-2 border-b border-border px-3 hover:bg-accent ${
        selected() ? "bg-selected" : "bg-background"
      }`}
    >
      <Text class="w-11 tabular-nums text-ink-2">{n().agenda}</Text>
      <View class="min-w-0 flex-1 gap-0.5 py-1">
        <View class="flex-row items-center gap-1">
          <Text
            class={`line-clamp-1 shrink ${n().closed ? "text-ink-3" : "text-foreground"} ${
              n().superseded ? "line-through" : ""
            }`}
          >
            {n().title}
          </Text>
          <If when={n().user}>
            <Chip role="human">{issues.user()}</Chip>
          </If>
        </View>
        <Small>{stateName(n().status, props.view.statusField)}</Small>
      </View>
      <Text class="w-20 line-clamp-1 text-(length:--text-small) text-ink-2">{progress(n())}</Text>
      <Text class="w-16 line-clamp-1 text-(length:--text-small) text-ink-2">{deps(props.view, n())}</Text>
      <Text class="w-14 text-right text-(length:--text-small) tabular-nums text-ink-3">
        {n().updatedMs === null ? "" : ago(n().updatedMs!, now())}
      </Text>
    </Button>
  );
}

export function IssueList(props: { view: IssuesView; expand: () => void }) {
  return (
    <View class="flex-1">
      <View class="min-h-(--row) flex-row items-center gap-2 border-b border-border px-3">
        <Small class="w-11">{issues.agenda()}</Small>
        <Small class="flex-1">{issues.title()}</Small>
        <Small class="w-20">{issues.progress()}</Small>
        <Small class="w-16">{issues.deps()}</Small>
        <Small class="w-14 text-right">{issues.updated()}</Small>
      </View>
      <Scroll class="flex-1">
        <Each of={props.view.groups}>
          {(g) => (
            <View>
              <View class="min-h-(--row) flex-row items-center gap-2 bg-secondary px-3">
                <Text class="font-semibold text-ink-2">{heading(g().heading, props.view.statusField)}</Text>
                <Small class="tabular-nums">{String(g().count)}</Small>
              </View>
              <Each of={g().rows}>{(i) => <Row view={props.view} node={props.view.nodes[i()]} />}</Each>
              <If when={g().count > g().rows.length}>
                <Action
                  label={`${issues.folded(g().count - g().rows.length)} · ${issues.expand()}`}
                  onPress={props.expand}
                />
              </If>
            </View>
          )}
        </Each>
        <If when={!props.view.groups.length}>
          <Empty>{issues.empty()}</Empty>
        </If>
      </Scroll>
    </View>
  );
}
