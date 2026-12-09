import { computed, localeSettings, signal } from "nsh";
import { Env, type Lang } from "meerkat-native";

const chosen = signal<Lang | null>(null);

export const lang = computed<Lang>(() => chosen() ?? Env.lang([...localeSettings().languages]));

export function chooseLang(next: Lang): void {
  chosen.set(next);
}

export function say(zh: string, en: string): string {
  return lang() === "zh" ? zh : en;
}

export function plural(n: number, one: string, many: string): string {
  return n === 1 ? one : many;
}

export function thousands(n: number): string {
  const digits = Math.trunc(n).toString();
  let out = "";
  for (let i = 0; i < digits.length; i += 1) {
    if (i > 0 && (digits.length - i) % 3 === 0) out += ",";
    out += digits[i];
  }
  return out;
}

export function names(items: readonly string[]): string {
  return items.join(say("、", ", "));
}

export function sentence(items: readonly string[]): string {
  if (items.length <= 1) return items.join("");
  return `${items.slice(0, -1).join(say("、", ", "))}${say(" 和 ", " and ")}${items[items.length - 1]}`;
}
