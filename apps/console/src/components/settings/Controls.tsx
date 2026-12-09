import { Icon, type SettingsControl, type SettingsScalar } from "meerkat-native";
import { signal, Text, View } from "nsh";
import { Button, Checkbox, Collapsible, ColorArea, ColorPicker, ColorSlider, ColorSwatch, Editor, Input, NumberInput, Popover, Select, Switch } from "nsh/base";
import { fieldLabel, ST } from "../../i18n/settings";
import { edit, setMode } from "../../state/settings";
import { Small, TextButton } from "../ui";
import { Cards } from "./Cards";
import { FieldRows } from "./Form";
import { Swatches } from "./Swatches";
import { Table } from "./Table";

const inputClass = "min-w-24 max-w-full h-(--control) rounded-(--radius-control) border border-input bg-background px-2 text-foreground focus-visible:outline-ring";

type ListProps = { id: string; values: string[]; change: (values: string[]) => void };

function Chips(props: ListProps) {
  const entry = signal("");
  function add(text: string) {
    if (!text.trim()) return;
    props.change([...props.values, text.trim()]);
    entry.set("");
  }
  return <View class="min-w-0 max-w-full items-end gap-1">
    <View class="flex-row flex-wrap justify-end gap-1">
      <Each of={props.values} key="index">{(value, index) => <View class="flex-row items-center gap-1 rounded-(--radius-chip) bg-secondary pl-2 pr-1">
        <Text class="font-mono text-(length:--text-mono)">{value()}</Text>
        <Button class="size-5 items-center justify-center rounded hover:bg-accent" accessibilityLabel={`${ST.remove()} ${value()}`}
          onPress={() => props.change(props.values.filter((_, i) => i !== index()))}><Icon name="cross" size={12} color="ink-2" /></Button>
      </View>}</Each>
    </View>
    <View class="flex-row items-center gap-2">
      <Input testID={props.id} class={inputClass} accessibilityLabel={ST.addChip()} placeholder={ST.addChip()} value={entry()}
        onChange={({ value }) => entry.set(value)} onSubmit={({ text }) => add(text)} />
      <TextButton label={ST.addItem()} disabled={!entry().trim()} onPress={() => add(entry())} />
    </View>
  </View>;
}

function Flags(props: ListProps & { options: string[] }) {
  return <View testID={props.id} class="flex-row flex-wrap justify-end gap-2"><Each of={props.options}>{option =>
    <Checkbox testID={`${props.id}-${option()}`} accessibilityLabel={fieldLabel(option())} checked={props.values.includes(option())}
      class="min-h-(--control) flex-row items-center gap-1" indicatorClass="size-4 items-center justify-center rounded border border-input checked:border-primary checked:bg-primary"
      indicator={<If when={props.values.includes(option())}><Icon name="check" color="primary-foreground" size={12} /></If>}
      onChange={({ checked }) => props.change(props.options.filter(o => o === option() ? checked : props.values.includes(o)))}>
      <Text class="text-(length:--text-small)">{fieldLabel(option())}</Text>
    </Checkbox>
  }</Each></View>;
}

function Color(props: { id: string; label: string; value: string | null; change: (value: string) => void }) {
  const open = signal(false);
  return <Popover open={open()} onOpenChange={e => open.set(e.open)} align="end" placement="bottom"
    popupClass="rounded-(--radius-panel) border border-border bg-popover p-3"
    trigger={<ColorSwatch testID={props.id} accessibilityLabel={props.label} class="h-(--control) w-12 rounded-(--radius-control) border border-input"
      color={props.value} onPress={() => open.set(true)} />}>
    <ColorPicker value={props.value} format="hex" class="w-44 gap-2" onChange={({ formatted }) => props.change(formatted.slice(0, 7).toLowerCase())}>
      <ColorArea accessibilityLabel={props.label} class="h-28" panelClass="rounded" thumbClass="size-3 rounded-full border-2 border-white" fillThumb />
      <ColorSlider accessibilityLabel={props.label} channel="hue" colorSpace="hsb" class="h-5 justify-center px-1" trackClass="h-3 rounded-full"
        thumbClass="size-4 rounded-full border-2 border-white" fillThumb />
      <Text class="font-mono text-(length:--text-mono)">{props.value ?? ST.notSet()}</Text>
    </ColorPicker>
  </Popover>;
}

function Multiline(props: { id: string; label: string; value: string | null; language: string; change: (value: string) => void }) {
  const open = signal(false);
  return <Collapsible open={open()} class="gap-2"
    content={<Editor testID={props.id} class="h-48 w-full rounded-(--radius-control) border border-input" accessibilityLabel={props.label}
      value={props.value ?? ""} language={props.language} softWrap onChange={({ value }) => props.change(value)} />}>
    <View class="items-end"><TextButton label={open() ? ST.collapse() : ST.openPrompt()} onPress={() => open.update(value => !value)} /></View>
  </Collapsible>;
}

function KeyInput(props: { id: string; value: string; rename: (to: string) => void }) {
  const draft = signal<string | null>(null);
  function commit() {
    const to = draft();
    draft.set(null);
    if (to !== null && to !== props.value) props.rename(to);
  }
  return <Input testID={props.id} class={`${inputClass} font-mono`} accessibilityLabel={ST.key()} autoCapitalize="none" autoCorrect={false}
    value={draft() ?? props.value} onChange={({ value }) => draft.set(value)} onSubmit={commit} onBlur={commit} />;
}

export function Control(props: { filePath: string; path: string; label: string; control: SettingsControl }) {
  const id = `field-${props.path}`;
  const set = (value: SettingsScalar) => edit(props.filePath, { kind: "set", path: props.path, value });
  const text = (value: string) => set({ kind: "text", value });
  const list = (values: string[]) => edit(props.filePath, { kind: "setList", path: props.path, values });
  switch (props.control.kind) {
    case "toggle":
      return <Switch testID={id} checked={props.control.value ?? false} accessibilityLabel={props.label}
        trackClass="w-9 rounded-full bg-ink-3 p-0.5 checked:bg-primary" thumbClass="size-4 rounded-full bg-background checked:translate-x-4"
        onChange={({ checked }) => set({ kind: "bool", value: checked })} />;
    case "number":
      return <NumberInput testID={id} value={props.control.value} min={props.control.min} max={props.control.max} step={props.control.step}
        placeholder={ST.notSet()} accessibilityLabel={props.label} class="h-(--control) w-28 flex-row items-center rounded-(--radius-control) border border-input"
        inputClass="min-w-0 flex-1 text-center tabular-nums" decrementButtonClass="w-6 items-center" incrementButtonClass="w-6 items-center"
        decrementButton={<Icon name="minus" size={12} color="ink-2" />} incrementButton={<Icon name="plus" size={12} color="ink-2" />}
        onChange={({ value }) => { if (value !== null && props.control.kind === "number") set({ kind: "number", value: props.control.integer ? Math.round(value) : value }); }} />;
    case "text":
      return <Input testID={id} class={`${inputClass} ${props.control.mono ? "font-mono" : ""}`} accessibilityLabel={props.label}
        value={props.control.value ?? ""} onChange={e => text(e.value)} />;
    case "multiline":
      return <Multiline id={id} label={props.label} value={props.control.value} language={props.control.language} change={text} />;
    case "select":
      return <Select testID={id} accessibilityLabel={props.label} value={props.control.value} placeholder={ST.notSet()}
        items={props.control.options.map(value => ({ value, title: fieldLabel(value) }))} onChange={({ value }) => { if (value !== null) text(value); }}
        trigger={<View class="min-w-24 h-(--control) flex-row items-center justify-between gap-2 rounded-(--radius-control) border border-input px-2">
          <Text>{props.control.value === null ? ST.notSet() : fieldLabel(props.control.value)}</Text><Icon name="chevronDown" size={12} color="ink-2" />
        </View>} popupClass="rounded-(--radius-control) border border-border bg-popover p-1" itemClass="rounded px-2 py-1 focus:bg-accent" />;
    case "chips":
      return <Chips id={id} values={props.control.values} change={list} />;
    case "flags":
      return <Flags id={id} values={props.control.selected} options={props.control.options} change={list} />;
    case "color":
      return <Color id={id} label={props.label} value={props.control.value} change={text} />;
    case "swatches":
      return <Swatches filePath={props.filePath} rows={props.control.rows} />;
    case "group":
      return <View class="ml-3 border-l border-border"><FieldRows filePath={props.filePath} fields={props.control.fields} /></View>;
    case "table":
      return <Table filePath={props.filePath} path={props.path} rows={props.control.rows} columns={props.control.columns} />;
    case "cards":
      return <Cards filePath={props.filePath} path={props.path} items={props.control.items} collapsible={props.control.collapsible} />;
    case "key":
      return <KeyInput id={`${id}-key`} value={props.control.value} rename={to => edit(props.filePath, { kind: "rename", path: props.path, to })} />;
    case "unsupported":
      return <View class="items-start gap-2 rounded-(--radius-control) bg-sunken p-2"><Small>{ST.unsupported()}</Small>
        <View selectable><Text class="font-mono text-(length:--text-mono)">{props.control.yaml}</Text></View>
        <TextButton label={ST.editInRaw()} onPress={() => setMode(props.filePath, "raw")} />
      </View>;
  }
  return props.control satisfies never;
}
