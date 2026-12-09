import type { FailureView, RetryStatusView } from "meerkat-native";
import { failure, queueState } from "./common";
import { plural, say } from "./index";

export const logText = {
  parsing: () => say("取记录并解析中…", "Fetching and parsing the record…"),
  recordFailed: (why: FailureView) => say("取记录失败：", "Could not fetch the record: ") + failure(why),
  opening: () => say("开场消息", "Opening message"),
  programPrompt: () => say("程序提示", "Program prompt"),
  assistant: () => say("助手", "Assistant"),
  continuation: () => say("继续提示", "Continuation prompt"),
  args: () => say("参数", "Arguments"),
  result: (failed: boolean) => failed ? say("结果（工具报错）", "Result (tool error)") : say("结果", "Result"),
  noResult: () => say("没有结果", "No result"),
  folded: (name: string, count: number) => `${name} ×${count}`,
  notRetried: () => say("没有重试", "Not retried"),
  retries: (n: number) => say(`自动重试 ×${n}`, `Automatic retries ×${n}`),
  attempt: (n: number, error: string) => say(`第 ${n} 次尝试${error && `：${error}`}`, `Attempt ${n}${error && `: ${error}`}`),
  retryStatus: (status: RetryStatusView) => {
    switch (status) {
      case "recovered": return say("已恢复", "Recovered");
      case "superseded": return queueState("superseded");
    }
  },
  round: (n: number) => say(`第 ${n} 轮`, `Round ${n}`),
  lines: (n: number) => say(`${n} 行`, `${n} ${plural(n, "line", "lines")}`),
  unreadable: (n: number) => say(`${n} 行不是完整的 JSON，已跳过。`, `${n} ${plural(n, "line is not complete JSON and was skipped.", "lines are not complete JSON and were skipped.")}`),
  truncated: (total: number, skipped: number) => say(
    `记录共 ${total} 字节，超过 digest.maxBytes：只解析了末尾 ${total - skipped} 字节，之前的步骤未显示。`,
    `The record has ${total} bytes, more than digest.maxBytes: only its last ${total - skipped} bytes were parsed, and the steps before them are not shown.`,
  ),
  rawSkipped: (skipped: number, total: number) => say(`记录共 ${total} 字节，已跳过开头 ${skipped} 字节。`, `Skipped the first ${skipped} of ${total} bytes.`),
  empty: () => say("没有异常步骤", "No abnormal steps"),
};
