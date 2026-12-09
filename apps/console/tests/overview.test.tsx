import { expect, test } from "nsh/test";
import { openConsole, RECORDED } from "./harness";

for (const lang of ["en", "zh"] as const) {
  test(`the recorded overview opens the failed proxy sessions (${lang})`, async () => {
    const zh = lang === "zh";
    const app = await openConsole({ entry: "../App.tsx", lang, now: RECORDED, width: zh ? 880 : 1280 });
    const onPage = (selector: string) => `id:page-overview >> ${selector}`;
    const action = zh ? "查看 24 个会话" : "View 24 sessions";
    await app.waitFor(onPage(`text:${action}`));
    for (const text of [
      zh ? "议会队列" : "Council queue", "notes export：导出全部笔记",
      zh ? "2/2 就绪 · 1 过期" : "2/2 ready · 1 stale", "26d918bf99ed", "82fcb330237a",
      zh ? "现在" : "Now", zh ? "守护代读会话失败" : "Guardians proxy read sessions failed",
      "context canceled", "×14",
    ]) expect(app.shows(onPage(`text:${text}`))).toBe(true);
    for (const [id, count] of [["total", 100], ["running", 0], ["failed", 38]] as const) {
      expect(app.shows(`id:overview-${id} >> text:${count}`)).toBe(true);
    }
    expect(app.shows(onPage(`label:${zh ? "总数 21 · 失败 9" : "Total 21 · Failed 9"}`))).toBe(true);
    await app.press(onPage(`text:${action}`));
    await app.waitFor("id:page-sessions");
  });
}
