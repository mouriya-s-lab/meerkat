import { expect, test } from "nsh/test";
import prewarmsUrl from "../ext/meerkat-native/tests/fixtures/responses/qa-prewarms.json?url";
import { openConsole, QA, RECORDED, text } from "./harness";

type PrewarmRow = {
  id: string;
  agent: string;
  repo: string;
  model: string;
  state: string;
  session: string | null;
  warmedAt: string | null;
  error: string | null;
  stale: boolean;
  staleReason: string;
  freshness?: string;
  delta?: {
    prewarmCommit?: string;
    headCommit?: string;
    commitsBehind: number;
    changedFiles: number;
    synced: boolean;
    diverged: boolean;
  };
  forkRead?: {
    prewarmReadBytes: number;
    prewarmContextTokens?: number;
    forkSamples: number;
    avgForkReadRatio: number;
    maxForkReadRatio: number;
  };
  summaryFallback?: boolean;
  lastWarm?: { at: string; outcome: string; error?: string | null };
};

for (const lang of ["zh", "en"] as const) {
  const zh = lang === "zh";

  test(`incremental freshness suppresses PrewarmStale while rewarm_recommended and stale alert with fork read metrics (${lang})`, async () => {
    const fixture: PrewarmRow[] = JSON.parse(await text(prewarmsUrl));
    const incPrewarm: PrewarmRow = {
      ...fixture[0],
      id: "inc-prewarm",
      repo: "mouriya-s-lab/inc-repo",
      model: "provider/inc-model",
      freshness: "incremental",
      stale: false,
      staleReason: "branch main moved 1111111 -> 2222222",
      delta: {
        prewarmCommit: "1111111aaaa",
        headCommit: "2222222bbbb",
        commitsBehind: 3,
        changedFiles: 4,
        synced: true,
        diverged: false,
      },
      forkRead: {
        prewarmReadBytes: 16384,
        prewarmContextTokens: 4200,
        forkSamples: 2,
        avgForkReadRatio: 0.12,
        maxForkReadRatio: 0.18,
      },
    };
    const recPrewarm: PrewarmRow = {
      ...fixture[1],
      id: "rec-prewarm",
      repo: "mouriya-s-lab/rec-repo",
      model: "provider/rec-model",
      freshness: "rewarm_recommended",
      stale: true,
      staleReason: "fork read ratio 42% >= 35%",
      delta: {
        prewarmCommit: "3333333cccc",
        headCommit: "4444444dddd",
        commitsBehind: 6,
        changedFiles: 9,
        synced: true,
        diverged: false,
      },
      forkRead: {
        prewarmReadBytes: 20480,
        prewarmContextTokens: 5100,
        forkSamples: 5,
        avgForkReadRatio: 0.42,
        maxForkReadRatio: 0.55,
      },
    };
    const stalePrewarm: PrewarmRow = {
      ...fixture[1],
      id: "stale-prewarm",
      repo: "mouriya-s-lab/stale-repo",
      model: "provider/stale-model",
      freshness: "stale",
      stale: true,
      staleReason: "branch main diverged",
      delta: {
        prewarmCommit: "5555555eeee",
        headCommit: "6666666ffff",
        commitsBehind: 0,
        changedFiles: 0,
        synced: true,
        diverged: true,
      },
      forkRead: {
        prewarmReadBytes: 0,
        prewarmContextTokens: 0,
        forkSamples: 0,
        avgForkReadRatio: 0,
        maxForkReadRatio: 0,
      },
    };

    const app = await openConsole({
      entry: "../App.tsx",
      lang,
      now: RECORDED,
      routes: {
        [`GET ${QA}/v1/prewarms`]: { body: [incPrewarm, recPrewarm, stalePrewarm] },
      },
    });

    await app.waitFor("id:nav-overview");
    await app.waitFor(
      `text:${zh ? "预热会话 rec-repo · rec-model 建议重新预热" : "Prewarm rec-repo · rec-model: rewarm recommended"}`,
    );
    await app.waitFor(`text:fork read ratio 42% >= 35%`);
    await app.waitFor(`text:${zh ? "预热会话 stale-repo · stale-model 过期" : "Prewarm stale-repo · stale-model is stale"}`);
    await app.waitFor(`text:branch main diverged`);
    const overviewTexts = app.texts();
    expect(overviewTexts.some(t => t.includes("inc-repo · inc-model"))).toBe(false);
    expect(overviewTexts.some(t => t.includes("NaN"))).toBe(false);

    await app.press("id:nav-runtime");
    await app.waitFor("id:freshness-inc-prewarm");
    expect(app.shows(`id:freshness-inc-prewarm >> text:${zh ? "增量同步" : "Incremental"}`)).toBe(true);
    expect(
      app.shows(`id:delta-inc-prewarm >> text:${zh ? "滞后 3 提交 · 4 文件" : "3 commits behind · 4 files"}`),
    ).toBe(true);
    expect(app.shows("id:fork-read-inc-prewarm >> text:12%")).toBe(true);

    expect(app.shows(`id:freshness-rec-prewarm >> text:${zh ? "建议重新预热" : "Rewarm recommended"}`)).toBe(true);
    expect(app.shows("id:fork-read-rec-prewarm >> text:42%")).toBe(true);
    expect(app.shows(`id:freshness-stale-prewarm >> text:${zh ? "过期" : "Stale"}`)).toBe(true);
    expect(app.shows("id:fork-read-stale-prewarm >> text:—")).toBe(true);

    await app.press("id:prewarm-inc-prewarm");
    await app.waitFor("id:inspector-freshness-inc-prewarm");
    expect(
      app.shows(`id:inspector-freshness-inc-prewarm >> text:${zh ? "就绪 · 增量同步" : "Ready · incremental"}`),
    ).toBe(true);
    expect(
      app.shows(
        `id:inspector-delta-inc-prewarm >> text:${zh ? "滞后 3 提交 · 4 文件 · 1111111 → 2222222" : "3 commits behind · 4 files · 1111111 → 2222222"}`,
      ),
    ).toBe(true);
    expect(
      app.shows(
        `id:inspector-fork-read-inc-prewarm >> text:${zh ? "预热 16.0 KB（4,200 tokens） · 均值 12% · 峰值 18%（2 次分叉）" : "prewarm 16.0 KB (4,200 tokens) · avg 12% · max 18% (2 forks)"}`,
      ),
    ).toBe(true);
    expect(
      app.shows(`id:inspector-stale-reason-inc-prewarm >> text:${zh ? "增量同步" : "Incremental"}`),
    ).toBe(true);
    expect(
      app.shows(`id:inspector-stale-reason-inc-prewarm >> text:${zh ? "过期" : "Stale"}`),
    ).toBe(false);
    expect(
      app.shows("id:inspector-stale-reason-inc-prewarm >> text:branch main moved 1111111 -> 2222222"),
    ).toBe(true);
    expect(app.shows("id:nav-runtime >> text:2")).toBe(true);

    await app.press("id:prewarm-stale-prewarm");
    await app.waitFor("id:inspector-fork-read-stale-prewarm");
    expect(
      app.shows(`id:inspector-fork-read-stale-prewarm >> text:${zh ? "暂无分叉补读样本" : "No fork read samples yet"}`),
    ).toBe(true);
    expect(app.shows("id:inspector-stale-reason-stale-prewarm >> text:branch main diverged")).toBe(true);
    expect(app.shows("id:inspector-rewarm-stale-prewarm")).toBe(true);
    expect(app.texts().some(t => t.includes("NaN"))).toBe(false);
  });

  test(`prewarm payload without freshness fields preserves stale alerts and rewarm failure (${lang})`, async () => {
    const fixture: PrewarmRow[] = JSON.parse(await text(prewarmsUrl));
    const minimal = fixture.map((p, i) =>
      i === 0
        ? { ...p, lastWarm: { at: "2026-11-07T11:00:00Z", outcome: "failed", error: "warm boom" } }
        : p,
    );
    const app = await openConsole({
      entry: "../App.tsx",
      lang,
      now: RECORDED,
      routes: {
        [`GET ${QA}/v1/prewarms`]: { body: minimal },
      },
    });
    await app.waitFor("id:nav-overview");
    await app.waitFor(`text:${zh ? "2/2 就绪 · 1 过期" : "2/2 ready · 1 stale"}`);
    await app.waitFor(`text:warm boom`);
    await app.waitFor(`text:branch main moved 7156752 -> f781a92`);
  });
}
