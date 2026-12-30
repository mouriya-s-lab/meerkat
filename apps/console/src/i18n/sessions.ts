import { plural, say } from "./index";

export const sessions = {
  all: () => say("全部", "All"),
  service: () => say("服务", "Service"),
  kind: () => say("种类", "Kind"),
  search: () => say("筛选议题、模型、错误文本", "Filter by issue, model, error text"),
  started: () => say("开始", "Started"),
  session: () => say("会话", "Session"),
  model: () => say("模型", "Model"),
  duration: () => say("时长", "Duration"),
  empty: () => say("没有符合筛选的会话", "No session matches the filters"),
  select: () => say("选中一个会话，查看它的会话摘要", "Select a session to see its session digest"),
  missing: () => say("这个会话不在最近的会话列表里", "This session is not in the recent sessions"),
  ended: () => say("结束", "Ended"),
  fork: () => say("分叉自", "Forked from"),
  sessionEnded: () => say("会话结束", "Session ended"),
  sessionDigest: () => say("会话摘要", "Session digest"),
  counts: (entries: number, lines: number) => say(`${entries} 条 · 原始 ${lines} 行`, `${entries} ${plural(entries, "entry", "entries")} · ${lines} raw ${plural(lines, "line", "lines")}`),
  abnormal: () => say("仅异常", "Abnormal only"),
  compact: () => say("精简", "Compact"),
  json: () => say("JSON", "JSON"),
};
