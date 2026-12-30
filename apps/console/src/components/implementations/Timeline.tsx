import { Text, View, type JSX } from "nsh";
import { Button, Link } from "nsh/base";
import type { ImplEvent, ImplLink, ImplOutcome, ImplPost } from "meerkat-native";
import { impl, questionHead } from "../../i18n/implementations";
import { program } from "../../i18n/common";
import { agoOf, hm, span } from "../../i18n/time";
import { now } from "../../state/console";
import { openDetail, selectedImplementation } from "../../state/nav";
import { Chip, Small, Heading } from "../ui";

export function Action(props: { label: string; onPress: () => void }) {
  return <Button class="self-start rounded-(--radius-control) hover:bg-accent" onPress={props.onPress}><Text class="text-primary underline">{props.label}</Text></Button>;
}

export function AgendaLink(props: { link: ImplLink; label?: string }) {
  return <Action label={props.label ?? props.link.label} onPress={() => openDetail(props.link.key)} />;
}

export function External(props: { url: string; label: string }) {
  return <Link href={props.url}><Text class="text-primary underline">{props.label}</Text></Link>;
}

function Line(props: { actor: string; title: JSX.Element; post?: ImplPost; children?: JSX.Element }) {
  return <View class="gap-1 py-2">
    <View class="flex-row flex-wrap items-center gap-2">
      {props.title}<Chip role="neutral">{props.actor}</Chip>
      <If when={props.post}>{p => <View class="flex-row items-center gap-2"><Small class="tabular-nums">{p().at === null ? "" : hm(p().at!)}</Small><External url={p().url} label={impl.comment()} /></View>}</If>
    </View>
    <If when={props.post?.text}>{text => <Text class="text-ink-2">{text()}</Text>}</If>
    {props.children}
  </View>;
}

function outcomeLine(outcome: ImplOutcome, question: Extract<ImplEvent, {kind: "question"}>) {
  const actor = program(question.escalation ? "council" : "qa");
  switch (outcome.kind) {
    case "waiting": return <Line actor={actor} title={<Text>{impl.waiting(question.escalation?.agenda.label)}</Text>}><If when={question.post.at !== null}><Small class="tabular-nums">{impl.waited(span(agoOf(question.post.at!, now())))}</Small></If></Line>;
    case "reply": return <Line actor={actor} post={outcome.post} title={outcome.decision ? <AgendaLink link={outcome.decision} label={impl.councilReply(outcome.decision.label)} /> : <Text>{impl.reply()}</Text>} />;
    case "replaced": return <Line actor={actor} post={outcome.post} title={<Action label={impl.replaced(outcome.by)} onPress={() => selectedImplementation.set(outcome.by)} />} />;
  }
  return outcome satisfies never;
}

export function eventLine(e: ImplEvent) {
  switch (e.kind) {
    case "question": return <View accessibilityLabel={questionHead(e)} class="gap-2 rounded-(--radius-panel) border border-border bg-card p-4">
      <Heading>{questionHead(e)}</Heading>
      <Line actor={impl.agent()} title={<Text>{impl.question()}</Text>} post={e.post} />
      <If when={e.escalation}>{esc => <Line actor={program("qa")} post={esc().post} title={<AgendaLink link={esc().agenda} label={impl.escalated(esc().agenda.label)} />} />}</If>
      {outcomeLine(e.outcome, e)}
    </View>;
    case "agent": return <Line actor={impl.agent()} title={<Text>{impl.started(e.first)}</Text>} post={e.post}><Small>{impl.session(e.session, e.host, e.pid)}</Small></Line>;
    case "replaces": return <Line actor={program("council")} title={<Action label={impl.replaces(e.old)} onPress={() => selectedImplementation.set(e.old)} />}><Small class="tabular-nums">{e.at === null ? "" : hm(e.at)}</Small></Line>;
    case "replaced": return <Line actor={program("qa")} post={e.post} title={<Action label={impl.replaced(e.by)} onPress={() => selectedImplementation.set(e.by)} />} />;
    case "invalid": return <View class="gap-1"><Heading>{impl.invalid()}</Heading><Text class="text-warn-text">{e.reason}</Text><External url={e.url} label={impl.comment()} /></View>;
  }
  return e satisfies never;
}
