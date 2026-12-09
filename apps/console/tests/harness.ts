import { open, type App, type StubResponse } from "nsh/test";
import meerkatYaml from "../ext/meerkat-native/tests/fixtures/config/meerkat/meerkat.yaml?url";
import themeJson from "../ext/meerkat-native/tests/fixtures/config/meerkat/theme.json?url";
import reposYaml from "../ext/meerkat-native/tests/fixtures/config/shared/repos.yaml?url";
import projectYaml from "../ext/meerkat-native/tests/fixtures/config/shared/project.yaml?url";
import councilHealth from "../ext/meerkat-native/tests/fixtures/responses/council-health.json?url";
import councilQueue from "../ext/meerkat-native/tests/fixtures/responses/council-queue.json?url";
import councilSessions from "../ext/meerkat-native/tests/fixtures/responses/council-sessions.json?url";
import councilConfig from "../ext/meerkat-native/tests/fixtures/responses/council-config.json?url";
import guardiansHealth from "../ext/meerkat-native/tests/fixtures/responses/guardians-health.json?url";
import guardiansBases from "../ext/meerkat-native/tests/fixtures/responses/guardians-bases.json?url";
import guardiansSessions from "../ext/meerkat-native/tests/fixtures/responses/guardians-sessions.json?url";
import guardiansConfig from "../ext/meerkat-native/tests/fixtures/responses/guardians-config.json?url";
import githubProject from "../ext/meerkat-native/tests/fixtures/responses/github-project.json?url";
import githubRate from "../ext/meerkat-native/tests/fixtures/responses/github-rate-limit.json?url";
import githubBranch from "../ext/meerkat-native/tests/fixtures/responses/github-config-branch.json?url";
import githubTree from "../ext/meerkat-native/tests/fixtures/responses/github-config-tree.json?url";

export const CONFIG = "http://config.test";
export const GITHUB = "http://github.test";
export const COUNCIL = "http://council.test";
export const GUARDIANS = "http://guardians.test";
export const DISPATCH = "http://dispatch.test";
export const AGENDA = "mouriya-s-lab/meerkat-e2e-agenda";

export const NOW = Date.parse("2026-11-07T10:00:00Z");

export async function text(url: string): Promise<string> {
  const response = await fetch(url);
  if (!response.ok) throw new Error(`fixture ${url} answered ${response.status}`);
  return response.text();
}

async function json(url: string): Promise<StubResponse> {
  return { headers: { "content-type": "application/json" }, body: await text(url) };
}

export type Routes = Record<string, StubResponse>;

export async function baseRoutes(): Promise<Routes> {
  return {
    [`GET ${CONFIG}/meerkat/meerkat.yaml`]: { body: await text(meerkatYaml) },
    [`GET ${CONFIG}/meerkat/theme.json`]: { body: await text(themeJson) },
    [`GET ${CONFIG}/shared/repos.yaml`]: { body: await text(reposYaml) },
    [`GET ${CONFIG}/shared/project.yaml`]: { body: await text(projectYaml) },
    [`GET ${COUNCIL}/v1/health`]: await json(councilHealth),
    [`GET ${COUNCIL}/v1/queue`]: await json(councilQueue),
    [`GET ${COUNCIL}/v1/sessions?limit=200`]: await json(councilSessions),
    [`GET ${COUNCIL}/v1/config`]: await json(councilConfig),
    [`GET ${GUARDIANS}/v1/health`]: await json(guardiansHealth),
    [`GET ${GUARDIANS}/v1/bases`]: await json(guardiansBases),
    [`GET ${GUARDIANS}/v1/sessions?limit=200`]: await json(guardiansSessions),
    [`GET ${GUARDIANS}/v1/config`]: await json(guardiansConfig),
    [`POST ${GITHUB}/graphql`]: await json(githubProject),
    [`GET ${GITHUB}/rate_limit`]: await json(githubRate),
    [`GET ${GITHUB}/repos/${AGENDA}/branches/main`]: await json(githubBranch),
    [`GET ${GITHUB}/repos/${AGENDA}/git/trees/*`]: await json(githubTree),
  };
}

export type Options = {
  lang?: "zh" | "en";
  width?: number;
  height?: number;
  routes?: Routes;
};

export async function openConsole(options: Options = {}): Promise<App> {
  const lang = options.lang ?? "en";
  const network: Routes = { ...(await baseRoutes()), ...(options.routes ?? {}) };
  network["GET *"] ??= { status: 404, body: "{}" };
  return open("./App.tsx", {
    width: options.width ?? 1280,
    height: options.height ?? 900,
    clock: { time: NOW },
    locale: lang === "zh" ? "zh-CN" : "en-US",
    localeSettings: { languages: [lang === "zh" ? "zh-CN" : "en-US"] },
    modules: {
      "meerkat-native": {
        "Env.target": { platform: "macos", source: { kind: "url", base: CONFIG }, credential: "none" },
        "Env.lang": lang,
      },
    },
    network,
  });
}
