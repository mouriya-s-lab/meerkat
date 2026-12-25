import { expect, test } from "nsh/test";
import basesUrl from "../ext/meerkat-native/tests/fixtures/responses/guardians-bases.json?url";
import { GUARDIANS, openConsole, RECORDED, text } from "./harness";

type BaseRow = {
  id: string;
  guardian: string;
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
    baseCommit?: string;
    headCommit?: string;
    commitsBehind: number;
    changedFiles: number;
    synced: boolean;
    diverged: boolean;
  };
  reload?: {
    baseReadBytes: number;
    baseContextTokens?: number;
    forkSamples: number;
    avgReloadRatio: number;
    maxReloadRatio: number;
  };
  forkDegraded?: boolean;
  lastWarm?: { at: string; outcome: string; error?: string | null };
};

for (const lang of ["zh", "en"] as const) {
  const zh = lang === "zh";

  test(`incremental freshness suppresses BaseStale while rewarm_recommended and stale alert with reload metrics (${lang})`, async () => {
    const fixture: BaseRow[] = JSON.parse(await text(basesUrl));
    const incBase: BaseRow = {
      ...fixture[0],
      id: "inc-base",
      repo: "mouriya-s-lab/inc-repo",
      model: "provider/inc-model",
      freshness: "incremental",
      stale: false,
      staleReason: "branch main moved 1111111 -> 2222222",
      delta: {
        baseCommit: "1111111aaaa",
        headCommit: "2222222bbbb",
        commitsBehind: 3,
        changedFiles: 4,
        synced: true,
        diverged: false,
      },
      reload: {
        baseReadBytes: 16384,
        baseContextTokens: 4200,
        forkSamples: 2,
        avgReloadRatio: 0.12,
        maxReloadRatio: 0.18,
      },
    };
    const recBase: BaseRow = {
      ...fixture[1],
      id: "rec-base",
      repo: "mouriya-s-lab/rec-repo",
      model: "provider/rec-model",
      freshness: "rewarm_recommended",
      stale: true,
      staleReason: "reload ratio 42% >= 35%",
      delta: {
        baseCommit: "3333333cccc",
        headCommit: "4444444dddd",
        commitsBehind: 6,
        changedFiles: 9,
        synced: true,
        diverged: false,
      },
      reload: {
        baseReadBytes: 20480,
        baseContextTokens: 5100,
        forkSamples: 5,
        avgReloadRatio: 0.42,
        maxReloadRatio: 0.55,
      },
    };
    const staleBase: BaseRow = {
      ...fixture[1],
      id: "stale-base",
      repo: "mouriya-s-lab/stale-repo",
      model: "provider/stale-model",
      freshness: "stale",
      stale: true,
      staleReason: "branch main diverged",
      delta: {
        baseCommit: "5555555eeee",
        headCommit: "6666666ffff",
        commitsBehind: 0,
        changedFiles: 0,
        synced: true,
        diverged: true,
      },
      reload: {
        baseReadBytes: 0,
        baseContextTokens: 0,
        forkSamples: 0,
        avgReloadRatio: 0,
        maxReloadRatio: 0,
      },
    };

    const app = await openConsole({
      entry: "../App.tsx",
      lang,
      now: RECORDED,
      routes: {
        [`GET ${GUARDIANS}/v1/bases`]: { body: [incBase, recBase, staleBase] },
      },
    });

    await app.waitFor("id:nav-overview");
    await app.waitFor(
      `text:${zh ? "基座 rec-repo · rec-model 建议重热" : "Base rec-repo · rec-model: rewarm recommended"}`,
    );
    await app.waitFor(`text:reload ratio 42% >= 35%`);
    await app.waitFor(`text:${zh ? "基座 stale-repo · stale-model 过期" : "Base stale-repo · stale-model is stale"}`);
    await app.waitFor(`text:branch main diverged`);
    const overviewTexts = app.texts();
    expect(overviewTexts.some(t => t.includes("inc-repo · inc-model"))).toBe(false);
    expect(overviewTexts.some(t => t.includes("NaN"))).toBe(false);

    await app.press("id:nav-runtime");
    await app.waitFor("id:freshness-inc-base");
    expect(app.shows(`id:freshness-inc-base >> text:${zh ? "增量滞后" : "Incremental"}`)).toBe(true);
    expect(
      app.shows(`id:delta-inc-base >> text:${zh ? "滞后 3 提交 · 4 文件" : "3 commits behind · 4 files"}`),
    ).toBe(true);
    expect(app.shows("id:reload-inc-base >> text:12%")).toBe(true);

    expect(app.shows(`id:freshness-rec-base >> text:${zh ? "建议重热" : "Rewarm recommended"}`)).toBe(true);
    expect(app.shows("id:reload-rec-base >> text:42%")).toBe(true);
    expect(app.shows(`id:freshness-stale-base >> text:${zh ? "过期" : "Stale"}`)).toBe(true);
    expect(app.shows("id:reload-stale-base >> text:—")).toBe(true);

    await app.press("id:base-inc-base");
    await app.waitFor("id:inspector-freshness-inc-base");
    expect(
      app.shows(`id:inspector-freshness-inc-base >> text:${zh ? "就绪 · 增量滞后" : "Ready · incremental"}`),
    ).toBe(true);
    expect(
      app.shows(
        `id:inspector-delta-inc-base >> text:${zh ? "滞后 3 提交 · 4 文件 · 1111111 → 2222222" : "3 commits behind · 4 files · 1111111 → 2222222"}`,
      ),
    ).toBe(true);
    expect(
      app.shows(
        `id:inspector-reload-inc-base >> text:${zh ? "基座 16.0 KB（4,200 tokens） · 均值 12% · 峰值 18%（2 次分叉）" : "base 16.0 KB (4,200 tokens) · avg 12% · max 18% (2 forks)"}`,
      ),
    ).toBe(true);
    expect(
      app.shows(`id:inspector-stale-reason-inc-base >> text:${zh ? "增量滞后" : "Incremental"}`),
    ).toBe(true);
    expect(
      app.shows(`id:inspector-stale-reason-inc-base >> text:${zh ? "过期" : "Stale"}`),
    ).toBe(false);
    expect(
      app.shows("id:inspector-stale-reason-inc-base >> text:branch main moved 1111111 -> 2222222"),
    ).toBe(true);
    expect(app.shows("id:nav-runtime >> text:2")).toBe(true);

    await app.press("id:base-stale-base");
    await app.waitFor("id:inspector-reload-stale-base");
    expect(
      app.shows(`id:inspector-reload-stale-base >> text:${zh ? "暂无重读样本" : "No reload samples yet"}`),
    ).toBe(true);
    expect(app.shows("id:inspector-stale-reason-stale-base >> text:branch main diverged")).toBe(true);
    expect(app.shows("id:inspector-rewarm-stale-base")).toBe(true);
    expect(app.texts().some(t => t.includes("NaN"))).toBe(false);
  });

  test(`legacy base payload without freshness fields preserves stale alerts and rewarm failure (${lang})`, async () => {
    const fixture: BaseRow[] = JSON.parse(await text(basesUrl));
    const legacy = fixture.map((b, i) =>
      i === 0
        ? { ...b, lastWarm: { at: "2026-11-07T11:00:00Z", outcome: "failed", error: "warm boom" } }
        : b,
    );
    const app = await openConsole({
      entry: "../App.tsx",
      lang,
      now: RECORDED,
      routes: {
        [`GET ${GUARDIANS}/v1/bases`]: { body: legacy },
      },
    });
    await app.waitFor("id:nav-overview");
    await app.waitFor(`text:${zh ? "2/2 就绪 · 1 过期" : "2/2 ready · 1 stale"}`);
    await app.waitFor(`text:warm boom`);
    await app.waitFor(`text:branch main moved 7156752 -> f781a92`);
  });
}
