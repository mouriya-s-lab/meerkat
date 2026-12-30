import { expect, test } from "nsh/test";
import { CODE, DESIGN, openConsole, QA, RECORDED } from "./harness";

for (const lang of ["zh", "en"] as const) {
  test(`recorded runtime data and confirmed rewarm in ${lang}`, async () => {
    const prewarm = "product-opus.oh-my-omp__meerkat-e2e-design.futureppo-pool__minimax-m3.1-flash";
    const prewarms = `${QA}/v1/prewarms`;
    const post = `${prewarms}/${prewarm}/rewarm`;
    const app = await openConsole({ entry: "../App.tsx", lang, now: RECORDED, routes: { [`POST ${post}`]: { status: 202 } } });
    await app.waitFor("id:nav-runtime");
    await app.press("id:nav-runtime");
    await app.waitFor(`id:rewarm-${prewarm}`);
    const expected = [CODE, DESIGN, "26d918bf99ed", "82fcb330237a", "4,286 / 5,000", "4,917 / 5,000", "20", "22", "42",
      lang === "zh" ? "最久未预热" : "Longest since warmed", lang === "zh" ? "限额" : "Limits"];
    for (const value of expected) await app.waitFor(`text:${value}`);
    const loads = () => app.requests().filter(r => r.method === "GET" && r.url === prewarms).length;
    const posts = () => app.requests().filter(r => r.method === "POST" && r.url === post).length;
    const before = loads();
    app.onDialog(() => lang === "zh" ? "取消" : "Cancel");
    await app.press(`id:rewarm-${prewarm}`);
    expect(app.dialogs()[0]?.title).toBe(lang === "zh" ? "重新预热会话？" : "Rewarm this prewarm session?");
    expect(posts()).toBe(0);
    expect(loads()).toBe(before);
    app.onDialog(() => lang === "zh" ? "重新预热" : "Rewarm");
    await app.press(`id:rewarm-${prewarm}`);
    await app.waitFor(lang === "zh" ? "text:已开始重新预热" : "text:Rewarm started");
    expect(posts()).toBe(1);
    expect(loads()).toBe(before + 1);
  });
}
