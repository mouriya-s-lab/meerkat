import { computed, Scroll, type ScrollRef, signal, Text, View } from "nsh";
import { Button } from "nsh/base";
import type { IssuesView } from "meerkat-native";
import { issues, stateName } from "../../i18n/issues";
import { selectedIssue } from "../../state/nav";
import { Action, progress } from "./List";
import { Empty, Small } from "../ui";

export function IssueGraph(props: { view: IssuesView; expand: () => void }) {
  let scroll: ScrollRef | undefined;
  const size = signal({ width: 0, height: 0 });
  const scale = signal(1);
  const diagram = () => props.view.diagram;
  const setZoom = (z: number) => scroll?.zoomTo({ scale: Math.max(.2, Math.min(3, z)), x: 0, y: 0 });
  const edges = computed(() =>
    diagram().edges.flatMap((e) => {
      if (!e.route || e.relation.kind === "ignored") return [];
      const points = e.route;
      return points.slice(1).map(([x, y], i) => ({
        left: Math.min(x, points[i][0]),
        top: Math.min(y, points[i][1]),
        width: Math.max(2, Math.abs(x - points[i][0])),
        height: Math.max(2, Math.abs(y - points[i][1])),
        selected: [e.from, e.to].some((k) => props.view.nodes[k].key === selectedIssue()),
      }));
    })
  );
  return (
    <View class="flex-1" onLayout={(e) => size.set(e.bounds.size)}>
      <Scroll
        class="flex-1"
        ref={(r) => {
          scroll = r;
        }}
        minimumZoomScale={.2}
        maximumZoomScale={3}
        centerContent
        onScroll={(e) => scale.set(e.zoomScale)}
      >
        <View style={{ width: diagram().width, height: diagram().height }}>
          <Each of={diagram().columns}>
            {(c, i) => (
              <Text
                class="absolute text-(length:--text-small) text-ink-3"
                style={{ left: diagram().columnX[i()], top: 10 }}
              >
                {issues.column(i(), c().length)}
              </Text>
            )}
          </Each>
          <Each of={edges()}>
            {(e) => (
              <View
                class={`absolute ${e().selected ? "bg-selection" : "bg-border-strong"}`}
                style={{ left: e().left, top: e().top, width: e().width, height: e().height }}
              />
            )}
          </Each>
          <Each of={diagram().columns.flat()}>
            {(i) => {
              const node = () => props.view.nodes[i()];
              const rect = () => node().bounds!;
              return (
                <Button
                  accessibilityLabel={node().title}
                  accessibilityState={{ selected: selectedIssue() === node().key }}
                  onPress={() => selectedIssue.set(node().key)}
                  class={`absolute justify-center rounded-(--radius-control) border px-2 hover:border-selection ${
                    selectedIssue() === node().key
                      ? "border-selection bg-selected"
                      : "border-border-strong bg-background"
                  }`}
                  style={{ left: rect().x, top: rect().y, width: rect().width, height: rect().height }}
                >
                  <View class="flex-row items-center gap-1">
                    <Small>{node().agenda}</Small>
                    <Text class="line-clamp-1 shrink font-medium text-foreground">{node().title}</Text>
                  </View>
                  <Text class="line-clamp-1 text-(length:--text-small) text-ink-3">
                    {progress(node()) || stateName(node().status, props.view.statusField)}
                  </Text>
                </Button>
              );
            }}
          </Each>
        </View>
      </Scroll>
      <If when={!diagram().columns.length && !diagram().folded.length}>
        <Empty>{issues.empty()}</Empty>
      </If>
      <If when={diagram().folded.length}>
        <View class="gap-1 p-2">
          <Small>
            {[
              issues.folded(diagram().folded.length),
              ...diagram().chains.map((c) => c.map((i) => props.view.nodes[i].agenda).join(" → ")),
            ].join(" · ")}
          </Small>
          <Action label={issues.expand()} onPress={props.expand} />
        </View>
      </If>
      <View class="flex-row items-center justify-end gap-2 border-t border-border px-2 py-1">
        <Action label={issues.zoomOut()} text="−" onPress={() => setZoom(scale() / 1.25)} />
        <Small class="tabular-nums">{`${Math.round(scale() * 100)}%`}</Small>
        <Action label={issues.zoomIn()} text="+" onPress={() => setZoom(scale() * 1.25)} />
        <Action
          label={issues.fit()}
          onPress={() => setZoom(Math.min(1, size().width / diagram().width, size().height / diagram().height))}
        />
      </View>
    </View>
  );
}
