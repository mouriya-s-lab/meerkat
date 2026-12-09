import type { LogEntryView, LogItemView } from "meerkat-native";

type Retry = Extract<LogItemView, { kind: "retry" }>;

export type Line =
  | { kind: "entry"; at: number | null; item: Exclude<LogItemView, Retry>; index: number }
  | { kind: "retries"; at: number | null; end: number | null; error: string; attempts: Retry[]; index: number };

export function firstLine(text: string): string {
  return /^\s*(\S[^\r\n]*)/.exec(text)?.[1].trimEnd() ?? "";
}

export function lines(entries: readonly LogEntryView[], onlyErrors: boolean): Line[] {
  const rows: Line[] = [];
  let group: Extract<Line, { kind: "retries" }> | undefined;
  for (const [index, { at, item }] of entries.entries()) {
    if (item.kind === "retry") {
      const error = firstLine(item.error);
      if (!group || error !== group.error) {
        group = { kind: "retries", at, end: at, error, attempts: [], index };
        rows.push(group);
      }
      group.attempts.push(item);
      group.end = at;
    } else {
      group = undefined;
      if (!onlyErrors || item.kind === "continuation" || item.kind === "llmError" || (item.kind === "toolCall" && item.result?.isError)) {
        rows.push({ kind: "entry", at, item, index });
      }
    }
  }
  return rows;
}
