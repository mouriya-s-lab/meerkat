import type { ConfigErrorView, FailureView, ProblemView } from "meerkat-native";
import { say, thousands } from "./index";
import { ago } from "./time";

export type Page = "overview" | "issues" | "implementations" | "sessions" | "runtime" | "settings";

export const PAGES: readonly Page[] = ["overview", "issues", "implementations", "sessions", "runtime", "settings"];

export function pageTitle(page: Page): string {
  switch (page) {
    case "overview":
      return say("概览", "Overview");
    case "issues":
      return say("议题", "Issues");
    case "implementations":
      return say("实现", "Implementations");
    case "sessions":
      return say("会话", "Sessions");
    case "runtime":
      return say("运行状况", "Runtime");
    case "settings":
      return say("设置", "Settings");
  }
}

export const shell = {
  groupCouncil: () => say("议会", "Council"),
  groupRun: () => say("运行", "Operations"),
  searchHint: () => say("搜索", "Search"),
  checking: () => say("检查中…", "Checking…"),
  unknown: () => say("未知", "Unknown"),
  allowance: (remaining: number, limit: number) => `${thousands(remaining)} / ${thousands(limit)}`,
  resets: (at: string) => say(`${at} 重置`, `resets ${at}`),
  updated: (at: number, now: number) => say(`${ago(at, now)}更新`, `updated ${ago(at, now)}`),
  refresh: () => say("刷新", "Refresh"),
  back: () => say("返回", "Back"),
  lastHours: (h: number) => say(`最近 ${h} 小时`, `Last ${h} hours`),
  configError: () => say("配置有误", "Configuration error"),
  configHint: () =>
    say(
      "配置目录应包含 meerkat/meerkat.yaml、meerkat/theme.json、shared/repos.yaml、shared/project.yaml；修正后重新加载。",
      "The config directory must hold meerkat/meerkat.yaml, meerkat/theme.json, shared/repos.yaml and shared/project.yaml; fix it and reload.",
    ),
  loadingConfig: () => say("正在读取配置…", "Loading the configuration…"),
  appName: () => "Meerkat",
  appMark: () => "M",
  githubApi: () => "GitHub API",
  githubBucket: (api: "rest" | "graphQl") => `GitHub ${apiName(api)}`,
  llm429: () => "LLM 429",
};

export const palette = {
  hint: () => say("输入议程号、标题、会话 id 或命令", "Type an agenda number, a title, a session id or a command"),
  groupIssues: () => say("议题", "Issues"),
  groupSessions: () => say("会话", "Sessions"),
  groupCommands: () => say("命令", "Commands"),
  goTo: (page: Page) => say(`前往${pageTitle(page)}`, `Go to ${pageTitle(page)}`),
  refreshNow: () => say("立即刷新", "Refresh now"),
  showList: () => say("显示议题列表", "Show the issue list"),
  showGraph: () => say("显示依赖图", "Show the dependency graph"),
  rewarm: (prewarm: string) => say(`重新预热 ${prewarm}`, `Rewarm ${prewarm}`),
  language: (name: string) => say(`界面语言：${name}`, `Interface language: ${name}`),
  noResults: () => say("没有匹配的结果", "No matching results"),
  hintMove: () => say("选择", "select"),
  hintOpen: () => say("打开", "open"),
};

export const menu = {
  settings: () => say("设置…", "Settings…"),
  go: () => say("前往", "Go"),
  view: () => say("显示", "View"),
  commandPalette: () => say("命令面板…", "Command Palette…"),
  refresh: () => say("刷新", "Refresh"),
  window: () => say("窗口", "Window"),
  edit: () => say("编辑", "Edit"),
  about: () => say("关于 Meerkat", "About Meerkat"),
  hide: () => say("隐藏 Meerkat", "Hide Meerkat"),
  hideOthers: () => say("隐藏其他", "Hide Others"),
  showAll: () => say("全部显示", "Show All"),
  quit: () => say("退出 Meerkat", "Quit Meerkat"),
  undo: () => say("撤销", "Undo"),
  redo: () => say("重做", "Redo"),
  cut: () => say("剪切", "Cut"),
  copy: () => say("拷贝", "Copy"),
  paste: () => say("粘贴", "Paste"),
  selectAll: () => say("全选", "Select All"),
  minimize: () => say("最小化", "Minimize"),
  zoom: () => say("缩放", "Zoom"),
  close: () => say("关闭窗口", "Close Window"),
  fullScreen: () => say("进入全屏幕", "Enter Full Screen"),
};

export function apiName(api: "rest" | "graphQl"): string {
  return api === "rest" ? "REST" : "GraphQL";
}

export type ProgramName = "council" | "qa";

export function program(p: ProgramName): string {
  return p === "council" ? say("议会", "Council") : say("问答", "QA");
}

export type ReaderName = "council" | "qa" | "meerkat" | "dispatch";

export function reader(r: ReaderName): string {
  switch (r) {
    case "council":
      return say("议会", "Council");
    case "qa":
      return say("问答", "QA");
    case "meerkat":
      return "Meerkat";
    case "dispatch":
      return "dispatch";
  }
}

export type QueueStateName =
  | "decided"
  | "superseded"
  | "closed"
  | "blocked"
  | "held"
  | "deliberating"
  | "interrupted"
  | "failed"
  | "ready";

export function queueState(state: QueueStateName): string {
  switch (state) {
    case "decided":
      return say("已定案", "Decided");
    case "superseded":
      return say("已取代", "Superseded");
    case "closed":
      return say("已关闭", "Closed");
    case "blocked":
      return say("等前置", "Blocked");
    case "held":
      return say("让位用户议题", "Held by a user issue");
    case "deliberating":
      return say("评审中", "Deliberating");
    case "interrupted":
      return say("中断", "Interrupted");
    case "failed":
      return say("失败", "Failed");
    case "ready":
      return say("待评审", "Ready");
  }
}

export type SessionStateName = "running" | "done" | "failed";

export function sessionState(state: SessionStateName): string {
  switch (state) {
    case "running":
      return say("运行中", "Running");
    case "done":
      return say("完成", "Done");
    case "failed":
      return say("失败", "Failed");
  }
}

export type PrewarmStateName = "warming" | "ready" | "failed";

export function prewarmState(state: PrewarmStateName): string {
  switch (state) {
    case "warming":
      return say("预热中", "Warming");
    case "ready":
      return say("就绪", "Ready");
    case "failed":
      return say("失败", "Failed");
  }
}

export type FreshnessName = "fresh" | "incremental" | "rewarmRecommended" | "stale";

export function freshnessLabel(state: FreshnessName): string {
  switch (state) {
    case "fresh":
      return say("最新", "Fresh");
    case "incremental":
      return say("增量同步", "Incremental");
    case "rewarmRecommended":
      return say("建议重新预热", "Rewarm recommended");
    case "stale":
      return say("过期", "Stale");
  }
}

export const status = {
  stale: () => say("过期", "Stale"),
  online: () => say("在线", "Online"),
  unreachable: () => say("不可达", "Unreachable"),
  escalated: () => say("已提为议题", "Escalated"),
  rateLow: () => say("API 余量低", "API allowance low"),
  statusUnset: (field: string) => say(`未设 ${field}`, `${field} not set`),
  fallback: (word: string, why: "unreachable" | "unlisted") => {
    const reason = why === "unreachable" ? say("议会不可达", "council unreachable") : say("议会队列未列出", "not in the council queue");
    return say(`${word}（${reason}）`, `${word} (${reason})`);
  },
};

export function sessionKind(kind: string): string {
  switch (kind) {
    case "vote":
      return say("投票", "vote");
    case "draft":
      return say("起草", "draft");
    case "revise":
      return say("修订", "revise");
    case "arbitrate":
      return say("仲裁", "arbitrate");
    case "prewarm":
      return say("预热", "prewarm");
    case "lookup":
      return say("仓库检索", "repo lookup");
    case "question":
      return say("提问", "question");
    default:
      return kind;
  }
}

export const parts = {
  tokenKey: (key: string) => say(`${key}：`, `${key}: `),
  lastLoaded: (at: string | null) => (at === null ? say("还没有成功读取过", "never loaded") : say(`上次成功 ${at}`, `last loaded ${at}`)),
  retry: () => say("重试", "Retry"),
};

export function failure(why: FailureView): string {
  switch (why.kind) {
    case "said":
      return why.text;
    case "unparsable":
      return say(`${why.url}: 响应无法解析：${why.error}`, `${why.url}: the answer cannot be parsed: ${why.error}`);
    case "parseStopped":
      return say(`解析中断：${why.error}`, `Parsing stopped: ${why.error}`);
    case "ghFailed":
      return say(`\`gh auth token\` 失败：${why.error}`, `\`gh auth token\` failed: ${why.error}`);
    case "ghSilent":
      return say("`gh auth token` 没有输出", "`gh auth token` printed nothing");
    case "ghCannotRun":
      return say(`无法执行 \`gh auth token\`：${why.error}`, `\`gh auth token\` cannot run: ${why.error}`);
    case "ghTimedOut":
      return say(`\`gh auth token\` ${why.seconds} 秒内没有结束`, `\`gh auth token\` did not finish within ${why.seconds} s`);
    case "graphQlNoData":
      return say("GraphQL 没有返回数据", "GraphQL returned no data");
    case "projectNotFound":
      return say(`找不到 Project ${why.owner}/${why.number}`, `Project ${why.owner}/${why.number} not found`);
    case "treeTruncated":
      return say(`${why.repo}@${why.head}: GitHub 截断了文件树`, `${why.repo}@${why.head}: GitHub truncated the file tree`);
    case "encoding":
      return say(`${why.path}: 内容编码为 ${why.encoding}`, `${why.path}: the content is encoded as ${why.encoding}`);
    case "notUtf8":
      return say(`${why.path}: 不是 UTF-8 文本`, `${why.path}: not UTF-8 text`);
    case "config":
      return configError(why.error);
  }
}

export function configError(error: ConfigErrorView): string {
  const path = error.path === "" ? "" : `${error.path}: `;
  return `${error.file}: ${path}${problem(error.problem)}`;
}

export function problem(why: ProblemView): string {
  switch (why.kind) {
    case "said":
      return why.text;
    case "notUtf8":
      return say(`不是 UTF-8：${why.error}`, `not UTF-8: ${why.error}`);
    case "dirUnset":
      return say("未设置：应指向 Meerkat 配置目录", "not set: it should name the Meerkat config directory");
    case "notJson":
      return say(`不是 JSON：${why.error}`, `not JSON: ${why.error}`);
    case "notString":
      return say(`应为字符串，实为 ${why.found}`, `should be a string, is ${why.found}`);
    case "notFontList":
      return say(`${why.quoted} 不是 CSS 字体族列表`, `${why.quoted} is not a list of CSS font families`);
    case "notLength":
      return say(`${why.quoted} 不是正的 <数字>px`, `${why.quoted} is not a positive <number>px`);
    case "notColor":
      return say(`${why.quoted} 不是 #rrggbb`, `${why.quoted} is not #rrggbb`);
    case "notObject":
      return say(`应为对象，实为 ${why.found}`, `should be an object, is ${why.found}`);
    case "missingToken":
      return say("缺少该 token", "this token is missing");
    case "unknownToken":
      return say("不认识的 token", "not a known token");
    case "unreachable":
      return failure(why.failure);
  }
}
