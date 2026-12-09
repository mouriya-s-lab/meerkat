import { Scroll, Text, View } from "nsh";
import { Button, Input } from "nsh/base";
import { Icon, type SessionsRow, type SessionsView, type SessionStateId } from "meerkat-native";
import { telemetry } from "../../i18n/auth";
import { program, sessionKind, sessionState } from "../../i18n/common";
import { sessions as t } from "../../i18n/sessions";
import { clock, took } from "../../i18n/time";
import { fetchSource, sourceState } from "../../state/console";
import { openSession, sessionFilter, type OpenSession } from "../../state/nav";
import { Histogram } from "../Histogram";
import { CacheHit, Empty, Small, SourceBar } from "../ui";

export function Toggle(props: { id: string; label: string; active: boolean; press: () => void }) {
  return <Button testID={props.id} selected={props.active} accessibilityLabel={props.label} onPress={props.press}
    class="min-h-(--control) justify-center rounded-(--radius-control) border border-border px-2 hover:bg-accent selected:bg-nav-selected focus-visible:outline-2 focus-visible:outline-ring">
    <Text class="text-(length:--text-small) tabular-nums">{props.label}</Text>
  </Button>;
}

function next<T>(options: T[], current: T | null): T | null {
  return options[current === null ? 0 : options.indexOf(current) + 1] ?? null;
}

export function selected(row: OpenSession): boolean {
  return openSession()?.program === row.program && openSession()?.id === row.id;
}

export function select(row: OpenSession): void {
  openSession.set({ program: row.program, id: row.id });
}

export function title(row: SessionsRow): string { return `${sessionKind(row.kind)} · ${row.subject}`; }

function glyph(state: SessionStateId) {
  switch (state) {
    case "running": return <Icon name="clock" color="run" />;
    case "done": return <Icon name="check" color="ok" />;
    case "failed": return <Icon name="cross" color="fail" />;
  }
  return state satisfies never;
}

function Row(props: { row: SessionsRow }) {
  const r = () => props.row;
  return <Button testID={`session-${r().program}-${r().id}`} selected={selected(r())} accessibilityLabel={title(r())}
    class="min-h-(--row) flex-row items-center gap-2 border-b border-border px-3 py-1 hover:bg-accent selected:bg-nav-selected focus-visible:outline-2 focus-visible:outline-ring"
    onPress={() => select(r())}>
    {glyph(r().state)}<Small class="w-16 tabular-nums">{r().startedMs === null ? "" : clock(r().startedMs!)}</Small>
    <View class="min-w-0 flex-1"><View class="flex-row items-center gap-2"><Small>{sessionKind(r().kind)}</Small><Text class="min-w-0 flex-1 line-clamp-1">{r().subject}</Text></View>
      <If when={r().error}>{e => <Text class="line-clamp-1 text-(length:--text-small) text-fail-text">{e()}</Text>}</If></View>
    <Small class="w-24 line-clamp-1">{r().model.split("/").pop() ?? ""}</Small>
    <Small class="w-14 text-right tabular-nums">{r().durationMs === null ? "" : took(r().durationMs!)}</Small>
    <View class="w-16 items-end"><CacheHit testID={`cache-hit-${r().program}-${r().id}`} usage={r().usage} /></View>
  </Button>;
}

const states = [null, "running", "failed", "done"] as const;

export function SessionTable(props: { view: SessionsView; query: string; search: (q: string) => void }) {
  return <View class="min-h-0 flex-1 bg-background"><View class="flex-row flex-wrap items-center gap-1 px-3 py-2">
    <Each of={states}>{s => <Toggle id={`sessions-state-${s() ?? "all"}`} active={sessionFilter().state === s()}
      label={`${s() ? sessionState(s()!) : t.all()} ${props.view.counts[s() ?? "all"]}`}
      press={() => sessionFilter.update(f => ({ ...f, state: s() }))} />}</Each>
    <Toggle id="sessions-program" label={`${t.program()}: ${sessionFilter().program ? program(sessionFilter().program!) : t.all()}`}
      active={sessionFilter().program !== null} press={() => sessionFilter.update(f => ({ ...f, program: next(props.view.programs, f.program) }))} />
    <Toggle id="sessions-kind" label={`${t.kind()}: ${sessionFilter().kind ? sessionKind(sessionFilter().kind!) : t.all()}`}
      active={sessionFilter().kind !== null} press={() => sessionFilter.update(f => ({ ...f, kind: next(props.view.kinds, f.kind) }))} />
    <Input testID="sessions-search" placeholder={t.search()} class="h-(--control) min-w-32 flex-1 rounded-(--radius-control) border border-input px-2" value={props.query} onChange={e => props.search(e.value)} />
  </View><View class="border-y border-border px-3 py-2"><Histogram data={props.view.histogram} height={44} /></View>
    <SourceBar state={sourceState("councilSessions")} rows={0} onRetry={() => void fetchSource("councilSessions")} />
    <SourceBar state={sourceState("guardiansSessions")} rows={0} onRetry={() => void fetchSource("guardiansSessions")} />
    <View class="min-h-(--row) flex-row items-center gap-2 bg-secondary px-3"><View class="w-4" /><Small class="w-16">{t.started()}</Small><Small class="flex-1">{t.session()}</Small><Small class="w-24">{t.model()}</Small><Small class="w-14 text-right">{t.duration()}</Small><Small class="w-16 text-right">{telemetry.cacheHit()}</Small></View>
    <Scroll class="flex-1"><If when={!props.view.rows.length}><Empty>{t.empty()}</Empty></If>
      <Each of={props.view.rows} key={r => `${r.program}:${r.id}`}>{r => <Row row={r()} />}</Each>
    </Scroll></View>;
}
