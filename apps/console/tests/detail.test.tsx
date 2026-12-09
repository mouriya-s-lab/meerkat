import { expect, test } from "nsh/test";
import { COUNCIL, DESIGN, detailRoutes, openConsole, RECORDED, VOTE_LOG_SESSION } from "./harness";

for (const lang of ["zh", "en"] as const) {
  test(`inspect Argon's recorded veto from the Issues list in ${lang}`, async () => {
    const app = await openConsole({ entry: "../App.tsx", lang, now: RECORDED, routes: await detailRoutes() });
    const zh = lang === "zh";
    await app.waitFor("id:nav-issues");
    await app.press("id:nav-issues");
    await app.press(`label:${zh ? "列表" : "List"}`);
    const row = `id:issue-row-${DESIGN}#23`;
    await app.waitFor(row);
    await app.press(row);
    await app.press(`label:${zh ? "打开详情" : "Open details"}`);
    await app.waitFor(`text:${zh ? "决策" : "Decision"}`);
    await app.waitFor(`id:round-session-${VOTE_LOG_SESSION}`);
    await app.press(`label:${zh ? "第 1 轮 · 草案 v1" : "Round 1 · draft v1"}`);
    await app.press(`label:Argon · G25-01 · ${zh ? "否决" : "Veto"}`);
    await app.waitFor(`text:${zh ? "分类意见" : "Classification"}`);
    expect(app.texts()).toContain("意图");
    expect(
      app.texts().some((t) =>
        t.includes("席位 Argon 对决策表第 1 版的投票。否决理由：G25-01 的实质是「人先看到哪一版草案」")
      ),
    ).toBe(true);
    await app.press(`id:round-session-${VOTE_LOG_SESSION}`);
    await app.waitFor("text:meerkat_vote");
    const logUrl = `${COUNCIL}/v1/sessions/${VOTE_LOG_SESSION}/log`;
    expect(app.requests().filter((r) => r.method === "GET" && r.url === logUrl).length).toBe(1);
  });
}
