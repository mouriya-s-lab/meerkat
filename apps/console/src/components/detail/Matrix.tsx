import { computed, signal, Text, View } from "nsh";
import { Button } from "nsh/base";
import type { AgendaDecision, AgendaVersion } from "meerkat-native";
import { cellLabel, detail, glyph } from "../../i18n/detail";
import { External } from "../implementations/Timeline";
import { Hairline, Heading, Small } from "../ui";

export function Matrix(props: { version: AgendaVersion; decision: AgendaDecision | null }) {
  const selected = signal<{ version: number; seat: string; row: string } | null>(null);
  const reason = computed(() => {
    const v = props.version, s = selected();
    if (!s || s.version !== v.number) return null;
    const i = v.columns.findIndex((c) => c.seat === s.seat), cell = v.rows.find((r) => r.id === s.row)?.cells[i];
    return cell ? { seat: v.columns[i], cell, row: s.row } : null;
  });
  return (
    <View class="gap-2">
      <Heading>{detail.votes()}</Heading>
      <View class="flex-row items-end gap-1">
        <Small class="flex-1">{detail.row()}</Small>
        <Each of={props.version.columns}>{(c) => <Small class="w-16 text-center">{c().seat}</Small>}</Each>
      </View>
      <Each of={props.version.rows}>
        {(r) => (
          <View class="gap-1">
            <Hairline />
            <View class="flex-row items-center gap-1">
              <Text class="flex-1 font-semibold">{r().id}</Text>
              <Each of={r().cells}>
                {(c, i) => (
                  <Button
                    accessibilityLabel={cellLabel(props.version.columns[i()].seat, r().id, c().stance)}
                    accessibilityState={{
                      selected: reason()?.seat.seat === props.version.columns[i()].seat && reason()?.row === r().id,
                    }}
                    class="w-16 items-center rounded-(--radius-control) py-1 hover:bg-accent focus-visible:outline-ring"
                    onPress={() =>
                      selected.set({
                        version: props.version.number,
                        row: r().id,
                        seat: props.version.columns[i()].seat,
                      })}
                  >
                    <Text
                      class={{
                        approve: "text-ok-text",
                        veto: "text-fail-text",
                        oppose: "text-fail-text",
                        counterexample: "text-warn-text",
                        pending: "text-ink-3",
                      }[c().stance]}
                    >
                      {glyph[c().stance]}
                    </Text>
                  </Button>
                )}
              </Each>
            </View>
            <View selectable>
              <Text>{r().what}</Text>
            </View>
            <Small class="tabular-nums">
              {`✓ ${r().tally.approve}   ✕ ${r().tally.oppose}   ⊘ ${r().tally.veto}   ? ${r().tally.counterexample}`}
            </Small>
            <If when={r().objectors.length}>
              <Small>{r().objectors.join(" · ")}</Small>
            </If>
            <If when={r().ruled}>{(category) => <Small>{detail.ruled(category())}</Small>}</If>
            <If
              when={props.decision?.version === props.version.number
                ? props.decision.rows.find((o) => o.row === r().id)
                : null}
            >
              {(o) => <Small>{detail.outcome(o().outcome)}</Small>}
            </If>
          </View>
        )}
      </Each>
      <If when={reason()}>
        {(s) => (
          <View class="gap-2 rounded-(--radius-panel) border border-border bg-card p-3">
            <Heading>{cellLabel(s().seat.seat, s().row, s().cell.stance)}</Heading>
            <If when={s().seat.ballot}>
              {(b) => (
                <View class="gap-1">
                  <View selectable>
                    <Text>{b().text || detail.noReason()}</Text>
                  </View>
                  <External label={detail.comment()} url={b().url} />
                </View>
              )}
            </If>
            <If when={s().cell.counterexample}>
              {(t) => (
                <View>
                  <Small>{detail.counterexample()}</Small>
                  <View selectable>
                    <Text>{t()}</Text>
                  </View>
                </View>
              )}
            </If>
            <If when={s().cell.citation}>
              {(t) => (
                <View>
                  <Small>{detail.citation()}</Small>
                  <View selectable>
                    <Text>{t()}</Text>
                  </View>
                </View>
              )}
            </If>
            <If when={s().cell.classification}>
              {(t) => (
                <View>
                  <Small>{detail.classification()}</Small>
                  <View selectable>
                    <Text>{t()}</Text>
                  </View>
                </View>
              )}
            </If>
          </View>
        )}
      </If>
    </View>
  );
}
