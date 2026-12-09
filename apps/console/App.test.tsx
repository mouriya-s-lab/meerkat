import { expect, test } from "nsh/test";
import { GITHUB, openConsole } from "./tests/harness";

test("the console loads its config and the Project through the network", async () => {
  const app = await openConsole();
  await app.waitUntil(() => app.texts().some((t) => t.startsWith("project loaded true")));
  expect(app.requests().some((r) => r.method === "POST" && r.url === `${GITHUB}/graphql`)).toBe(true);
});
