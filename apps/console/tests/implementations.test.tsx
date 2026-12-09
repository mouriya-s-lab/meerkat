import { expect, test } from "nsh/test";
import { CODE, GITHUB, commentsRoute, detailRoutes, openConsole, stripped } from "./harness";
import project from "../ext/meerkat-native/tests/fixtures/detail/github-project-open-implementations.json?url";
import code16 from "../ext/meerkat-native/tests/fixtures/detail/code-16-comments.json?url";

for (const lang of ["en", "zh"] as const) {
  const waiting = lang === "zh" ? "等答复" : "Awaiting reply";
  test(`a finished issue loads its recorded question and answer in ${lang}`, async () => {
    const app = await openConsole({ entry: "../App.tsx", lang, routes: await detailRoutes() });
    await app.waitFor("id:nav-implementations");
    await app.press("id:nav-implementations");
    await app.waitFor(`label:${waiting}`);
    expect(app.shows("label:notes list --open")).toBe(false);
    await app.press(`label:${lang === "zh" ? "完成" : "Done"}`);
    const row = app.layout("label:notes list --open")!;
    const list = app.layout("id:impl-list")!;
    if (row.y + row.height > list.y + list.height) await app.scroll("id:impl-list", row.y - list.y - list.height / 2);
    await app.press("label:notes list --open");
    const reply = lang === "zh" ? "守护答复" : "Guardians reply";
    await app.waitFor(`text:${reply}`);
    const texts = app.texts();
    const question = texts.findIndex(t => t.startsWith("实现 `notes list --open` 时，输出里每条便签的编号"));
    const answer = texts.findIndex(t => t.startsWith("应沿用便签在全部便签中的原编号，不在过滤结果里从 1 重新编号。"));
    expect(question).toBeGreaterThanOrEqual(0);
    expect(texts.indexOf(reply)).toBeGreaterThan(question);
    expect(answer).toBeGreaterThan(texts.indexOf(reply));
  });

  test(`an unreadable issue leaves the other implementation rows usable in ${lang}`, async () => {
    const app = await openConsole({ entry: "../App.tsx", lang, routes: {
      [`POST ${GITHUB}/graphql`]: { body: await stripped(project), headers: { "content-type": "application/json" } },
      [commentsRoute(`${CODE}#16`)]: { body: await stripped(code16), headers: { "content-type": "application/json" } },
      [commentsRoute(`${CODE}#20`)]: { status: 404, body: { message: "code-20 missing" } },
    } });
    await app.waitFor("id:nav-implementations");
    await app.press("id:nav-implementations");
    await app.waitFor(`label:${waiting}`);
    await app.waitUntil(() => app.texts().some(t => t.includes("HTTP 404 code-20 missing")));
    expect(app.shows("label:D2 fixture：notes export 导出格式待定（先问再做）")).toBe(true);
    await app.press("label:G2 fixture：询问提为议题 B3");
    await app.waitFor(`text:${lang === "zh" ? "工人提问" : "Worker asks"}`);
  });
}
