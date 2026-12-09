import { describe, expect, test } from "nsh/test";
import { GITHUB, openConsole } from "./tests/harness";

const TITLES = {
  en: ["Overview", "Issues", "Implementations", "Sessions", "Runtime", "Settings"],
  zh: ["概览", "议题", "实现", "会话", "运行状况", "设置"],
} as const;

const IDS = ["overview", "issues", "implementations", "sessions", "runtime", "settings"] as const;

for (const lang of ["en", "zh"] as const) {
  describe(`the shell in ${lang}`, () => {
    test("the sidebar opens each of the six pages", async () => {
      const app = await openConsole({ lang });
      await app.waitFor("id:sidebar");
      for (const [i, id] of IDS.entries()) {
        await app.press(`id:nav-${id}`);
        await app.waitFor(`id:page-${id}`);
        expect(app.shows(`text:${TITLES[lang][i]}`)).toBe(true);
      }
    });

    test("the footer shows both programs and the GitHub allowance", async () => {
      const app = await openConsole({ lang });
      await app.waitFor("id:rate");
      expect(app.texts().some((t) => /^\d{1,3}(,\d{3})* \/ \d{1,3}(,\d{3})*$/.test(t))).toBe(true);
      expect(app.texts()).toContain(lang === "zh" ? "议会" : "Council");
      expect(app.texts()).toContain(lang === "zh" ? "守护" : "Guardians");
    });
  });
}

test("the console reads the Project through the stubbed GitHub API", async () => {
  const app = await openConsole();
  await app.waitFor("id:sidebar");
  await app.waitUntil(() => app.requests().some((r) => r.method === "POST" && r.url === `${GITHUB}/graphql`));
});

test("mod+1 to mod+6 and mod+, switch pages", async () => {
  const app = await openConsole();
  await app.waitFor("id:sidebar");
  for (const [i, id] of IDS.entries()) {
    await app.keyboard.press(`mod+${i + 1}`);
    await app.waitFor(`id:page-${id}`);
  }
  await app.keyboard.press("mod+1");
  await app.waitFor("id:page-overview");
  await app.keyboard.press("mod+,");
  await app.waitFor("id:page-settings");
});

test("mod+k offers all six pages and opens the one chosen", async () => {
  const app = await openConsole();
  await app.waitFor("id:sidebar");
  await app.keyboard.press("mod+k");
  await app.waitFor("id:palette");
  for (const title of TITLES.en) expect(app.shows(`text:Go to ${title}`)).toBe(true);
  expect(app.shows("text:Refresh now")).toBe(true);
  expect(app.shows("text:Interface language: 中文")).toBe(true);
  await app.press("text:Go to Implementations");
  await app.waitFor("id:page-implementations");
  expect(app.shows("id:palette")).toBe(false);
});

test("the language action switches the interface to Chinese", async () => {
  const app = await openConsole();
  await app.waitFor("id:sidebar");
  await app.keyboard.press("mod+k");
  await app.waitFor("id:palette");
  await app.press("text:Interface language: 中文");
  await app.waitFor("text:概览");
});

test("a narrow window trades the sidebar for tabs", async () => {
  const app = await openConsole({ width: 800 });
  await app.waitFor("id:tab-overview");
  expect(app.shows("id:sidebar")).toBe(false);
  await app.press("id:tab-runtime");
  await app.waitFor("id:page-runtime");
});
