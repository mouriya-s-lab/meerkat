import { say } from "./index";

export type Ago =
  | { unit: "now" }
  | { unit: "seconds"; n: number }
  | { unit: "minutes"; n: number }
  | { unit: "hours"; n: number }
  | { unit: "days"; n: number };

export function agoOf(at: number, now: number): Ago {
  const s = Math.max(0, Math.floor((now - at) / 1000));
  if (s < 5) return { unit: "now" };
  if (s < 60) return { unit: "seconds", n: s };
  if (s < 3600) return { unit: "minutes", n: Math.floor(s / 60) };
  if (s < 86400) return { unit: "hours", n: Math.floor(s / 3600) };
  return { unit: "days", n: Math.floor(s / 86400) };
}

export function span(ago: Ago): string {
  switch (ago.unit) {
    case "now":
      return say("不到 5 秒", "under 5 s");
    case "seconds":
      return say(`${ago.n} 秒`, `${ago.n} s`);
    case "minutes":
      return say(`${ago.n} 分钟`, `${ago.n} min`);
    case "hours":
      return say(`${ago.n} 小时`, `${ago.n} h`);
    case "days":
      return say(`${ago.n} 天`, `${ago.n} d`);
  }
}

export function ago(at: number, now: number): string {
  const it = agoOf(at, now);
  if (it.unit === "now") return say("刚刚", "just now");
  return say(`${span(it)}前`, `${span(it)} ago`);
}

export function took(ms: number): string {
  const clamped = Math.max(0, ms);
  if (clamped < 1000) {
    const tenths = Math.round(clamped / 100);
    return `${Math.floor(tenths / 10)}.${tenths % 10}s`;
  }
  const s = Math.floor(clamped / 1000);
  if (s < 60) return `${s}s`;
  if (s < 3600) return `${Math.floor(s / 60)}m ${pad(s % 60)}s`;
  return `${Math.floor(s / 3600)}h ${pad(Math.floor((s % 3600) / 60))}m`;
}

function pad(n: number, width = 2): string {
  return n.toString().padStart(width, "0");
}

function local(ms: number): Date | null {
  const date = new Date(ms);
  return Number.isNaN(date.getTime()) ? null : date;
}

export function clock(ms: number): string {
  const d = local(ms);
  return d ? `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}` : "";
}

export function hm(ms: number): string {
  const d = local(ms);
  return d ? `${pad(d.getHours())}:${pad(d.getMinutes())}` : "";
}

export function short(text: string): string {
  const d = local(Date.parse(text));
  return d ? `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}` : text;
}

export function seconds(text: string): string {
  const d = local(Date.parse(text));
  return d
    ? `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
    : text;
}

export function precise(text: string): string {
  const d = local(Date.parse(text));
  return d ? `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}.${pad(d.getMilliseconds(), 3)}` : text;
}
