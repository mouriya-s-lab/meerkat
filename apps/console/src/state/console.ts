import { batch, computed, setColorScheme, setTheme, signal } from "nsh";
import { Console, type ConfigErrorView, type ConsoleSettings, Env, type SourceId } from "meerkat-native";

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
];

export function bump(): void {
  revision.update((n) => n + 1);
}

export const settings = computed(() => {
  const current = phase();
  return current.kind === "ready" ? current.settings : null;
});

export async function fetchSource(source: SourceId): Promise<void> {
  const pending = meerkat.fetch(source);
  bump();
  await pending;
  bump();
  if (source === "project") await fetchSource("implementations");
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
