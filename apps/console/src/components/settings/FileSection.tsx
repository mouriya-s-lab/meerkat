import { computed, Text, View } from "nsh";
import { Link, Toggle, ToggleGroup } from "nsh/base";
import type { SettingsFile, SettingsOutcome } from "meerkat-native";
import { say } from "../../i18n";
import { failure, parts } from "../../i18n/common";
import { modeName, readerName } from "../../i18n/settings";
import { discard, fileView, mode, openFile, setMode, setText, type SettingsMode } from "../../state/settings";
import { Chip, Skeleton, Small, TextButton } from "../ui";
import { Conflict } from "./Conflict";
import { DiffPane } from "./DiffPane";
import { SettingsForm } from "./Form";
import { RawPane } from "./RawPane";
import { Summary } from "./Summary";

const MODES: readonly SettingsMode[] = ["form", "diff", "raw"];

function outcomeText(outcome: SettingsOutcome): string {
  switch (outcome.kind) {
    case "committed": return `${say("已提交", "Committed")} · ${outcome.commit.slice(0, 7)}`;
    case "conflict": return say("冲突", "Conflict");
    case "failed": return `${say("保存失败", "Failed")}: ${failure(outcome.error)}`;
    case "skipped": return say("已跳过", "Skipped");
  }
  return outcome satisfies never;
}

function Outcome(props: { path: string; outcome: SettingsOutcome }) {
  const url = () => props.outcome.kind === "committed" ? props.outcome.url : null;
  return <View testID={`outcome-${props.path}`} class="flex-row flex-wrap items-center gap-2">
    <Small class={props.outcome.kind === "failed" || props.outcome.kind === "conflict" ? "text-fail-text" : "text-ink-2"}>{outcomeText(props.outcome)}</Small>
    <If when={url()}>{href => <Link href={href()} openWith="system"><Text class="text-primary underline">{say("查看提交", "Open commit")}</Text></Link>}</If>
  </View>;
}

function FileEditor(props: { file: SettingsFile }) {
  const active = computed(() => {
    const chosen = mode(props.file.path);
    return chosen === "form" && (!props.file.present || !props.file.structured) ? "raw" : chosen;
  });
  const failed = () => props.file.base.kind === "failed" ? props.file.base.error : null;
  return <View class="gap-2">
    <View class="flex-row flex-wrap items-center gap-2">
      <Text class="font-mono text-(length:--text-heading) font-semibold text-foreground">{props.file.path}</Text>
      <If when={props.file.dirty}><Text class="text-run-text" accessibilityLabel={say("有更改", "Modified")}>●</Text></If>
      <Each of={props.file.readers}>{r => <Chip role="neutral">{readerName(r())}</Chip>}</Each>
    </View>
    <View class="flex-row flex-wrap items-center gap-2">
      <ToggleGroup testID={`settings-mode-${props.file.path}`} axis="horizontal" class="flex-row rounded-(--radius-control) border border-border bg-secondary p-0.5">
        <Each of={MODES}>{m => <Toggle testID={`settings-mode-${props.file.path}-${m()}`} pressed={active() === m()}
          disabled={m() === "form" && (!props.file.structured || !props.file.present)}
          onChange={() => setMode(props.file.path, m())} class="rounded-(--radius-chip) px-2 py-1 aria-pressed:bg-background disabled:opacity-45">
          <Text class="text-(length:--text-small) text-ink-2">{modeName(m())}</Text>
        </Toggle>}</Each>
      </ToggleGroup>
      <If when={props.file.dirty}><TextButton testID={`settings-discard-${props.file.path}`} label={say("舍弃更改", "Discard")} onPress={() => discard(props.file.path)} /></If>
    </View>
    <If when={props.file.conflict}>{c => <Conflict path={props.file.path} conflict={c()} />}</If>
    <If when={props.file.outcome}>{o => <Outcome path={props.file.path} outcome={o()} />}</If>
    <Summary testID={`settings-file-issues-${props.file.path}`} issues={props.file.issues} />
    <If when={props.file.base.kind === "loading"}><Skeleton rows={2} /></If>
    <If when={failed()}>{err => <View class="items-start gap-1"><Small class="text-fail-text">{failure(err())}</Small>
      <TextButton label={parts.retry()} onPress={() => void openFile(props.file.path)} /></View>}</If>
    <If when={props.file.base.kind === "absent"}><View class="items-start gap-1">
      <Small>{say("分支上没有此文件；保存时会创建。", "Not on the branch; saving creates it.")}</Small>
      <If when={props.file.template !== null && !props.file.dirty}><TextButton testID={`settings-create-${props.file.path}`} label={say("从模板创建", "Create from template")}
        onPress={() => { if (props.file.template !== null) setText(props.file.path, props.file.template); }} /></If>
    </View></If>
    <If when={props.file.base.kind === "ready" || props.file.base.kind === "absent"}>
      <If when={active() === "form"}><SettingsForm file={props.file} /></If>
      <If when={active() === "diff"}><DiffPane file={props.file} /></If>
      <If when={active() === "raw"}><RawPane file={props.file} /></If>
    </If>
  </View>;
}

export function FileSection(props: { path: string }) {
  const file = computed(() => fileView(props.path));
  return <View testID={`settings-file-${props.path}`} class="gap-2">
    <If when={file()} else={<Skeleton rows={2} />}>{f => <FileEditor file={f()} />}</If>
  </View>;
}
