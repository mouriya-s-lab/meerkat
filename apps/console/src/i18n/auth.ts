import type { AccountKind, AuthFailure, CatcherView, FlowState, ProgramId, QueueActionView, UsageView } from "meerkat-native";
import type { QueueNotice } from "../state/console";
import { failure, program } from "./common";
import { names, say, thousands } from "./index";

export const auth = {
  title: () => say("认证与账号", "Authentication"),
  shared: (programs: readonly ProgramId[]) =>
    programs.length > 1
      ? say(`${names(programs.map(program))} 共用一个凭据库`, `${names(programs.map(program))} share one credential store`)
      : say(`${program(programs[0])}的凭据库`, `${program(programs[0])} credential store`),
  none: () => say("议会与守护都没有开放认证接口", "Neither the council nor the guardians serve authentication"),
  broken: () => say("凭据库无法读取", "Credential store unreadable"),
  brokenHint: () => say("重新登录可以覆盖损坏的凭据。", "Signing in again replaces the damaged credentials."),
  agy: () => "Antigravity (agy)",
  signedIn: () => say("已登录", "Signed in"),
  signedOut: () => say("未登录", "Signed out"),
  noEmail: () => say("没有返回邮箱", "No email reported"),
  signIn: () => say("登录", "Sign in"),
  switchAccount: () => say("切换账号", "Switch account"),
  logOut: () => say("退出登录", "Log out"),
  omp: () => say("OMP 供应商", "OMP Providers"),
  noProviders: () => say("还没有已登录的供应商", "No provider is signed in yet"),
  connect: () => say("+ 连接供应商", "+ Connect Provider"),
  relogin: () => say("重新登录 / 添加账号", "Re-login / Add account"),
  authenticated: () => say("可用", "Authenticated"),
  unauthenticated: () => say("未认证", "Unauthenticated"),
  unlisted: () => say("不在供应商列表中", "Not in the provider list"),
  active: () => say("当前", "Active"),
  kind: (kind: AccountKind) => {
    switch (kind) {
      case "oauth": return "OAuth";
      case "api_key": return say("API 密钥", "API key");
      case "other": return say("其他", "Other");
    }
    return kind satisfies never;
  },
  confirmAgyLogout: () => say("退出 Antigravity？", "Log out of Antigravity?"),
  agyLogoutDetail: (email: string | null, programs: readonly ProgramId[]) =>
    say(`账号：${email ?? "—"}\n程序：${names(programs.map(program))}\n\n共用此凭据库的程序都会失去 agy 登录。`,
      `Account: ${email ?? "—"}\nPrograms: ${names(programs.map(program))}\n\nEvery program sharing this credential store loses its agy sign-in.`),
  confirmOmpLogout: (provider: string) => say(`退出 ${provider} 账号？`, `Log out of this ${provider} account?`),
  ompLogoutDetail: (label: string, programs: readonly ProgramId[]) =>
    say(`账号：${label}\n程序：${names(programs.map(program))}\n\n该凭据会从共用的凭据库中删除。`,
      `Account: ${label}\nPrograms: ${names(programs.map(program))}\n\nThe credential is removed from the shared store.`),
  cancel: () => say("取消", "Cancel"),
  loggingOut: () => say("正在退出…", "Logging out…"),
  loggedOut: () => say("已退出登录", "Logged out"),
  logoutBlocked: (message: string) => say(`无法退出：${message}。等这些会话或登录结束后再试。`, `Cannot log out: ${message}. Try again once they end.`),
  pending: () => say("进行中的登录", "Sign-ins in progress"),
  resume: () => say("继续", "Resume"),
  connectTitle: () => say("连接供应商", "Connect a provider"),
  connectHint: () => say("选择供应商，用 OAuth 登录或保存 API 密钥。", "Choose a provider, then sign in with OAuth or store an API key."),
  apiKey: () => say("API 密钥", "API key"),
  apiKeyFor: (provider: string) => say(`${provider} 的 API 密钥`, `API key for ${provider}`),
  save: () => say("保存", "Save"),
  saved: () => say("API 密钥已保存", "API key stored"),
  unavailable: () => say("不可用", "Unavailable"),
  starting: () => say("正在启动登录…", "Starting the sign-in…"),
  openPage: () => say("打开登录页", "Open the sign-in page"),
  openFailed: () => say("无法打开浏览器，请复制链接手动打开", "The browser did not open; copy the link and open it yourself"),
  copyLink: () => say("复制链接", "Copy link"),
  listening: (port: number) => say(`正在本机 127.0.0.1:${port} 等待浏览器回调，登录后会自动完成。`, `Waiting on 127.0.0.1:${port} for the browser; the sign-in completes on its own.`),
  busy: (port: number) => say(`本机端口 ${port} 已被占用，无法自动接收回调。登录后把浏览器地址栏里的完整 URL 粘贴到下面。`, `Port ${port} is in use on this Mac, so the callback cannot be caught. After signing in, paste the full URL from the browser's address bar below.`),
  catcherFailed: (port: number, error: string) => say(`无法在端口 ${port} 监听（${error}）。登录后把回调 URL 粘贴到下面。`, `Cannot listen on port ${port} (${error}). After signing in, paste the callback URL below.`),
  pasteHint: () => say("登录后浏览器会跳到一个打不开的 localhost 页面，把地址栏里的完整 URL 粘贴到这里。", "After you sign in, the browser lands on a localhost page that does not load; paste the full URL from its address bar here."),
  callbackUrl: () => say("回调 URL", "Callback URL"),
  codeHint: () => say("把登录页给出的授权码或回调 URL 粘贴到这里。", "Paste the authorization code or callback URL the sign-in page gives you."),
  code: () => say("授权码", "Authorization code"),
  submit: () => say("提交", "Submit"),
  deviceHint: () => say("在验证页输入下面的代码；完成后这里会自动更新。", "Enter this code on the verification page; this view updates on its own once you finish."),
  copy: () => say("复制代码", "Copy code"),
  riskTitle: () => say("需要确认风险", "Risk acknowledgement required"),
  acknowledge: () => say("我了解风险，继续", "I understand, continue"),
  waiting: () => say("等待登录程序的下一步…", "Waiting for the next step from the sign-in…"),
  done: () => say("完成", "Done"),
  cancelFlow: () => say("取消登录", "Cancel sign-in"),
  state: (state: FlowState) => {
    switch (state) {
      case "pending": return say("进行中", "In progress");
      case "succeeded": return say("已成功", "Succeeded");
      case "failed": return say("失败", "Failed");
      case "cancelled": return say("已取消", "Cancelled");
      case "expired": return say("已过期", "Expired");
    }
    return state satisfies never;
  },
  on: (p: ProgramId) => say(`经由${program(p)}`, `via ${program(p)}`),
};

export function catcherText(catcher: CatcherView): string | null {
  switch (catcher.kind) {
    case "manual": return null;
    case "listening": return auth.listening(catcher.port);
    case "busy": return auth.busy(catcher.port);
    case "unavailable": return auth.catcherFailed(catcher.port, catcher.error);
  }
  return catcher satisfies never;
}

export function authFailure(f: AuthFailure): string {
  switch (f.kind) {
    case "unauthorized": return say("守护进程拒绝了操作员令牌（HTTP 401）。macOS 上请设置 MEERKAT_AUTH_TOKEN；网页版由 Caddy 注入。", "The daemon refused the operator token (HTTP 401). On macOS set MEERKAT_AUTH_TOKEN; on the web Caddy injects it.");
    case "stateMismatch": return say("回调 URL 的 state 与本次登录不符", "The callback URL's state does not match this sign-in");
    case "invalid": return say(`请求无效：${f.message}`, `Invalid request: ${f.message}`);
    case "notMounted": return say("该程序没有开放 /v1/auth", "This program does not serve /v1/auth");
    case "disabled": return say(`该运行时未启用：${f.message}`, `This runtime is not enabled: ${f.message}`);
    case "unknownFlow": return say("守护进程已不认识这次登录（可能已过期）", "The daemon no longer knows this sign-in; it may have expired");
    case "flowActive": return say(`已有进行中的登录：${f.message}`, `A sign-in is already in progress: ${f.message}`);
    case "authBusy": return say("凭据库正被另一个认证操作占用，请稍后重试", "Another authentication operation holds the credential store; try again shortly");
    case "notPending": return say(`这次登录已结束：${f.message}`, `This sign-in has ended: ${f.message}`);
    case "conflict": return say(`冲突：${f.message}`, `Conflict: ${f.message}`);
    case "providerNotStored": return say(`该供应商不接受存储的 API 密钥：${f.message}`, `This provider does not take a stored API key: ${f.message}`);
    case "upstream": return say(`登录程序出错：${f.message}`, `The sign-in failed: ${f.message}`);
    case "timeout": return say(`等待登录程序超时：${f.message}`, `The sign-in did not answer in time: ${f.message}`);
    case "unavailable": return say(`守护进程暂不可用（HTTP ${f.status}）：${f.message}`, `The daemon is unavailable (HTTP ${f.status}): ${f.message}`);
    case "transport": return failure(f.error);
    case "badInput": return f.message;
    case "notReady": return say("控制台尚未就绪", "The console is not ready");
  }
  return f satisfies never;
}

export type QueueAction = "rebuild" | "retry";

export const queue = {
  rebuild: () => say("重建队列", "Rebuild Queue"),
  retry: () => say("重试审议", "Retry Panel"),
  sending: (action: QueueAction) => action === "rebuild" ? say("正在请求重建队列…", "Requesting a queue rebuild…") : say("正在请求重新审议…", "Requesting a panel retry…"),
};

export function queueResult(outcome: QueueActionView, action: QueueAction): string {
  switch (outcome.kind) {
    case "accepted": return action === "rebuild" ? say("议会已接受重建队列", "The council accepted the queue rebuild") : say("议会已接受重新审议", "The council accepted the panel retry");
    case "unauthorized": return authFailure({ kind: "unauthorized" });
    case "conflict": return say(`议会拒绝：${outcome.message}`, `The council refused: ${outcome.message}`);
    case "unknownIssue": return say(`议会队列中没有这个议题：${outcome.message}`, `The council queue has no such issue: ${outcome.message}`);
    case "rejected": return say(`请求失败（HTTP ${outcome.status}）：${outcome.message}`, `Request failed (HTTP ${outcome.status}): ${outcome.message}`);
    case "transport": return failure(outcome.error);
    case "notAnIssue": return say("这不是一个议题引用", "This is not an issue reference");
    case "notReady": return say("控制台尚未就绪", "The console is not ready");
  }
  return outcome satisfies never;
}

export function noticeText(notice: QueueNotice, action: QueueAction): string {
  switch (notice.kind) {
    case "sending": return queue.sending(action);
    case "settled": return queueResult(notice.outcome, action);
  }
  return notice satisfies never;
}

export function cacheHit(usage: UsageView): string {
  return `${Math.round(usage.cacheHitRatio * 100)}%`;
}

export function cacheDetail(usage: UsageView): string {
  return say(
    `缓存读 ${thousands(usage.cacheReadTokens)} · 缓存写 ${thousands(usage.cacheWriteTokens)} · 未缓存输入 ${thousands(usage.inputTokens)}`,
    `cache read ${thousands(usage.cacheReadTokens)} · cache write ${thousands(usage.cacheWriteTokens)} · uncached input ${thousands(usage.inputTokens)}`,
  );
}

export const telemetry = {
  cacheHit: () => say("缓存命中", "Cache hit"),
  forkDegraded: () => say("分叉降级", "Fork degraded"),
  forkDegradedDetail: () => say("最近一次分叉没能续接基座对话，退回到摘要。重新预热可恢复。", "The newest fork could not continue the base conversation and fell back to a summary; a rewarm restores it."),
};
