import { open, type App, type OpenOptions, type StubResponse } from "nsh/test";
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
import design23 from "../ext/meerkat-native/tests/fixtures/detail/design-23-comments.json?url";
import agenda13 from "../ext/meerkat-native/tests/fixtures/detail/agenda-13-comments.json?url";
import code3 from "../ext/meerkat-native/tests/fixtures/detail/code-3-comments.json?url";
import code6 from "../ext/meerkat-native/tests/fixtures/detail/code-6-comments.json?url";
import code9 from "../ext/meerkat-native/tests/fixtures/detail/code-9-comments.json?url";
import code11 from "../ext/meerkat-native/tests/fixtures/detail/code-11-comments.json?url";
import code12 from "../ext/meerkat-native/tests/fixtures/detail/code-12-comments.json?url";
import code13 from "../ext/meerkat-native/tests/fixtures/detail/code-13-comments.json?url";
import code14 from "../ext/meerkat-native/tests/fixtures/detail/code-14-comments.json?url";
import code15 from "../ext/meerkat-native/tests/fixtures/detail/code-15-comments.json?url";
import code16 from "../ext/meerkat-native/tests/fixtures/detail/code-16-comments.json?url";
import code17 from "../ext/meerkat-native/tests/fixtures/detail/code-17-comments.json?url";
import code18 from "../ext/meerkat-native/tests/fixtures/detail/code-18-comments.json?url";
import code19 from "../ext/meerkat-native/tests/fixtures/detail/code-19-comments.json?url";
import code20 from "../ext/meerkat-native/tests/fixtures/detail/code-20-comments.json?url";
import code24 from "../ext/meerkat-native/tests/fixtures/detail/code-24-comments.json?url";
import code25 from "../ext/meerkat-native/tests/fixtures/detail/code-25-comments.json?url";
import code26 from "../ext/meerkat-native/tests/fixtures/detail/code-26-comments.json?url";
import code28 from "../ext/meerkat-native/tests/fixtures/detail/code-28-comments.json?url";
import code32 from "../ext/meerkat-native/tests/fixtures/detail/code-32-comments.json?url";
import code33 from "../ext/meerkat-native/tests/fixtures/detail/code-33-comments.json?url";
import code35 from "../ext/meerkat-native/tests/fixtures/detail/code-35-comments.json?url";
import code37 from "../ext/meerkat-native/tests/fixtures/detail/code-37-comments.json?url";
import code39 from "../ext/meerkat-native/tests/fixtures/detail/code-39-comments.json?url";
import code40 from "../ext/meerkat-native/tests/fixtures/detail/code-40-comments.json?url";
import code44 from "../ext/meerkat-native/tests/fixtures/detail/code-44-comments.json?url";
import code45 from "../ext/meerkat-native/tests/fixtures/detail/code-45-comments.json?url";
import code46 from "../ext/meerkat-native/tests/fixtures/detail/code-46-comments.json?url";
import code59 from "../ext/meerkat-native/tests/fixtures/detail/code-59-comments.json?url";
import code60 from "../ext/meerkat-native/tests/fixtures/detail/code-60-comments.json?url";
import code63 from "../ext/meerkat-native/tests/fixtures/detail/code-63-comments.json?url";
import code64 from "../ext/meerkat-native/tests/fixtures/detail/code-64-comments.json?url";
import agenda38 from "../ext/meerkat-native/tests/fixtures/agenda-38-comments.json?url";
import agenda39 from "../ext/meerkat-native/tests/fixtures/agenda-39-comments.json?url";
import agenda40 from "../ext/meerkat-native/tests/fixtures/agenda-40-comments.json?url";
import agenda44 from "../ext/meerkat-native/tests/fixtures/agenda-44-comments.json?url";
import code23 from "../ext/meerkat-native/tests/fixtures/code-23-comments.json?url";
import detailProject from "../ext/meerkat-native/tests/fixtures/detail/github-project-open-implementations.json?url";
import designSessions from "../ext/meerkat-native/tests/fixtures/detail/design-23-sessions.json?url";
import voteLog from "../ext/meerkat-native/tests/fixtures/detail/design-23-vote-log.jsonl?url";

export const CONFIG = "http://config.test";
export const GITHUB = "http://github.test";
export const COUNCIL = "http://council.test";
export const GUARDIANS = "http://guardians.test";
export const DISPATCH = "http://dispatch.test";
export const AGENDA = "mouriya-s-lab/meerkat-e2e-agenda";

export const DESIGN = "mouriya-s-lab/meerkat-e2e-design";
export const CODE = "mouriya-s-lab/meerkat-e2e-code";
export const VOTE_LOG_SESSION = "01a1b625-d001-7000-8000-000000000002";
export const RECORDED = Date.parse("2026-11-07T13:00:00Z");

export const NOW = Date.parse("2026-11-07T10:00:00Z");

export async function text(url: string): Promise<string> {
  const response = await fetch(url);
  if (!response.ok) throw new Error(`fixture ${url} answered ${response.status}`);
  return response.text();
}

export async function stripped(url: string): Promise<string> {
  const lines = (await text(url)).split(/\r?\n/);
  if (lines[lines.length - 1] === "") lines.pop();
  return lines.filter((line) => !line.startsWith("//")).join("\n");
}

function jsonBody(body: string): StubResponse {
  return { headers: { "content-type": "application/json" }, body };
}

async function json(url: string): Promise<StubResponse> {
  return jsonBody(await text(url));
}

export type Routes = Exclude<OpenOptions["network"], "live" | null | undefined>;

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

export function commentsRoute(issue: string): string {
  const hash = issue.indexOf("#");
  if (hash < 0) throw new Error(`expected owner/repo#n, got ${issue}`);
  return `GET ${GITHUB}/repos/${issue.slice(0, hash)}/issues/${issue.slice(hash + 1)}/comments?per_page=100&page=1`;
}

const commentFixtures = [
  [`${DESIGN}#23`, design23, stripped],
  [`${AGENDA}#13`, agenda13, stripped],
  [`${CODE}#3`, code3, stripped],
  [`${CODE}#6`, code6, stripped],
  [`${CODE}#9`, code9, stripped],
  [`${CODE}#11`, code11, stripped],
  [`${CODE}#12`, code12, stripped],
  [`${CODE}#13`, code13, stripped],
  [`${CODE}#14`, code14, stripped],
  [`${CODE}#15`, code15, stripped],
  [`${CODE}#16`, code16, stripped],
  [`${CODE}#17`, code17, stripped],
  [`${CODE}#18`, code18, stripped],
  [`${CODE}#19`, code19, stripped],
  [`${CODE}#20`, code20, stripped],
  [`${CODE}#24`, code24, stripped],
  [`${CODE}#25`, code25, stripped],
  [`${CODE}#26`, code26, stripped],
  [`${CODE}#28`, code28, stripped],
  [`${CODE}#32`, code32, stripped],
  [`${CODE}#33`, code33, stripped],
  [`${CODE}#35`, code35, stripped],
  [`${CODE}#37`, code37, stripped],
  [`${CODE}#39`, code39, stripped],
  [`${CODE}#40`, code40, stripped],
  [`${CODE}#44`, code44, stripped],
  [`${CODE}#45`, code45, stripped],
  [`${CODE}#46`, code46, stripped],
  [`${CODE}#59`, code59, stripped],
  [`${CODE}#60`, code60, stripped],
  [`${CODE}#63`, code63, stripped],
  [`${CODE}#64`, code64, stripped],
  [`${AGENDA}#38`, agenda38, text],
  [`${AGENDA}#39`, agenda39, text],
  [`${AGENDA}#40`, agenda40, text],
  [`${AGENDA}#44`, agenda44, text],
  [`${CODE}#23`, code23, text],
] as const;

function sessionArray(body: string): unknown[] {
  const rows: unknown = JSON.parse(body);
  if (!Array.isArray(rows)) throw new Error("expected a sessions array");
  return rows;
}

export async function detailRoutes(): Promise<Routes> {
  const repos = await text(reposYaml);
  const block = `agenda:\n  repo: ${AGENDA}\n`;
  if (!repos.includes(block)) throw new Error("repos.yaml does not contain the default agenda block");
  const sessions = sessionArray(await stripped(designSessions)).concat(sessionArray(await text(councilSessions)));
  const routes: Routes = {
    [`GET ${CONFIG}/shared/repos.yaml`]: { body: repos.replaceAll(block, `agenda:\n  repo: ${DESIGN}\n`) },
    [`POST ${GITHUB}/graphql`]: jsonBody(await stripped(detailProject)),
    [`GET ${COUNCIL}/v1/sessions?limit=200`]: jsonBody(JSON.stringify(sessions)),
    [`GET ${COUNCIL}/v1/sessions/${VOTE_LOG_SESSION}/log`]: jsonBody(await stripped(voteLog)),
  };
  for (const [issue, url, read] of commentFixtures) routes[commentsRoute(issue)] = jsonBody(await read(url));
  return routes;
}

export type Options = {
  now?: number;
  entry?: string;
  lang?: "zh" | "en";
  width?: number;
  height?: number;
  routes?: Routes;
  target?: "macos" | "web";
};

export async function openConsole(options: Options = {}): Promise<App> {
  const lang = options.lang ?? "en";
  const network: Routes = { ...(await baseRoutes()), ...(options.routes ?? {}) };
  network["GET *"] ??= { status: 404, body: "{}" };
  return open(options.entry ?? "./App.tsx", {
    platform: "macos",
    width: options.width ?? 1280,
    height: options.height ?? 900,
    clock: { time: options.now ?? NOW },
    locale: lang === "zh" ? "zh-CN" : "en-US",
    localeSettings: { languages: [lang === "zh" ? "zh-CN" : "en-US"] },
    modules: {
      "meerkat-native": {
        "Env.target": { platform: options.target ?? "macos", source: { kind: "url", base: CONFIG }, credential: "none" },
        "Env.lang": lang,
      },
    },
    network,
  });
}
