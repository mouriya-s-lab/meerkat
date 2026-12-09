import type { SettingsField, SettingsFile, SettingsForm as FormModel } from "meerkat-native";
import { Text, View } from "nsh";
import { fieldLabel, sectionTitle, ST } from "../../i18n/settings";
import { setMode } from "../../state/settings";
import { Hairline, Heading, Panel, Small, TextButton } from "../ui";
import { Control } from "./Controls";
import { InlineIssues } from "./Issues";

const stacked: Partial<Record<SettingsField["control"]["kind"], true>> = {
  group: true, table: true, cards: true, swatches: true, unsupported: true, multiline: true,
};

export function FieldRow(props: { filePath: string; field: SettingsField; cell?: boolean }) {
  return <View class={props.cell ? "min-w-0 flex-1 gap-1" : "gap-1 px-3 py-2"}>
    <View class={stacked[props.field.control.kind] || props.cell ? "gap-2" : "flex-row items-center justify-between gap-3"}>
      <If when={!props.cell || !props.field.present}>
        <View class="min-w-0 flex-1">
          <If when={!props.cell}><Text class={props.field.present ? "text-foreground" : "text-ink-3"}>{fieldLabel(props.field.label)}</Text></If>
          <If when={!props.field.present}><Small>{ST.notSet()}</Small></If>
        </View>
      </If>
      <Each of={[props.field.control]} key={c => c.kind}>{c =>
        <Control filePath={props.filePath} path={props.field.path} label={fieldLabel(props.field.label)} control={c()} />
      }</Each>
    </View>
    <InlineIssues field={props.field} />
  </View>;
}

export function FieldRows(props: { filePath: string; fields: SettingsField[] }) {
  return <Each of={props.fields} key={f => f.path}>{(f, index) => <View>
    <If when={index() > 0}><Hairline /></If>
    <FieldRow filePath={props.filePath} field={f()} />
  </View>}</Each>;
}

function FormBody(props: { path: string; form: FormModel }) {
  switch (props.form.kind) {
    case "invalid":
      return <View class="items-start gap-2 rounded-(--radius-panel) bg-fail-subtle p-3">
        <Text class="text-fail-text">{ST.invalidForm(props.form.message)}</Text>
        <TextButton label={ST.editInRaw()} onPress={() => setMode(props.path, "raw")} />
      </View>;
    case "ready":
      return <View class="gap-4"><Each of={props.form.sections} key={s => s.id}>{s => <View class="gap-2">
        <Heading>{sectionTitle(s().id)}</Heading>
        <Panel><FieldRows filePath={props.path} fields={s().fields} /></Panel>
      </View>}</Each></View>;
  }
  return props.form satisfies never;
}

export function SettingsForm(props: { file: SettingsFile }) {
  return <Each of={props.file.form ? [props.file.form] : []} key={f => f.kind}>{f => <FormBody path={props.file.path} form={f()} />}</Each>;
}
