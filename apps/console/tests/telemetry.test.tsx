import { expect, test } from "nsh/test";
import basesUrl from "../ext/meerkat-native/tests/fixtures/responses/guardians-bases.json?url";
import sessionsUrl from "../ext/meerkat-native/tests/fixtures/responses/guardians-sessions.json?url";
import { AGENDA, COUNCIL, GUARDIANS, openConsole, RECORDED, text } from "./harness";

type Base = { id: string; session: string | null };
type Session = { id: string; parent: string | null; startedAt: string; usage?: unknown };

const failed = `${AGENDA}#86`;
const usage = { inputTokens: 200, cacheReadTokens: 1500, cacheWriteTokens: 300, cacheHitRatio: 0.75 };

for (const lang of ["zh", "en"] as const) {
  const zh = lang === "zh";

  test(`cache hit badges on sessions and base cards, and a degraded fork (${lang})`, async () => {
    const bases: Base[] = JSON.parse(await text(basesUrl));
    const sessions: Session[] = JSON.parse(await text(sessionsUrl));
    const fork = sessions.filter(s => bases.some(b => b.session && b.session === s.parent))
      .sort((a, b) => Date.parse(b.startedAt) - Date.parse(a.startedAt))[0];
    const base = bases.find(b => b.session === fork.parent)!;
    fork.usage = usage;
    const app = await openConsole({ entry: "../App.tsx", lang, now: RECORDED, routes: {
      [`GET ${GUARDIANS}/v1/bases`]: { body: bases.map(b => b.id === base.id ? { ...b, forkDegraded: true } : b) },
      [`GET ${GUARDIANS}/v1/sessions?limit=200`]: { body: sessions },
    } });
    await app.waitFor("id:nav-sessions");
    await app.press("id:nav-sessions");
    await app.waitFor(`id:cache-hit-guardians-${fork.id}`);
    expect(app.accessibility(`id:cache-hit-guardians-${fork.id}`)?.name).toBe(`${zh ? "缓存命中" : "Cache hit"} 75%`);
    expect(app.texts()).toContain(zh ? "缓存命中" : "Cache hit");
    await app.press(`id:session-guardians-${fork.id}`);
    await app.waitFor(`text:${zh ? "75% · 缓存读 1,500 · 缓存写 300 · 未缓存输入 200" : "75% · cache read 1,500 · cache write 300 · uncached input 200"}`);

    await app.press("id:nav-runtime");
    await app.waitFor(`id:cache-hit-${base.id}`);
    expect(app.accessibility(`id:cache-hit-${base.id}`)?.name).toBe(`${zh ? "缓存命中" : "Cache hit"} 75%`);
    expect(app.shows(`id:fork-degraded-${base.id} >> text:${zh ? "分叉降级" : "Fork degraded"}`)).toBe(true);

    await app.press("id:nav-overview");
    await app.waitUntil(() => app.texts().some(line => zh ? /^基座 .+ 分叉降级$/.test(line) : /^Base .+: fork degraded$/.test(line)));
  });

  test(`queue rebuild from the issues toolbar and the palette, and panel retry with a 409 (${lang})`, async () => {
    let rebuilds = 0;
    let retries = 0;
    const queue = [{ ref: failed, agenda: null, kind: "Agenda", status: null, blockedBy: [], state: "failed", notes: ["panel failed: session timeout"], panel: null }];
    const app = await openConsole({ entry: "../App.tsx", lang, now: RECORDED, routes: {
      [`GET ${COUNCIL}/v1/queue`]: { body: queue },
      [`POST ${COUNCIL}/v1/queue/rebuild`]: () => ++rebuilds === 1
        ? { status: 401, body: { error: "unauthorized", message: "missing or invalid operator token" } }
        : { status: 202, body: { rebuild: "accepted" } },
      [`POST ${COUNCIL}/v1/queue/86/retry`]: () => ++retries === 1
        ? { status: 409, body: { error: "conflict", message: "a panel is already running for this issue" } }
        : { status: 202, body: { retry: "accepted", issue: failed } },
    } });
    const queueLoads = () => app.requests().filter(r => r.method === "GET" && r.url === `${COUNCIL}/v1/queue`).length;

    const retry = `id:need-retry-panel-${failed}`;
    await app.waitFor(retry);
    await app.press(retry);
    await app.waitFor(`text:${zh ? "议会拒绝：a panel is already running for this issue" : "The council refused: a panel is already running for this issue"}`);
    const beforeRetry = queueLoads();
    await app.press(retry);
    await app.waitFor(`text:${zh ? "议会已接受重新审议" : "The council accepted the panel retry"}`);
    expect(retries).toBe(2);
    expect(queueLoads()).toBe(beforeRetry + 1);

    await app.press("id:nav-issues");
    await app.waitFor("id:rebuild-queue");
    expect(app.accessibility("id:rebuild-queue")?.name).toBe(zh ? "重建队列" : "Rebuild Queue");
    await app.press("id:rebuild-queue");
    await app.waitFor(`text:${zh ? "守护进程拒绝了操作员令牌（HTTP 401）。macOS 上请设置 MEERKAT_AUTH_TOKEN；网页版由 Caddy 注入。"
      : "The daemon refused the operator token (HTTP 401). On macOS set MEERKAT_AUTH_TOKEN; on the web Caddy injects it."}`);
    const beforeRebuild = queueLoads();
    await app.keyboard.press("mod+k");
    await app.waitFor("id:palette");
    await app.type("id:palette", zh ? "重建" : "Rebuild");
    await app.press(`id:palette >> text:${zh ? "重建队列" : "Rebuild Queue"}`);
    await app.waitFor(`text:${zh ? "议会已接受重建队列" : "The council accepted the queue rebuild"}`);
    expect(rebuilds).toBe(2);
    expect(queueLoads()).toBe(beforeRebuild + 1);

    await app.press(`label:notes export：导出全部笔记`);
    await app.waitFor(`id:retry-panel-${failed}`);
    await app.press(`id:retry-panel-${failed}`);
    await app.waitUntil(() => retries === 3);
    await app.waitFor(`id:inspector-${failed} >> text:${zh ? "议会已接受重新审议" : "The council accepted the panel retry"}`);
  });
}
