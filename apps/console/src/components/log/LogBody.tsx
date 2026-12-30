import { computed, type JSX, signal, Text, View } from "nsh";
import { Button } from "nsh/base";
import { Icon, type IconName, type LogBodyView, type LogMetaView, type SessionDigestView, type Tone } from "meerkat-native";
import { logText } from "../../i18n/log";
import { clock, took } from "../../i18n/time";
import { Hairline, roleFill, roleInk, roleText } from "../ui";
import { firstLine, lines, type Line } from "./lines";

function time(at: number | null): string {
  return at === null ? "" : clock(at);
}

function inlineJson(text: string): string {
  return text.replace(/\n\s*/g, "");
}

function lineCount(text: string): number {
  if (!text) return 0;
  return text.split("\n").length - Number(text.endsWith("\n"));
}

function Payload(props: { text: string; mono?: boolean; failed?: boolean }) {
  return <Text class={`select-text ${props.mono ? "font-mono" : ""} ${props.failed ? "text-fail-text" : "text-ink-2"}`}>{props.text}</Text>;
}

type Summary = {
  icon: IconName;
  title: string;
  preview?: string;
  note?: string;
  tone?: Tone;
  mono?: boolean;
  chips?: string[];
  more?: () => JSX.Element;
};

function message(title: string, body: LogBodyView, count: boolean): Summary {
  const json = body.kind === "json";
  return {
    icon: "message", title, preview: json ? inlineJson(body.text) : firstLine(body.text),
    note: count ? logText.lines(lineCount(body.text)) : undefined,
    more: () => <Payload text={body.text} mono={json} />,
  };
}

function chips(meta: LogMetaView): string[] {
  return [meta.kind, meta.seat, meta.reference, meta.prewarm, meta.model,
    meta.round === null ? null : logText.round(meta.round), meta.version === null ? null : `v${meta.version}`,
  ].filter((label): label is string => label !== null);
}

function summary(line: Line): Summary {
  if (line.kind === "retries") {
    return {
      icon: "retry", tone: "warn", title: logText.retries(line.attempts.length), preview: line.error,
      note: `${time(line.at)} – ${time(line.end)}`,
      more: () => (
        <Each of={line.attempts}>
          {(attempt) => <View class="flex-row gap-2"><Payload text={logText.attempt(attempt().attempt, line.error)} /><Payload text={logText.retryStatus(attempt().status)} /></View>}
        </Each>
      ),
    };
  }
  const item = line.item;
  switch (item.kind) {
    case "opening": return message(logText.opening(), item.body, true);
    case "runnerPrompt": return message(logText.runnerPrompt(), item.body, true);
    case "assistantText": return message(logText.assistant(), { kind: "text", text: item.text }, false);
    case "continuation": return { ...message(logText.continuation(), item.body, false), icon: "retry", tone: "warn" };
    case "toolCall": {
      const result = item.result;
      return {
        icon: "tool", title: item.name, preview: inlineJson(item.args), mono: true, tone: result?.isError ? "fail" : undefined,
        note: line.at !== null && result?.at != null ? took(result.at - line.at) : logText.noResult(),
        more: () => (
          <View class="gap-1">
            <Payload text={logText.args()} /><Payload text={item.args} mono />
            <If when={result}>{(r) => <View class="gap-1"><Payload text={logText.result(r().isError)} failed={r().isError} /><Payload text={r().body.text} mono failed={r().isError} /></View>}</If>
          </View>
        ),
      };
    }
    case "folded": return { icon: "file", title: logText.folded(item.name, item.count) };
    case "llmError": return { icon: "alert", tone: "fail", title: firstLine(item.error), preview: logText.notRetried(), mono: true, more: () => <Payload text={item.error} mono failed /> };
    case "meta": return { icon: "sessions", title: "meerkat-meta", chips: chips(item.meta) };
  }
  return item satisfies never;
}

function LogRow(props: { line: Line }) {
  const open = signal(false);
  const row = computed(() => summary(props.line));
  const tint = () => row().tone;
  const header = () => (
    <View class="min-h-(--row-log) flex-row items-center gap-2 px-2">
      <Text class="select-text font-mono tabular-nums text-ink-3">{time(props.line.at)}</Text>
      <Icon name={row().icon} color={roleInk(tint() ?? "neutral")} />
      <Text class={`select-text line-clamp-1 font-medium ${row().mono ? "font-mono" : ""} ${tint() ? roleText(tint()!) : "text-foreground"}`}>{row().title}</Text>
      <If when={row().chips} else={<Text class="select-text min-w-0 flex-1 line-clamp-1 font-mono text-ink-2">{row().preview ?? ""}</Text>}>
        {(labels) => <View class="min-w-0 flex-1 flex-row flex-wrap gap-1"><Each of={labels()}>{(label) => <Text class="select-text rounded-(--radius-chip) bg-secondary px-1 text-ink-2">{label()}</Text>}</Each></View>}
      </If>
      <If when={row().note}>{(note) => <Text class="select-text tabular-nums text-ink-3">{note()}</Text>}</If>
    </View>
  );
  return (
    <View class={tint() ? roleFill(tint()!) : ""}>
      <If when={!!row().more} else={header()}>
        <Button accessibilityLabel={row().title} accessibilityState={{ expanded: open() }} class="hover:bg-accent focus-visible:outline-ring" onPress={() => open.update((v) => !v)}>{header()}</Button>
      </If>
      <If when={open() && !!row().more}><View class="gap-1 px-4 pb-2">{row().more?.()}</View></If>
      <Hairline />
    </View>
  );
}

export function LogBody(props: { log: SessionDigestView; onlyErrors?: boolean }) {
  const shown = computed(() => lines(props.log.entries, props.onlyErrors ?? false));
  return (
    <View class="pb-4">
      <If when={props.log.truncated}>{(cut) => <Text class="select-text text-warn-text tabular-nums">{logText.truncated(cut().total, cut().skipped)}</Text>}</If>
      <If when={props.log.unreadable > 0}><Text class="select-text text-ink-3 tabular-nums">{logText.unreadable(props.log.unreadable)}</Text></If>
      <If when={shown().length > 0} else={<Text class="select-text text-ink-3">{logText.empty()}</Text>}>
        <Each of={shown()} key={(line) => line.index}>{(line) => <LogRow line={line()} />}</Each>
      </If>
    </View>
  );
}
