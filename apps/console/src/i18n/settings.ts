import type { ProblemView, SettingsCategoryId, SettingsEditError, SettingsReader } from "meerkat-native";
import type { SettingsMode } from "../state/settings";
import { problem as describeProblem } from "./common";
import { say } from "./index";

type Pair = readonly [zh: string, en: string];
const categories: Record<SettingsCategoryId, Pair> = {
  console: ["控制台", "Console"], repos: ["仓库与项目", "Repositories & Project"], council: ["议会", "Council"],
  qa: ["仓库问答", "Repo Q&A"], delivery: ["交付", "Delivery"], appearance: ["外观", "Appearance"], other: ["其他文件", "Other files"],
};
const modes: Record<SettingsMode, Pair> = { form: ["表单设置", "Form"], diff: ["变更差异", "Diff"], raw: ["原始源码", "Raw source"] };
const readers: Record<SettingsReader, Pair> = {
  council: categories.council, qa: ["问答", "QA"], meerkat: ["控制台", "Meerkat"], dispatch: ["交付", "Dispatch"],
};

export function categoryName(id: SettingsCategoryId): string { return say(...categories[id]); }
export function modeName(mode: SettingsMode): string { return say(...modes[mode]); }
export function readerName(reader: SettingsReader): string { return say(...readers[reader]); }

const sections: Record<string, Pair> = {
  configRepo: ["配置仓库", "Configuration repository"], macosEndpoints: ["macOS 服务地址", "macOS endpoints"],
  webEndpoints: ["网页服务地址", "Web endpoints"], refreshAttention: ["刷新与提醒", "Refresh and alerts"],
  digest: ["会话摘要", "Session digest"], filters: ["筛选条件", "Filters"], appearance: categories.appearance,
  agenda: ["议程", "Agenda"], repos: ["仓库", "Repositories"], fields: ["项目字段", "Project fields"],
  launchLink: ["启动链接", "Launch link"], archive: ["归档", "Archive"], implIssue: ["实现议题", "Implementation issue"],
  reply: ["回复", "Reply"], seats: ["席位", "Seats"], threshold: ["通过门槛", "Voting threshold"],
  categories: ["类别", "Categories"], veto: ["否决", "Veto"], arbitration: ["仲裁", "Arbitration"],
  repoAccess: ["仓库查询权限", "Repo access"], app: ["应用", "Application"], daemon: ["后台服务", "Service"],
  sessions: ["会话", "Sessions"], omp: ["OMP", "OMP"], agy: ["Antigravity (agy)", "Antigravity (agy)"], goals: ["完成门禁与提示", "Completion & prompts"], agents: ["问答角色", "QA agents"],
  prewarms: ["预热会话", "Prewarm sessions"], routing: ["路由", "Routing"], runtime: ["运行环境", "Runtime"],
  incremental: ["增量同步", "Incremental"],
  surface: ["界面底色", "Surfaces"], ink: ["文字与边框", "Text and borders"], status: ["状态", "Status"],
  diff: ["差异配色", "Diff colors"], dag: ["依赖图配色", "Graph colors"], fonts: ["字体", "Fonts"],
  lengths: ["尺寸与间距", "Sizes and spacing"], dagLayout: ["依赖图布局", "Graph layout"], other: ["其他设置", "Other settings"],
};
const fields: Record<string, Pair> = {
  ...sections, ...readers, repo: ["仓库", "Repository"], branch: ["分支", "Branch"], readers: ["读取方", "Readers"],
  key: ["键", "Key"], theme: ["主题", "Theme"],
  githubApi: ["GitHub API", "GitHub API"], refreshSeconds: ["刷新间隔（秒）", "Refresh interval (seconds)"],
  sessionFailureHours: ["会话失败提醒时段（小时）", "Session failure window (hours)"], rateLimitPercent: ["限流提醒阈值（%）", "Rate limit alert (%)"],
  keepTools: ["保留的工具", "Tools to keep"], foldTools: ["折叠的工具", "Tools to fold"], maxBytes: ["最大字节数", "Maximum bytes"],
  showAssistantText: ["显示助手文本", "Show assistant text"], hideDecided: ["隐藏已定案议题", "Hide decided issues"], userOnly: ["仅显示用户议题", "User issues only"],
  prefix: ["前缀", "Prefix"], first: ["起始编号", "First number"], number: ["项目编号", "Project number"], owner: ["所有者", "Owner"],
  code: ["代码仓库", "Code repositories"], design: ["设计仓库", "Design repositories"], name: ["名称", "Name"], label: ["标签", "Label"], options: ["选项", "Options"],
  id: ["标识符", "ID"], kind: ["类型", "Type"], proposer: ["提出者", "Proposer"], description: ["描述", "Description"],
  focus: ["关注点", "Focus"], title: ["标题", "Title"], body: ["正文", "Body"], note: ["备注", "Note"],
  base: ["基础地址", "Base URL"], decisions: ["决议", "Decisions"], votes: ["投票", "Votes"],
  model: ["模型", "Model"], models: ["模型列表", "Models"], tools: ["工具", "Tools"], rights: ["权限", "Rights"],
  prompt: ["提示词", "Prompt"], completionTools: ["完成工具", "Completion tools"], opening: ["开场提示", "Opening prompt"], resume: ["恢复会话", "Resume"], continue: ["继续提示", "Continuation prompt"],
  numerator: ["分子", "Numerator"], denominator: ["分母", "Denominator"], maxRounds: ["最大轮数", "Maximum rounds"], seat: ["席位", "Seat"],
  default: ["默认值", "Default"], others: ["其他选项", "Others"], content: ["内容", "Content"], listen: ["监听地址", "Listen address"],
  webhookSecretFile: ["Webhook 密钥文件", "Webhook secret file"], daemonURL: ["后台服务地址", "Daemon URL"], qaURL: ["仓库问答地址", "QA URL"],
  rebuildIntervalSeconds: ["重建间隔（秒）", "Rebuild interval (seconds)"], shutdownTimeoutSeconds: ["关闭超时（秒）", "Shutdown timeout (seconds)"],
  checkoutDir: ["检出目录", "Checkout directory"], checkoutsDir: ["检出目录", "Checkouts directory"], sessionsDir: ["会话目录", "Sessions directory"],
  cwd: ["工作目录", "Working directory"], agentDir: ["代理目录", "Agent directory"], executable: ["可执行文件", "Executable"], bin: ["程序路径", "Binary path"],
  extension: ["扩展", "Extension"], extensions: ["附加扩展", "Extra extensions"], agent: ["问答角色", "QA agent"], routes: ["路由规则", "Routes"], simple: ["简单任务模型", "Simple task model"], complex: ["复杂任务模型", "Complex task model"],
  maxConcurrentReviews: ["最大并发评审数", "Maximum concurrent reviews"], maxConcurrentWarmups: ["最大并发预热数", "Maximum concurrent warm-ups"],
  maxContinuePrompts: ["最多继续提示次数", "Maximum continuation prompts"], sessionTimeoutSeconds: ["会话超时（秒）", "Session timeout (seconds)"],
  readyTimeoutSeconds: ["就绪超时（秒）", "Ready timeout (seconds)"], exitGraceSeconds: ["退出宽限期（秒）", "Exit grace period (seconds)"],
  dataDir: ["数据目录", "Data directory"], allowSummaryFallback: ["允许摘要回退", "Allow summary fallback"],
  maxConcurrentLookups: ["最大并发检索数", "Maximum concurrent lookups"], maxConcurrentQuestions: ["最大并发提问数", "Maximum concurrent questions"],
  rewarmPolicy: ["重新预热策略", "Rewarm policy"], forkReadRatioThreshold: ["分叉补读比例阈值", "Fork read ratio threshold"],
  forkReadWindowSize: ["分叉补读窗口大小", "Fork read window size"], maxChangedFiles: ["最大变更文件数", "Maximum changed files"],
  autoRewarmCooldownSeconds: ["自动重新预热冷却（秒）", "Auto-rewarm cooldown (seconds)"],
};

export function sectionTitle(id: string): string {
  if (Object.hasOwn(sections, id)) return say(...sections[id]);
  const words = id.replace(/[-_]+/g, " ").replace(/([a-z0-9])([A-Z])/g, "$1 $2");
  return words.charAt(0).toUpperCase() + words.slice(1);
}

export function fieldLabel(id: string): string {
  return Object.hasOwn(fields, id) ? say(...fields[id]) : id;
}

export function problemText(problem: ProblemView): string { return describeProblem(problem); }

export function editErrorText(error: SettingsEditError): string {
  switch (error.kind) {
    case "unloaded": return say("文件尚未加载", "The file has not loaded yet");
    case "parse": return ST.invalidForm(error.message);
    case "missing": return say(`找不到 ${error.path}`, `Missing: ${error.path}`);
    case "shape": return say(`${error.path} 的类型不符：${error.found}`, `Unexpected type at ${error.path}: ${error.found}`);
    case "exists": return say(`${error.path} 已存在`, `${error.path} already exists`);
    case "notStructured": return say("请在原始源码中编辑此文件", "Edit this file in Raw source");
  }
  return error satisfies never;
}

export const ST = {
  addRow: () => say("添加行", "Add row"), addItem: () => say("添加项目", "Add item"), remove: () => say("移除", "Remove"),
  notSet: () => say("未设置", "Not set"), unsupported: () => say("表单不支持此值", "Unsupported value"), editInRaw: () => say("编辑原始源码", "Edit in Raw source"),
  invalidForm: (message: string) => say(`无法解析：${message}`, `Cannot parse: ${message}`), light: () => say("浅色", "Light"), dark: () => say("深色", "Dark"),
  openPrompt: () => say("打开提示词", "Open prompt"), sameAsBranch: () => say("与分支一致", "Same as branch"), addChip: () => say("添加值", "Add value"),
  expand: () => say("展开", "Expand"), collapse: () => say("折叠", "Collapse"), key: () => say("键", "Key"),
};
