import { expect, test, type App } from "nsh/test";
import { COUNCIL, GUARDIANS, openConsole, RECORDED, type Routes } from "./harness";

const providers = [
  { id: "anthropic", name: "Anthropic", available: true, authenticated: true },
  { id: "openai", name: "OpenAI", available: true, authenticated: false },
];
const accounts = [
  { credentialId: 3, provider: "anthropic", label: "ops@example.com", detail: "oauth #3", type: "oauth", active: true },
  { credentialId: 7, provider: "anthropic", label: "API key #7", detail: "stored API key #7", type: "api_key", active: false },
];
const created = "2026-11-07T13:00:00Z";
const soon = "2026-11-07T13:00:08Z";

function status(agy: unknown) {
  return { storeId: "store-1", omp: { providers, accounts }, agy, flows: [] };
}

function statusRoutes(agy: () => unknown): Routes {
  return {
    [`GET ${COUNCIL}/v1/auth/status`]: () => ({ body: status(null) }),
    [`GET ${GUARDIANS}/v1/auth/status`]: () => ({ body: status(agy()) }),
  };
}

async function runtime(app: App): Promise<void> {
  await app.waitFor("id:nav-runtime");
  await app.press("id:nav-runtime");
  await app.waitFor("id:auth-store:store-1");
}

function posted(app: App, url: string): unknown[] {
  return app.requests().filter(r => r.method === "POST" && r.url === url).map(r => r.body ? JSON.parse(r.body) : null);
}

for (const lang of ["zh", "en"] as const) {
  const zh = lang === "zh";
  const port = zh ? 47731 : 47741;

  test(`daemons sharing a store show one card; agy logout survives a live-session conflict (${lang})`, async () => {
    let signedIn = true;
    let logouts = 0;
    const app = await openConsole({ entry: "../App.tsx", lang, now: RECORDED, routes: {
      ...statusRoutes(() => ({ loggedIn: signedIn, email: signedIn ? "op@example.com" : "" })),
      [`POST ${GUARDIANS}/v1/auth/agy/logout`]: () => {
        logouts += 1;
        if (logouts === 1) return { status: 409, body: { error: "conflict", message: "live agy sessions are using the credentials" } };
        signedIn = false;
        return { status: 204 };
      },
    } });
    await runtime(app);
    expect(app.count("id:auth-store:store-1")).toBe(1);
    for (const text of [zh ? "议会、守护 共用一个凭据库" : "Council, Guardians share one credential store", "Antigravity (agy)", "op@example.com",
      "Anthropic", "ops@example.com", "API key #7", "OAuth", zh ? "API 密钥" : "API key", zh ? "当前" : "Active"]) {
      expect(app.shows(`text:${text}`)).toBe(true);
    }
    expect(app.shows("text:OpenAI")).toBe(false);

    app.onDialog(() => zh ? "取消" : "Cancel");
    await app.press("id:agy-logout-guardians");
    expect(app.dialogs()[0]?.title).toBe(zh ? "退出 Antigravity？" : "Log out of Antigravity?");
    expect(logouts).toBe(0);

    app.onDialog(() => zh ? "退出登录" : "Log out");
    await app.press("id:agy-logout-guardians");
    await app.waitFor(zh ? "text:无法退出：live agy sessions are using the credentials。等这些会话或登录结束后再试。"
      : "text:Cannot log out: live agy sessions are using the credentials. Try again once they end.");
    expect(app.shows("id:agy-signin-guardians")).toBe(false);

    await app.press("id:agy-logout-guardians");
    await app.waitFor(`text:${zh ? "已退出登录" : "Logged out"}`);
    await app.waitFor("id:agy-signin-guardians");
    expect(logouts).toBe(2);

    await app.press("id:nav-overview");
    await app.waitFor(`text:${zh ? "Antigravity 未登录" : "Antigravity is signed out"}`);
    await app.press(`text:${zh ? "前往认证" : "Open Authentication"}`);
    await app.waitFor("id:page-runtime");
  });

  test(`web sign-in opens the provider page, takes a pasted callback URL and stores an API key (${lang})`, async () => {
    const callback = "http://localhost:1455/auth/callback?code=c0de&state=s1";
    const authUrl = `https://auth.openai.com/oauth/authorize?client_id=app&redirect_uri=${encodeURIComponent("http://localhost:1455/auth/callback")}&state=s1`;
    const flow = (state: string) => ({ id: "f1", runtime: "omp", provider: "openai", state, kind: "oauth_loopback", authUrl, createdAt: created, expiresAt: soon });
    let caught = false;
    const app = await openConsole({ entry: "../App.tsx", lang, now: RECORDED, target: "web", routes: {
      ...statusRoutes(() => ({ loggedIn: true, email: "op@example.com" })),
      [`POST ${COUNCIL}/v1/auth/flows`]: { status: 201, body: flow("pending") },
      [`POST ${COUNCIL}/v1/auth/flows/f1/callback`]: ({ body }) => {
        caught = JSON.parse(body!).callbackUrl === callback;
        return { status: 202, body: flow(caught ? "succeeded" : "failed") };
      },
      [`GET ${COUNCIL}/v1/auth/flows/f1`]: () => ({ body: flow(caught ? "succeeded" : "pending") }),
      [`POST ${COUNCIL}/v1/auth/omp/api-key`]: { status: 204 },
    } });
    await runtime(app);
    await app.press("id:omp-connect-council");
    await app.waitFor("id:auth-sheet");
    await app.press("id:connect-oauth-openai");
    await app.waitFor("id:auth-paste");
    expect(app.openedUrls()).toContain(authUrl);
    expect(app.shows("id:auth-catcher-listening")).toBe(false);
    expect(posted(app, `${COUNCIL}/v1/auth/flows`)).toEqual([{ runtime: "omp", provider: "openai" }]);
    await app.type("id:auth-paste", callback);
    await app.press("id:auth-paste-submit");
    await app.waitFor(`text:${zh ? "已成功" : "Succeeded"}`);
    expect(posted(app, `${COUNCIL}/v1/auth/flows/f1/callback`)).toEqual([{ callbackUrl: callback }]);
    await app.press("id:auth-close");

    await app.press("id:omp-connect-council");
    await app.press("id:connect-apikey-anthropic");
    await app.type("id:auth-apikey", "sk-test-123");
    expect(app.texts()).not.toContain("sk-test-123");
    await app.press("id:auth-apikey-save");
    await app.waitFor(`text:${zh ? "API 密钥已保存" : "API key stored"}`);
    expect(posted(app, `${COUNCIL}/v1/auth/omp/api-key`)).toEqual([{ provider: "anthropic", apiKey: "sk-test-123" }]);
  });

  test(`macOS listens on the redirect port instead of asking for a pasted URL, and cancelling ends the flow (${lang})`, async () => {
    const redirect = `http://localhost:${port}/oauth2callback`;
    const authUrl = `https://accounts.google.com/o/oauth2/v2/auth?redirect_uri=${encodeURIComponent(redirect)}&state=st`;
    const flow = (state: string) => ({ id: "a1", runtime: "agy", provider: "google", state, kind: "manual_code", authUrl,
      prompt: "Paste the authorization code", createdAt: created, expiresAt: soon });
    let cancelled = false;
    const app = await openConsole({ entry: "../App.tsx", lang, now: RECORDED, routes: {
      ...statusRoutes(() => ({ loggedIn: false, email: "" })),
      [`POST ${GUARDIANS}/v1/auth/flows`]: { status: 201, body: flow("pending") },
      [`GET ${GUARDIANS}/v1/auth/flows/a1`]: () => ({ body: flow(cancelled ? "cancelled" : "pending") }),
      [`DELETE ${GUARDIANS}/v1/auth/flows/a1`]: () => {
        cancelled = true;
        return { body: flow("cancelled") };
      },
    } });
    await runtime(app);
    await app.press("id:agy-signin-guardians");
    await app.waitFor("id:auth-catcher-listening");
    expect(app.shows(`text:${zh ? `正在本机 127.0.0.1:${port} 等待浏览器回调，登录后会自动完成。` : `Waiting on 127.0.0.1:${port} for the browser; the sign-in completes on its own.`}`)).toBe(true);
    expect(app.shows("id:auth-paste")).toBe(false);
    expect(app.openedUrls()).toContain(authUrl);
    expect(posted(app, `${GUARDIANS}/v1/auth/flows`)).toEqual([{ runtime: "agy", provider: "google" }]);
    await app.press("id:auth-cancel");
    await app.waitFor("id:auth-sheet", { state: "gone" });
    expect(cancelled).toBe(true);
  });

  test(`a busy callback port on macOS falls back to pasting the callback URL (${lang})`, async () => {
    const busy = port + 1;
    const holder = { id: "a2", runtime: "agy", provider: "google", state: "pending", kind: "manual_code", prompt: "",
      authUrl: `https://accounts.google.com/o/oauth2/v2/auth?redirect_uri=${encodeURIComponent(`http://localhost:${busy}/oauth2callback`)}&state=h`, createdAt: created, expiresAt: soon };
    const loopback = (state: string) => ({ id: "f2", runtime: "omp", provider: "openai", state, kind: "oauth_loopback", createdAt: created, expiresAt: soon,
      authUrl: `https://auth.openai.com/oauth/authorize?redirect_uri=${encodeURIComponent(`http://localhost:${busy}/auth/callback`)}&state=s2` });
    const app = await openConsole({ entry: "../App.tsx", lang, now: RECORDED, routes: {
      ...statusRoutes(() => ({ loggedIn: false, email: "" })),
      [`POST ${GUARDIANS}/v1/auth/flows`]: { status: 201, body: holder },
      [`DELETE ${GUARDIANS}/v1/auth/flows/a2`]: { body: { ...holder, state: "cancelled" } },
      [`GET ${GUARDIANS}/v1/auth/flows/a2`]: { body: holder },
      [`POST ${COUNCIL}/v1/auth/flows`]: { status: 201, body: loopback("pending") },
      [`GET ${COUNCIL}/v1/auth/flows/f2`]: { body: loopback("pending") },
      [`DELETE ${COUNCIL}/v1/auth/flows/f2`]: { body: loopback("cancelled") },
    } });
    await runtime(app);
    await app.press("id:agy-signin-guardians");
    await app.waitFor("id:auth-catcher-listening");
    await app.back();
    await app.press("id:omp-connect-council");
    await app.press("id:connect-oauth-openai");
    await app.waitFor("id:auth-catcher-busy");
    expect(app.shows(`text:${zh ? `本机端口 ${busy} 已被占用，无法自动接收回调。登录后把浏览器地址栏里的完整 URL 粘贴到下面。`
      : `Port ${busy} is in use on this Mac, so the callback cannot be caught. After signing in, paste the full URL from the browser's address bar below.`}`)).toBe(true);
    expect(app.shows("id:auth-paste")).toBe(true);
    await app.press("id:auth-cancel");
    await app.waitFor("id:auth-sheet", { state: "gone" });
    expect(app.requests().some(r => r.method === "DELETE" && r.url === `${COUNCIL}/v1/auth/flows/f2`)).toBe(true);
    await app.press("id:agy-signin-guardians");
    await app.waitFor("id:auth-cancel");
    await app.press("id:auth-cancel");
    await app.waitFor("id:auth-sheet", { state: "gone" });
  });

  test(`device codes poll to completion and risk prompts need an acknowledgement (${lang})`, async () => {
    const device = (state: string) => ({ id: "d1", runtime: "omp", provider: "anthropic", state, kind: "device_code",
      verificationUri: "https://github.com/login/device", userCode: "ABCD-1234", prompt: "Enter code ABCD-1234", createdAt: created, expiresAt: soon });
    const risk = (state: string) => ({ id: "r1", runtime: "omp", provider: "openai", state, kind: "risk_ack",
      prompt: "Using this provider is at your own risk. Type yes to continue", createdAt: created, expiresAt: soon });
    let polls = 0;
    const app = await openConsole({ entry: "../App.tsx", lang, now: RECORDED, routes: {
      ...statusRoutes(() => ({ loggedIn: true, email: "op@example.com" })),
      [`POST ${COUNCIL}/v1/auth/flows`]: ({ body }) => ({ status: 201, body: JSON.parse(body!).provider === "anthropic" ? device("pending") : risk("pending") }),
      [`GET ${COUNCIL}/v1/auth/flows/d1`]: () => ({ body: device(++polls > 1 ? "succeeded" : "pending") }),
      [`GET ${COUNCIL}/v1/auth/flows/r1`]: { body: risk("pending") },
      [`POST ${COUNCIL}/v1/auth/flows/r1/input`]: { status: 202, body: risk("succeeded") },
    } });
    await runtime(app);
    await app.press("id:omp-relogin-anthropic");
    await app.waitFor("id:auth-user-code");
    expect(app.shows("text:ABCD-1234")).toBe(true);
    expect(app.openedUrls()).toContain("https://github.com/login/device");
    await app.press("id:auth-copy-code");
    expect(app.clipboard()).toBe("ABCD-1234");
    await app.waitFor(`text:${zh ? "已成功" : "Succeeded"}`, { timeout: 10000 });
    expect(polls).toBeGreaterThan(1);
    await app.press("id:auth-close");

    await app.press("id:omp-connect-council");
    await app.press("id:connect-oauth-openai");
    await app.waitFor("id:auth-ack");
    expect(app.shows(`text:${zh ? "需要确认风险" : "Risk acknowledgement required"}`)).toBe(true);
    await app.press("id:auth-ack");
    await app.waitFor(`text:${zh ? "已成功" : "Succeeded"}`);
    expect(posted(app, `${COUNCIL}/v1/auth/flows/r1/input`)).toEqual([{ value: "yes" }]);
  });
}
