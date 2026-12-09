import { expect, test } from "nsh/test";
import { openConsole } from "./harness";

const repo = "mouriya-s-lab/meerkat-e2e-agenda";
const first = "notes export：导出全部笔记";
const second = "notes 删除命令";
for (const lang of ["en", "zh"] as const) {
  test(`the recorded agenda, diagram and inspector in ${lang}`, async () => {
    const app = await openConsole({ entry: "../App.tsx", lang });
    const zh = lang === "zh";
    await app.waitFor("id:nav-issues");
    await app.press("id:nav-issues");
    await app.waitFor(`label:${first}`);
    await app.press(`label:${zh ? "依赖图" : "Graph"}`);
    await app.waitFor(`label:${zh ? "适应" : "Fit"}`);
    await app.waitFor("text:C1 ev: human 1");

    await app.press("label:C1 ev: human 1");
    await app.waitFor(`id:inspector-${repo}#4`);
    await app.press(`label:${zh ? "列表" : "List"}`);
    await app.waitFor(`text:${zh ? "议程" : "Agenda"}`);
    await app.press(`label:${first}`);
    await app.waitFor(`id:inspector-${repo}#86`);
    await app.keyboard.press("j");
    await app.waitFor(`id:inspector-${repo}#1`);
    expect(app.accessibility(`label:${second}`)?.selected).toBe(true);
    expect(app.texts()).toContain(`${repo}#1`);
    await app.keyboard.press("k");
    await app.waitFor(`id:inspector-${repo}#86`);
    expect(app.accessibility(`label:${first}`)?.selected).toBe(true);
    expect(app.texts()).toContain(`${repo}#86`);
    await app.press("id:human-only");
    expect(app.shows(`label:${second}`)).toBe(false);
    expect(app.shows(`label:${first}`)).toBe(true);
    await app.press(`label:${zh ? "打开详情" : "Open details"}`);
    await app.waitFor("id:agenda-detail");
  });
}
