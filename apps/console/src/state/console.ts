import { batch, computed, setColorScheme, setTheme, signal } from "nsh";
import { Console, type ConfigErrorView, type ConsoleSettings, Env, type ProgramId, type QueueActionView, type RewarmView, Shell, type SourceId } from "meerkat-native";

import type { OpenSession } from "./nav";

export const meerkat = new Console(Env.target());

export const revision = signal(0);

export type Phase = { kind: "loading" } | { kind: "ready"; settings: ConsoleSettings } | { kind: "failed"; error: ConfigErrorView };

export const phase = signal<Phase>({ kind: "loading" });

export const now = signal(Date.now());

const DIRECT: readonly SourceId[] = [
  "project",
  "rate",
  "councilHealth",
  "councilSessions",
  "councilConfig",
  "queue",
  "guardiansHealth",
  "guardiansSessions",
  "guardiansConfig",
  "bases",
  "listing",
  "councilAuth",
  "guardiansAuth",
];

export function bump(): void {
  revision.update((n) => n + 1);
}

export const settings = computed(() => {
  const current = phase();
  return current.kind === "ready" ? current.settings : null;
});

export const shellView = computed(() => {
  revision();
  return Shell.view(meerkat, now());
});

export const paletteData = computed(() => {
  revision();
  return Shell.palette(meerkat);
});

export function sourceState(source: SourceId) {
  revision();
  return meerkat.source(source);
}

export const lastRefresh = computed(() => {
  revision();
  return meerkat.lastRefresh;
});

export async function fetchSource(source: SourceId): Promise<void> {
  const pending = meerkat.fetch(source);
  bump();
  await pending;
  bump();
  if (source === "project") await fetchSource("implementations");
}

export async function rewarm(base: string): Promise<RewarmView> {
  const outcome = await meerkat.rewarm(base);
  await fetchSource("bases");
  return outcome;
}

export type QueueNotice = { kind: "sending" } | { kind: "settled"; outcome: QueueActionView };

export const rebuildNotice = signal<QueueNotice | null>(null);

export async function rebuildQueue(): Promise<QueueActionView> {
  rebuildNotice.set({ kind: "sending" });
  const outcome = await meerkat.rebuildQueue();
  rebuildNotice.set({ kind: "settled", outcome });
  if (outcome.kind === "accepted") await fetchSource("queue");
  return outcome;
}

export const retryNotices = signal<ReadonlyMap<string, QueueNotice>>(new Map());

export async function retryPanel(issue: string): Promise<QueueActionView> {
  retryNotices.update(previous => new Map(previous).set(issue, { kind: "sending" }));
  const outcome = await meerkat.retryPanel(issue);
  retryNotices.update(previous => new Map(previous).set(issue, { kind: "settled", outcome }));
  if (outcome.kind === "accepted") await fetchSource("queue");
  return outcome;
}

export async function refreshAuth(programs: readonly ProgramId[]): Promise<void> {
  await Promise.all(programs.map(p => fetchSource(p === "council" ? "councilAuth" : "guardiansAuth")));
}

export function refresh(): void {
  batch(() => {
    meerkat.markRefresh();
    bump();
  });
  for (const source of DIRECT) void fetchSource(source);
}

let ticking = false;
let polling = false;

export async function start(): Promise<void> {
  const error = await meerkat.load();
  if (error) {
    phase.set({ kind: "failed", error });
    return;
  }
  const loaded = meerkat.settings;
  if (!loaded) return;
  setTheme({ cssVars: loaded.cssVars });
  setColorScheme(loaded.appearance);
  phase.set({ kind: "ready", settings: loaded });
  refresh();
  if (!ticking) {
    ticking = true;
    setInterval(() => now.set(Date.now()), 1000);
  }
  if (!polling) {
    polling = true;
    setInterval(refresh, loaded.refreshSeconds * 1000);
  }
}

export async function loadComments(issue: string): Promise<void> {
  const pending = meerkat.loadComments(issue);
  bump();
  await pending;
  bump();
}

export function commentsState(issue: string) {
  revision();
  return meerkat.commentsState(issue);
}

export async function loadLog(session: OpenSession): Promise<void> {
  const pending = meerkat.loadLog(session.program, session.id);
  bump();
  await pending;
  bump();
}
