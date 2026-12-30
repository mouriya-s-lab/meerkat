import { expect, test } from "nsh/test";
import prewarmsUrl from "../ext/meerkat-native/tests/fixtures/responses/qa-prewarms.json?url";
import sessionsUrl from "../ext/meerkat-native/tests/fixtures/responses/qa-sessions.json?url";
import { AGENDA, COUNCIL, openConsole, QA, RECORDED, text } from "./harness";

type Prewarm = { id: string; session: string | null };
type Session = { id: string; parent: string | null; startedAt: string; usage?: unknown };

const failed = `${AGENDA}#86`;
const usage = { inputTokens: 200, cacheReadTokens: 1500, cacheWriteTokens: 300, cacheHitRatio: 0.75 };

for (const lang of ["zh", "en"] as const) {
  const zh = lang === "zh";

  test(`cache hit badges on sessions and prewarm cards, and summary fallback (${lang})`, async () => {
    const prewarms: Prewarm[] = JSON.parse(await text(prewarmsUrl));
    const sessions: Session[] = JSON.parse(await text(sessionsUrl));
    const fork = sessions.filter(s => prewarms.some(p => p.session && p.session === s.parent))
      .sort((a, b) => Date.parse(b.startedAt) - Date.parse(a.startedAt))[0];
    const prewarm = prewarms.find(p => p.session === fork.parent)!;
    fork.usage = usage;
    const app = await openConsole({ entry: "../App.tsx", lang, now: RECORDED, routes: {
      [`GET ${QA}/v1/prewarms`]: { body: prewarms.map(p => p.id === prewarm.id ? { ...p, summaryFallback: true } : p) },
      [`GET ${QA}/v1/sessions?limit=200`]: { body: sessions },
    } });
    await app.waitFor("id:nav-sessions");
    await app.press("id:nav-sessions");
    await app.waitFor(`id:cache-hit-qa-${fork.id}`);
    expect(app.accessibility(`id:cache-hit-qa-${fork.id}`)?.name).toBe(`${zh ? "缓存命中" : "Cache hit"} 75%`);
    expect(app.texts()).toContain(zh ? "缓存命中" : "Cache hit");
    await app.press(`id:session-qa-${fork.id}`);
    await app.waitFor(`text:${zh ? "75% · 缓存读 1,500 · 缓存写 300 · 未缓存输入 200" : "75% · cache read 1,500 · cache write 300 · uncached input 200"}`);

    await app.press("id:nav-runtime");
    await app.waitFor(`id:cache-hit-${prewarm.id}`);
    expect(app.accessibility(`id:cache-hit-${prewarm.id}`)?.name).toBe(`${zh ? "缓存命中" : "Cache hit"} 75%`);
    expect(app.shows(`id:summary-fallback-${prewarm.id} >> text:${zh ? "摘要回退" : "Summary fallback"}`)).toBe(true);

    await app.press("id:nav-overview");
    await app.waitUntil(() => app.texts().some(line => zh ? /^预热会话 .+ 摘要回退$/.test(line) : /^Prewarm .+: summary fallback$/.test(line)));
  });

  test(`queue rebuild from the issues toolbar and the palette, and review retry with a 409 (${lang})`, async () => {
    let rebuilds = 0;
    let retries = 0;
    const queue = [{ ref: failed, agenda: null, kind: "Proposal", status: null, blockedBy: [], state: "failed", notes: ["review failed: session timeout"], review: null }];
    const app = await openConsole({ entry: "../App.tsx", lang, now: RECORDED, routes: {
      [`GET ${COUNCIL}/v1/queue`]: { body: queue },
      [`POST ${COUNCIL}/v1/queue/rebuild`]: () => ++rebuilds === 1
        ? { status: 401, body: { error: "unauthorized", message: "missing or invalid operator token" } }
        : { status: 202, body: { rebuild: "accepted" } },
      [`POST ${COUNCIL}/v1/queue/86/retry`]: () => ++retries === 1
        ? { status: 409, body: { error: "conflict", message: "a review is already running for this issue" } }
        : { status: 202, body: { retry: "accepted", issue: failed } },
    } });
    const queueLoads = () => app.requests().filter(r => r.method === "GET" && r.url === `${COUNCIL}/v1/queue`).length;

    const retry = `id:need-retry-review-${failed}`;
    await app.waitFor(retry);
    await app.press(retry);
    await app.waitFor(`text:${zh ? "议会拒绝：a review is already running for this issue" : "The council refused: a review is already running for this issue"}`);
    const beforeRetry = queueLoads();
    await app.press(retry);
    await app.waitFor(`text:${zh ? "议会已接受重试评审" : "The council accepted the review retry"}`);
    expect(retries).toBe(2);
    expect(queueLoads()).toBe(beforeRetry + 1);

    await app.press("id:nav-issues");
    await app.waitFor("id:rebuild-queue");
    expect(app.accessibility("id:rebuild-queue")?.name).toBe(zh ? "重建队列" : "Rebuild Queue");
    await app.press("id:rebuild-queue");
    await app.waitFor(`text:${zh ? "服务拒绝了操作员令牌（HTTP 401）。macOS 上请设置 MEERKAT_AUTH_TOKEN；网页版由 Caddy 注入。"
      : "The service refused the operator token (HTTP 401). On macOS set MEERKAT_AUTH_TOKEN; on the web Caddy injects it."}`);
    const beforeRebuild = queueLoads();
    await app.keyboard.press("mod+k");
    await app.waitFor("id:palette");
    await app.type("id:palette", zh ? "重建" : "Rebuild");
    await app.press(`id:palette >> text:${zh ? "重建队列" : "Rebuild Queue"}`);
    await app.waitFor(`text:${zh ? "议会已接受重建队列" : "The council accepted the queue rebuild"}`);
    expect(rebuilds).toBe(2);
    expect(queueLoads()).toBe(beforeRebuild + 1);

    await app.press(`label:notes export：导出全部笔记`);
    await app.waitFor(`id:retry-review-${failed}`);
    await app.press(`id:retry-review-${failed}`);
    await app.waitUntil(() => retries === 3);
    await app.waitFor(`id:inspector-${failed} >> text:${zh ? "议会已接受重试评审" : "The council accepted the review retry"}`);
  });
}
