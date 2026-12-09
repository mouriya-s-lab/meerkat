import { expect, test } from "nsh/test";
import baseLog from "../ext/meerkat-native/tests/fixtures/guardians-base.jsonl?url";
import { GUARDIANS, openConsole, RECORDED, text } from "./harness";

const first = "01a1b5fb-644b-75ae-afd5-64c399d22848";
const second = "01a1b5fb-644a-779e-970a-afda5c66cc80";
const base = "01a1b57f-d205-71b8-9e7b-12824318ac5a";

for (const lang of ["zh", "en"] as const) {
  test(`recorded sessions, keyboard selection, program filter and decision log in ${lang}`, async () => {
    const zh = lang === "zh";
    const raw = await text(baseLog);
    const app = await openConsole({ entry: "../App.tsx", lang, now: RECORDED,
      routes: { [`GET ${GUARDIANS}/v1/sessions/${base}/log`]: { body: raw } },
    });
    await app.waitFor("id:nav-sessions");
    await app.press("id:nav-sessions");
    await app.waitFor(`text:${zh ? "选中一个会话，查看它的决策日志" : "Select a session to see its decision log"}`);
    await app.waitFor(`text:${zh ? "投票" : "vote"}`);
    await app.waitFor(`label:${zh ? "全部" : "All"} 100`);
    expect(app.shows(`label:${zh ? "失败" : "Failed"} 38`)).toBe(true);
    await app.keyboard.press("j");
    await app.waitFor(`id:session-inspector-${first}`);
    await app.keyboard.press("j");
    await app.waitFor(`id:session-inspector-${second}`);
    await app.keyboard.press("k");
    await app.waitFor(`id:session-inspector-${first}`);
    expect(app.accessibility(`id:session-guardians-${first}`)?.selected).toBe(true);
    await app.press(`id:session-guardians-${base}`);
    await app.waitFor(`text:${zh ? "开场消息" : "Opening message"}`);
    expect(app.shows("text:meerkat_base_ready")).toBe(true);
    await app.press("id:session-raw");
    await app.waitUntil(() => app.texts().some(line => line.includes('"type":"model_change","id":"97d63d2f"')));
    await app.press("id:sessions-program");
    expect(app.shows(`id:session-guardians-${first}`)).toBe(false);
    expect(app.shows(`text:${zh ? "投票" : "vote"}`)).toBe(true);
  });
}
