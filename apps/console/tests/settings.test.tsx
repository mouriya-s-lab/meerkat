import { describe, expect, test, type App } from "nsh/test";
import { AGENDA, COUNCIL, DISPATCH, GITHUB, GUARDIANS, openConsole, text, type Routes } from "./harness";
import treeUrl from "../ext/meerkat-native/tests/fixtures/settings/tree.json?url";
import blobsUrl from "../ext/meerkat-native/tests/fixtures/settings/blobs.json?url";
import passUrl from "../ext/meerkat-native/tests/fixtures/settings/check-pass.json?url";
import failUrl from "../ext/meerkat-native/tests/fixtures/settings/check-council-fail.json?url";
import createdUrl from "../ext/meerkat-native/tests/fixtures/settings/put-created.json?url";
import conflictUrl from "../ext/meerkat-native/tests/fixtures/settings/put-conflict.json?url";

const repo = `${GITHUB}/repos/${AGENDA}`;
const council = "council/council.yaml";
const consoleFile = "meerkat/meerkat.yaml";
const checkUrl = `${COUNCIL}/v1/config/check`;
const refresh = "id:field-refreshSeconds";
const panels = "id:field-maxConcurrentPanels";
const save = "id:settings-save";
const raw = `id:settings-raw-${consoleFile}`;
const mode = (value: "raw" | "form" | "diff") => `id:settings-mode-${consoleFile}-${value}`;
type Scenario = "normal" | "conflict" | "unreachable";

async function fixtures(scenario: Scenario) {
  const tree: { tree: { path: string; sha: string }[] } = JSON.parse(await text(treeUrl));
  const blobs: Record<string, { content: string }> = JSON.parse(await text(blobsUrl));
  const pass = { body: JSON.parse(await text(passUrl)) };
  const fail = { body: JSON.parse(await text(failUrl)) };
  let offline = scenario === "unreachable";
  const routes: Routes = {
    [`GET ${repo}/git/trees/*`]: { body: tree },
    [`GET ${repo}/git/blobs/*`]: ({ url }) => {
      const blob = blobs[url.slice(url.lastIndexOf("/") + 1)];
      return blob ? { body: blob } : { status: 404 };
    },
    [`POST ${checkUrl}`]: ({ body }) => {
      if (offline) {
        offline = false;
        return { status: 503 };
      }
      const { files }: { files: Record<string, string> } = JSON.parse(body!);
      return files[council].includes("maxConcurrentPanels: 0") ? fail : pass;
    },
    [`POST ${GUARDIANS}/v1/config/check`]: pass,
    [`POST ${DISPATCH}/meerkat-config/check`]: pass,
    [`PUT ${repo}/contents/*`]: scenario === "conflict"
      ? { status: 409, body: JSON.parse(await text(conflictUrl)) }
      : { status: 201, body: JSON.parse(await text(createdUrl)) },
  };
  const entry = tree.tree.find(f => f.path === consoleFile)!;
  return { routes, yaml: atob(blobs[entry.sha].content) };
}

async function setNumber(app: App, field: string, value: string) {
  await app.type(field, "");
  for (const _ of app.value(field)!) await app.keyboard.press("backspace");
  await app.type(field, value);
  expect(app.value(field)).toBe(value);
}

async function replaceRaw(app: App, value: string) {
  await app.press(mode("raw"));
  await app.type(raw, "");
  await app.keyboard.press("mod+a");
  await app.paste(raw, { text: value });
  await app.press(mode("form"));
}

for (const lang of ["en", "zh"] as const) {
  const zh = lang === "zh";
  async function settings(category: "console" | "council", scenario: Scenario = "normal") {
    const { routes, yaml } = await fixtures(scenario);
    const app = await openConsole({ entry: "../App.tsx", lang, routes, height: 3200 });
    await app.waitFor("id:nav-settings");
    await app.press("id:nav-settings");
    await app.waitFor("id:page-settings");
    const id = `id:settings-category-${category}`;
    await app.waitFor(id);
    expect(app.accessibility(id)?.name).toBe(category === "console" ? (zh ? "控制台" : "Console") : (zh ? "议会" : "Council"));
    await app.press(id);
    await app.waitFor(category === "console" ? refresh : panels);
    for (const label of zh ? ["表单设置", "变更差异", "原始源码"] : ["Form", "Diff", "Raw source"]) expect(app.texts()).toContain(label);
    return { app, yaml };
  }
  async function passes(app: App) {
    await app.waitFor(`text:${zh ? "检查通过" : "Pass"}`);
    expect(app.enabled(save)).toBe(true);
  }
  async function committed(app: App, path: string) {
    await app.press(save);
    await app.waitFor(`id:outcome-${path}`);
    expect(app.accessibility(`id:outcome-${path}`)?.name).toContain(`${zh ? "已提交" : "Committed"} · c0ffee0`);
    expect(app.texts()).toContain(zh ? "查看提交" : "Open commit");
  }

  describe(`Settings in ${lang}`, () => {
    test("form edits survive diff and are saved without dropping comments", async () => {
      const { app, yaml } = await settings("console");
      const comment = "# Keep this deployment note with the configuration";
      await replaceRaw(app, `${comment}\n${yaml}`);
      await setNumber(app, refresh, "45");
      await app.press("id:field-filters.hideDecided");
      await app.type("id:field-targets.web.council", "/web");
      await app.press(mode("diff"));
      await app.waitFor(`id:settings-diff-${consoleFile}`);
      await passes(app);
      await committed(app, consoleFile);
      const put = app.requests().find(r => r.method === "PUT" && r.url === `${repo}/contents/${consoleFile}`);
      const saved = atob(JSON.parse(put!.body!).content);
      for (const line of [comment, "refreshSeconds: 45", "hideDecided: true", "council: http://council.test/web"]) expect(saved).toContain(line);
    });

    test("a reader rejection appears inline and in the summary until corrected", async () => {
      const { app } = await settings("council");
      await setNumber(app, panels, "0");
      await app.waitFor("id:issue-maxConcurrentPanels");
      expect(app.accessibility("id:issue-maxConcurrentPanels")?.name).toContain("must be a positive integer");
      expect(app.accessibility(`id:settings-file-issues-${council}`)?.name).toContain("line 3: a panel limit of 0 stops every session");
      expect(app.enabled(save)).toBe(false);
      await setNumber(app, panels, "3");
      await passes(app);
      expect(app.shows("id:issue-maxConcurrentPanels")).toBe(false);
      await committed(app, council);
    });

    test("a 409 keeps the draft through dismissal and reload", async () => {
      const { app } = await settings("council", "conflict");
      await setNumber(app, panels, "3");
      await passes(app);
      await app.press(save);
      await app.waitFor(`id:outcome-${council}`);
      expect(app.accessibility(`id:outcome-${council}`)?.name).toContain(zh ? "冲突" : "Conflict");
      expect(app.value(panels)).toBe("3");
      expect(app.shows("id:settings-dirty-council")).toBe(true);
      const keep = `id:conflict-keep-${council}`;
      const reload = `id:conflict-reload-${council}`;
      await app.press(keep);
      expect(app.shows(keep)).toBe(false);
      expect(app.texts()).toContain(zh ? "冲突 · 已保留草稿" : "Conflict · draft kept");
      expect(app.value(panels)).toBe("3");
      await app.press(reload);
      await app.waitFor(reload, { state: "gone" });
      expect(app.value(panels)).toBe("3");
      expect(app.shows("id:settings-dirty-council")).toBe(true);
    });

    test("raw YAML changes update the form and syntax errors replace its fields", async () => {
      const { app, yaml } = await settings("console");
      await replaceRaw(app, yaml.replace(/^refreshSeconds: \d+$/m, "refreshSeconds: 75"));
      expect(app.value(refresh)).toBe("75");
      await replaceRaw(app, "refreshSeconds: [");
      expect(app.texts().some(t => t.startsWith(zh ? "无法解析：" : "Cannot parse: "))).toBe(true);
      expect(app.shows(refresh)).toBe(false);
    });

    test("retry rechecks the same draft after a transient reader outage", async () => {
      const { app } = await settings("council", "unreachable");
      await setNumber(app, panels, "3");
      await app.waitFor(`text:${zh ? "保存受阻：议会 不可达" : "Blocked: Council unreachable"}`);
      expect(app.enabled(save)).toBe(false);
      await app.press("id:settings-retry");
      await passes(app);
      const checks = app.requests().filter(r => r.method === "POST" && r.url === checkUrl);
      expect(checks).toHaveLength(2);
      expect(checks[1].body).toBe(checks[0].body);
    });

    test("agy, concurrency and multi-guardian routing fields are edited in the form", async () => {
      const { routes } = await fixtures("normal");
      const app = await openConsole({ entry: "../App.tsx", lang, routes, height: 3200 });
      const runtime = "guardians/runtime.yaml";
      const routing = "guardians/routing.yaml";
      const councilRuntime = "council/runtime.yaml";
      const field = (path: string, name: string) => `id:settings-file-${path} >> id:field-${name}`;
      await app.waitFor("id:nav-settings");
      await app.press("id:nav-settings");
      await app.waitFor("id:settings-category-guardians");
      await app.press("id:settings-category-guardians");
      await app.waitFor(field(runtime, "maxConcurrentProxies"));
      for (const label of zh ? ["最大并发代读数", "最大并发询问数", "允许摘要降级", "数据目录", "Antigravity (agy)"]
        : ["Maximum concurrent proxy reads", "Maximum concurrent queries", "Allow summary fallback", "Data directory", "Antigravity (agy)"]) {
        expect(app.shows(`id:settings-file-${runtime} >> text:${label}`)).toBe(true);
      }
      await setNumber(app, field(runtime, "maxConcurrentProxies"), "4");
      await setNumber(app, field(runtime, "maxConcurrentQueries"), "2");
      await app.type(field(runtime, "agy.dataDir"), "/var/lib/agy");
      await app.press(field(runtime, "agy.allowSummaryFallback"));

      expect(app.value(field(routing, "routes[0].guardian"))).toBe("product-opus");
      await app.type(field(routing, "routes[0].guardians"), "design-sonnet");
      await app.submit(field(routing, "routes[0].guardians"));
      await app.type(field(routing, "routes[0].guardians"), "product-opus");
      await app.submit(field(routing, "routes[0].guardians"));
      await app.waitUntil(() => app.value(field(routing, "routes[0].guardian")) === "");
      expect(app.shows(`id:settings-file-${routing} >> text:design-sonnet`)).toBe(true);
      await app.type(field(routing, "routes[1].guardian"), "-v2");
      expect(app.value(field(routing, "routes[1].guardian"))).toBe("product-opus-v2");

      await app.press("id:settings-category-council");
      await app.waitFor(field(councilRuntime, "agy.bin"));
      await app.type(field(councilRuntime, "agy.bin"), "agy");
      await setNumber(app, field(councilRuntime, "agy.readyTimeoutSeconds"), "90");
      await passes(app);
      await committed(app, councilRuntime);
      const put = (path: string) => app.requests().find(r => r.method === "PUT" && r.url === `${repo}/contents/${path}`);
      await app.waitUntil(() => [runtime, routing, councilRuntime].every(path => put(path)));
      const saved = (path: string) => atob(JSON.parse(put(path)!.body!).content);
      for (const line of ["maxConcurrentProxies: 4", "maxConcurrentQueries: 2", "dataDir: /var/lib/agy", "allowSummaryFallback: true"]) expect(saved(runtime)).toContain(line);
      const routed = saved(routing);
      expect(routed).toContain("guardians:");
      expect(routed).toContain("- design-sonnet");
      expect(routed).toContain("guardian: product-opus-v2");
      expect(routed.match(/guardian: /g)).toHaveLength(1);
      for (const line of ["agy:", "bin: agy", "readyTimeoutSeconds: 90", "executable: omp"]) expect(saved(councilRuntime)).toContain(line);
    });

    test("mod+r rechecks the same draft after a transient reader outage", async () => {
      const { app } = await settings("council", "unreachable");
      await setNumber(app, panels, "3");
      await app.waitFor(`text:${zh ? "保存受阻：议会 不可达" : "Blocked: Council unreachable"}`);
      await app.keyboard.press("mod+r");
      await passes(app);
      const checks = app.requests().filter(r => r.method === "POST" && r.url === checkUrl);
      expect(checks).toHaveLength(2);
      expect(checks[1].body).toBe(checks[0].body);
    });
  });
}
