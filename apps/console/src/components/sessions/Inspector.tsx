import { computed, Scroll, signal, Text, View } from "nsh";
import { Log, type SessionFacts } from "meerkat-native";
import { cacheDetail, cacheHit, telemetry } from "../../i18n/auth";
import { program, sessionKind, sessionState, shell } from "../../i18n/common";
import { sessions as t } from "../../i18n/sessions";
import { seconds, took } from "../../i18n/time";
import { meerkat, revision } from "../../state/console";
import { openDetail, openImplementation, openSession, type OpenSession } from "../../state/nav";
import { SessionLog } from "../log/SessionLog";
import { RawLog } from "../log/RawLog";
import { Empty, Hairline, Heading, Small, TextButton, Title } from "../ui";
import { title, Toggle } from "./Table";

function Fact(props: { label: string; value: string }) {
  return <View class="flex-row items-start gap-2"><Small class="w-20">{props.label}</Small><Text class="select-text min-w-0 flex-1 font-mono text-(length:--text-small) tabular-nums">{props.value}</Text></View>;
}

function Facts(props: { facts: SessionFacts }) {
  const f = () => props.facts, r = () => f().row;
  const usage = computed(() => { revision(); return r().usage ?? Log.view(meerkat, r().program, r().id).log?.usage ?? null; });
  return <View class="gap-2"><Small>{`${sessionState(r().state)} · ${program(r().program)} · ${sessionKind(r().kind)}`}</Small>
    <Title>{title(r())}</Title>
    <If when={f().issue}>{issue => <TextButton label={issue()} onPress={() => (f().agenda ? openDetail : openImplementation)(issue())} />}</If>
    <Fact label={t.model()} value={r().model} /><Fact label={t.duration()} value={r().durationMs === null ? "" : took(r().durationMs!)} />
    <Fact label={t.started()} value={seconds(f().started)} /><Fact label={t.ended()} value={f().ended ? seconds(f().ended!) : ""} />
    <If when={f().parent}>{p => <Fact label={t.fork()} value={p()} />}</If><Fact label={t.session()} value={r().id} />
    <If when={usage()}>{u => <Fact label={telemetry.cacheHit()} value={`${cacheHit(u())} · ${cacheDetail(u())}`} />}</If>
    <If when={r().state === "failed"}><View class="gap-1 rounded-(--radius-control) bg-fail-subtle p-2"><Text class="select-text text-fail-text">{r().error ?? ""}</Text><Small>{f().errorNote || t.sessionEnded()}</Small></View></If>
  </View>;
}

function SessionDigest(props: { session: OpenSession }) {
  const raw = signal(false), abnormal = signal(false);
  const record = computed(() => { revision(); return Log.view(meerkat, props.session.program, props.session.id); });
  const showRaw = computed(() => raw() && !record().state.error ? record().raw : null);
  const counts = computed(() => {
    const { log, raw } = record();
    return log && raw ? t.counts(log.entries.length, raw.totalLines) : null;
  });
  return <View class="gap-2"><Heading>{t.sessionDigest()}</Heading><If when={counts()}>{count => <Small class="tabular-nums">{count()}</Small>}</If><View class="flex-row flex-wrap gap-1">
    <Toggle id="session-abnormal" active={abnormal()} label={t.abnormal()} press={() => abnormal.update(v => !v)} />
    <Toggle id="session-compact" active={!raw()} label={t.compact()} press={() => raw.set(false)} />
    <Toggle id="session-raw" active={raw()} label={t.json()} press={() => raw.set(true)} />
  </View><View class={showRaw() ? "hidden" : "gap-2"}><SessionLog session={props.session} onlyErrors={abnormal()} /></View>
    <If when={showRaw()}>{v => <RawLog raw={v()} />}</If></View>;
}

export function Inspector(props: { facts: SessionFacts | null; narrow: boolean }) {
  return <Scroll class="flex-1 bg-background"><If when={openSession()} else={<Empty>{t.select()}</Empty>}>{key => <View testID={`session-inspector-${key().id}`} class="gap-3 p-3">
    <If when={props.narrow}><TextButton label={shell.back()} onPress={() => openSession.set(null)} /></If>
    <If when={props.facts} else={<View class="gap-2"><Small>{program(key().program)}</Small><Title>{key().id}</Title><Small>{t.missing()}</Small></View>}>{f => <Facts facts={f()} />}</If>
    <Hairline /><SessionDigest session={key()} />
  </View>}</If></Scroll>;
}
