import { computed, signal } from "nsh";
import { SettingsEditor, type SettingsCategoryId, type SettingsEdit, type SettingsEditError, type SettingsFile, type SettingsView } from "meerkat-native";
import { bump, fetchSource, meerkat, revision } from "./console";

export type SettingsMode = "form" | "diff" | "raw";
export const editor = new SettingsEditor();
export const category = signal<SettingsCategoryId>("console");
export const selectedOther = signal<string | null>(null);
export const editNotice = signal<SettingsEditError | null>(null);
const modes = signal<ReadonlyMap<string, SettingsMode>>(new Map());
const opening = new Map<string, Promise<void>>();
let checkTimer: number | undefined;

export const settingsView = computed<SettingsView | null>(() => {
  revision();
  return editor.view(meerkat);
});

export function mode(path: string): SettingsMode {
  const chosen = modes().get(path);
  if (chosen) return chosen;
  const structured = settingsView()?.categories.some(c => c.id !== "other" && c.files.some(f => f.path === path && f.present));
  return structured ? "form" : "raw";
}

export function setMode(path: string, next: SettingsMode): void {
  modes.update(previous => new Map(previous).set(path, next));
}

export function fileView(path: string): SettingsFile | null {
  revision();
  const file = editor.file(meerkat, path);
  if (file?.base.kind === "loading" && !opening.has(path)) void openFile(path);
  return file;
}

export function openFile(path: string): Promise<void> {
  const current = opening.get(path);
  if (current) return current;
  const pending = editor.open(meerkat, path).finally(() => {
    opening.delete(path);
    bump();
  });
  opening.set(path, pending);
  return pending;
}

async function publish(pending: Promise<unknown>): Promise<void> {
  bump();
  try {
    await pending;
  } finally {
    bump();
  }
}

function scheduleCheck(): void {
  clearTimeout(checkTimer);
  checkTimer = setTimeout(() => {
    checkTimer = undefined;
    void publish(editor.check(meerkat));
  }, 600);
}

function edited(error: SettingsEditError | null): void {
  editNotice.set(error);
  bump();
  scheduleCheck();
}

export function edit(path: string, e: SettingsEdit): void {
  edited(editor.edit(path, e));
}

export function setText(path: string, text: string): void {
  edited(editor.setText(path, text));
}

export function discard(path: string): void {
  editor.discard(path);
  bump();
  scheduleCheck();
}

export function keepDraft(path: string): void {
  editor.keepDraft(path);
  bump();
}

export function save(): Promise<void> {
  return publish(editor.save(meerkat));
}

export function reload(path: string): Promise<void> {
  return publish(editor.reload(meerkat, path));
}

export async function recheck(): Promise<void> {
  await fetchSource("listing");
  await publish(editor.recheck(meerkat));
  await publish(editor.behind(meerkat));
}

export function pull(): Promise<void> {
  return publish(editor.pull(meerkat));
}
