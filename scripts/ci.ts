import { createHmac, randomBytes } from "node:crypto";
import { appendFileSync, cpSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";

export type SuiteId = "go" | "console" | "containers";

export const suites: readonly SuiteId[] = ["go", "console", "containers"];

export type SuiteSelection = Readonly<Record<SuiteId, boolean>>;

export type CiPlan = {
  readonly full: boolean;
  readonly reasons: readonly string[];
  readonly suites: SuiteSelection;
};

export type PlanInput = {
  readonly eventName: string;
  readonly before: string | null;
  readonly changedFiles: readonly string[] | null;
};

export type NeedsResults = Readonly<Record<string, { readonly result: string }>>;

export type GateInput = {
  readonly plan: CiPlan | null;
  readonly needs: NeedsResults;
};

export type PathClass =
  | { readonly kind: "planner" }
  | { readonly kind: "shared" }
  | { readonly kind: "unregistered" }
  | { readonly kind: "docs" }
  | { readonly kind: "suites"; readonly suites: readonly SuiteId[] };

export type ImageName = "meerkat-council" | "meerkat-guardians" | "meerkat-web";

export const images: readonly ImageName[] = ["meerkat-council", "meerkat-guardians", "meerkat-web"];

export const dockerfile = (image: ImageName): string => `deploy/images/${image}/Dockerfile`;

export const entrypoint = (image: ImageName): string => `deploy/images/${image}/entrypoint.sh`;

export const goModules: readonly string[] = [
  "packages/omprpc",
  "packages/agentrpc",
  "packages/acprpc",
  "packages/authbridge",
  "services/council",
  "services/guardians",
];

export type CheckStep = {
  readonly cwd: string;
  readonly command: readonly string[];
  readonly env: Readonly<Record<string, string>>;
};

const step = (cwd: string, command: readonly string[], env: Readonly<Record<string, string>> = {}): CheckStep => ({
  cwd,
  command,
  env,
});

export const shellScripts: readonly string[] = [
  "scripts/prepare-omp-dir.sh",
  ...images.map(entrypoint),
  "apps/console/deploy/install-macos.sh",
];

export const checkPrSteps: readonly CheckStep[] = [
  step(".", ["bun", "test", "./scripts/ci-policy.test.ts"]),
  step(".", ["go", "test", "-race", "-count=1", ...goModules.map((module) => `./${module}/...`)]),
  step("services/council/plugin", ["bun", "test"]),
  step("services/guardians/plugin", ["bun", "test"]),
  ...shellScripts.map((script) => step(".", ["sh", "-n", script])),
];

export const checkGoSteps: readonly CheckStep[] = goModules.map((module) =>
  step(module, ["go", "test", "-race", "-count=1", "./..."], { GOWORK: "off" }),
);

export const checkConsoleSteps: readonly CheckStep[] = [
  step("apps/console", ["nsh", "check"]),
  step("apps/console", ["nsh", "test"]),
];

export type CheckTarget = "pr" | "go" | "console" | "containers" | "full";

const checkTargets: Readonly<Record<string, CheckTarget>> = {
  pr: "pr",
  go: "go",
  console: "console",
  containers: "containers",
  full: "full",
};

const assertNever = (value: never): never => {
  throw new Error(`unhandled value ${JSON.stringify(value)}`);
};

const fullEvents: Readonly<Record<string, true>> = { schedule: true, workflow_dispatch: true };
const plannerPaths: Readonly<Record<string, true>> = { "scripts/ci.ts": true };
const sharedPaths: Readonly<Record<string, true>> = {
  "mise.toml": true,
  "mise.lock": true,
  "go.work": true,
  "go.work.sum": true,
  "bun.lock": true,
  "bun.lockb": true,
};
const sharedPrefixes: readonly string[] = [".github/workflows/"];

type Route = { readonly match: string; readonly suites: readonly SuiteId[] };

const routes: readonly Route[] = [
  { match: "apps/console/deploy/Caddyfile", suites: ["containers"] },
  { match: "apps/console/", suites: ["console"] },
  { match: "config.example/", suites: ["go", "console", "containers"] },
  { match: "deploy/", suites: ["containers"] },
  { match: "packages/", suites: ["go", "containers"] },
  { match: "services/", suites: ["go", "containers"] },
  { match: "scripts/ci-policy.test.ts", suites: ["go"] },
  { match: "scripts/prepare-omp-dir.sh", suites: ["go", "containers"] },
];

const docsReason = "docs: ";
const allSuites: SuiteSelection = { go: true, console: true, containers: true };

export const classifyPath = (path: string): PathClass => {
  if (Object.hasOwn(plannerPaths, path)) return { kind: "planner" };
  if (Object.hasOwn(sharedPaths, path) || sharedPrefixes.some((prefix) => path.startsWith(prefix))) {
    return { kind: "shared" };
  }
  if ((!path.includes("/") && path.endsWith(".md")) || path.endsWith("/README.md")) return { kind: "docs" };
  const route = routes.find((candidate) =>
    candidate.match.endsWith("/") ? path.startsWith(candidate.match) : path === candidate.match,
  );
  return route === undefined ? { kind: "unregistered" } : { kind: "suites", suites: route.suites };
};

const fullPlan = (reason: string): CiPlan => ({ full: true, reasons: [reason], suites: allSuites });

const hasDiffBase = (before: string | null): before is string =>
  before !== null && before.length > 0 && !/^0+$/.test(before);

export const computePlan = (input: PlanInput): CiPlan => {
  if (Object.hasOwn(fullEvents, input.eventName)) return fullPlan(`event ${input.eventName} always runs every suite`);
  if (input.changedFiles === null) {
    return fullPlan(
      hasDiffBase(input.before)
        ? `changed files unavailable for ${input.before}..HEAD`
        : `no usable diff base (before=${input.before ?? "null"})`,
    );
  }
  if (input.changedFiles.length === 0) return fullPlan("no changed files");

  const forcing = { planner: [] as string[], shared: [] as string[], unregistered: [] as string[] };
  const docs: string[] = [];
  const bySuite: Record<SuiteId, string[]> = { go: [], console: [], containers: [] };
  for (const path of input.changedFiles) {
    const pathClass = classifyPath(path);
    switch (pathClass.kind) {
      case "planner":
      case "shared":
      case "unregistered":
        forcing[pathClass.kind].push(path);
        break;
      case "docs":
        docs.push(path);
        break;
      case "suites":
        for (const suite of pathClass.suites) bySuite[suite].push(path);
        break;
      default:
        assertNever(pathClass);
    }
  }

  const reasons: string[] = [];
  if (forcing.planner.length > 0) reasons.push(`planner changed: ${forcing.planner.join(", ")}`);
  if (forcing.shared.length > 0) reasons.push(`shared config changed: ${forcing.shared.join(", ")}`);
  if (forcing.unregistered.length > 0) {
    reasons.push(`unregistered path forces a full run: ${forcing.unregistered.join(", ")}`);
  }
  for (const suite of suites) {
    if (bySuite[suite].length > 0) reasons.push(`${suite} inputs changed: ${bySuite[suite].join(", ")}`);
  }
  if (docs.length > 0) reasons.push(`${docsReason}${docs.join(", ")}`);

  const full = forcing.planner.length + forcing.shared.length + forcing.unregistered.length > 0;
  const selection: SuiteSelection = full
    ? allSuites
    : { go: bySuite.go.length > 0, console: bySuite.console.length > 0, containers: bySuite.containers.length > 0 };
  return { full, reasons, suites: selection };
};

export const isDocsOnlyPlan = (plan: CiPlan): boolean =>
  !plan.full &&
  suites.every((suite) => !plan.suites[suite]) &&
  plan.reasons.length > 0 &&
  plan.reasons.every((reason) => reason.startsWith(docsReason));

export const gateProblems = ({ plan, needs }: GateInput): string[] => {
  const problems: string[] = [];
  const planResult = needs.plan?.result ?? "missing";
  if (planResult !== "success") problems.push(`plan job result is ${planResult}`);
  if (plan === null) {
    problems.push("ci-plan.json is missing or unreadable");
    return problems;
  }
  let selected = 0;
  for (const suite of suites) {
    const actual = needs[suite]?.result ?? "missing";
    if (plan.suites[suite]) {
      selected += 1;
      if (actual !== "success") problems.push(`suite ${suite} is selected but its result is ${actual}`);
    } else if (actual !== "skipped") {
      problems.push(`suite ${suite} is not selected but its result is ${actual}`);
    }
  }
  if (selected === 0 && !isDocsOnlyPlan(plan)) problems.push("plan selects no suite and is not docs-only");
  return problems;
};

export const renderSummary = ({ plan, needs }: GateInput, problems: readonly string[]): string => {
  const lines = ["### ci gate", "", "| suite | selected | result |", "|---|---|---|"];
  for (const suite of suites) {
    const selected = plan === null ? "unknown" : plan.suites[suite] ? "yes" : "no";
    lines.push(`| \`${suite}\` | ${selected} | \`${needs[suite]?.result ?? "missing"}\` |`);
  }
  lines.push("", `plan job: \`${needs.plan?.result ?? "missing"}\``);
  if (plan === null) {
    lines.push("", "plan: missing or unreadable");
  } else {
    lines.push("", `plan full: \`${plan.full}\``);
    for (const reason of plan.reasons) lines.push(`- ${reason}`);
  }
  lines.push("");
  if (problems.length === 0) {
    lines.push("gate: **pass**");
  } else {
    lines.push("gate: **fail**");
    for (const problem of problems) lines.push(`- ${problem}`);
  }
  return `${lines.join("\n")}\n`;
};

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === "object" && value !== null && !Array.isArray(value);

const parseStringArray = (value: unknown): string[] | null => {
  if (!Array.isArray(value)) return null;
  const items: string[] = [];
  for (const item of value) {
    if (typeof item !== "string") return null;
    items.push(item);
  }
  return items;
};

export const parsePlan = (value: unknown): CiPlan | null => {
  if (!isRecord(value)) return null;
  const reasons = parseStringArray(value.reasons);
  if (typeof value.full !== "boolean" || reasons === null || !isRecord(value.suites)) return null;
  const selected: Record<SuiteId, boolean> = { go: false, console: false, containers: false };
  for (const suite of suites) {
    const entry = value.suites[suite];
    if (typeof entry !== "boolean") return null;
    selected[suite] = entry;
  }
  return { full: value.full, reasons, suites: selected };
};

export const parseNeeds = (value: unknown): NeedsResults => {
  const results: Record<string, { result: string }> = {};
  if (!isRecord(value)) return results;
  for (const [job, entry] of Object.entries(value)) {
    if (isRecord(entry) && typeof entry.result === "string") results[job] = { result: entry.result };
  }
  return results;
};

const planPath = "ci-plan.json";

const flag = (name: string): string | null => {
  const argv = Bun.argv.slice(2);
  const index = argv.indexOf(`--${name}`);
  if (index === -1) return null;
  const value = argv[index + 1];
  return value === undefined || value.startsWith("--") ? null : value;
};

const env = (name: string): string | null => {
  const value = Bun.env[name];
  return value === undefined || value.length === 0 ? null : value;
};

type Output = { readonly code: number; readonly stdout: string; readonly stderr: string };

const capture = (command: readonly string[]): Output => {
  const result = Bun.spawnSync([...command], { stdout: "pipe", stderr: "pipe" });
  return { code: result.exitCode, stdout: result.stdout.toString(), stderr: result.stderr.toString() };
};

const must = (command: readonly string[]): string => {
  const result = capture(command);
  if (result.code !== 0) {
    throw new Error(`${command.join(" ")} exited ${result.code}: ${(result.stderr || result.stdout).trim()}`);
  }
  return result.stdout.trim();
};

const gitChangedFiles = (before: string, after: string): string[] | null => {
  const result = capture(["git", "diff", "--name-only", `${before}..${after}`]);
  return result.code === 0 ? result.stdout.split("\n").filter((line) => line.length > 0) : null;
};

const runPlan = (): number => {
  const eventName = flag("event") ?? env("EVENT_NAME") ?? env("GITHUB_EVENT_NAME") ?? "push";
  const before = flag("before") ?? env("BEFORE");
  const after = flag("after") ?? env("AFTER") ?? env("GITHUB_SHA") ?? "HEAD";
  const listed = flag("changed-files");
  const changedFiles =
    listed !== null
      ? listed
          .split(/[,\n]/)
          .map((item) => item.trim())
          .filter((item) => item.length > 0)
      : hasDiffBase(before)
        ? gitChangedFiles(before, after)
        : null;
  const plan = computePlan({ eventName, before, changedFiles });
  const json = JSON.stringify(plan, null, 2);
  writeFileSync(planPath, `${json}\n`);
  process.stdout.write(`${json}\n`);
  const outputFile = env("GITHUB_OUTPUT");
  if (outputFile !== null) {
    const lines = [`full=${plan.full}`, ...suites.map((suite) => `${suite}=${plan.suites[suite]}`)];
    appendFileSync(outputFile, `${lines.join("\n")}\n`);
  }
  return 0;
};

const readPlanFile = (): CiPlan | null => {
  try {
    return parsePlan(JSON.parse(readFileSync(planPath, "utf8")));
  } catch {
    return null;
  }
};

const runGate = (): number => {
  const input: GateInput = { plan: readPlanFile(), needs: parseNeeds(JSON.parse(env("NEEDS_JSON") ?? "{}")) };
  const problems = gateProblems(input);
  const summary = renderSummary(input, problems);
  process.stdout.write(summary);
  const summaryFile = env("GITHUB_STEP_SUMMARY");
  if (summaryFile !== null) appendFileSync(summaryFile, summary);
  for (const problem of problems) console.error(`gate: ${problem}`);
  return problems.length > 0 ? 1 : 0;
};

const runSteps = (steps: readonly CheckStep[]): number => {
  for (const { cwd, command, env: stepEnv } of steps) {
    const prefix = Object.entries(stepEnv).map(([key, value]) => `${key}=${value} `).join("");
    console.log(`\n==> (${cwd}) ${prefix}${command.join(" ")}`);
    const result = Bun.spawnSync([...command], {
      cwd,
      env: { ...process.env, ...stepEnv },
      stdin: "inherit",
      stdout: "inherit",
      stderr: "inherit",
    });
    if (result.exitCode !== 0) return result.exitCode;
  }
  return 0;
};

type ProjectField = { readonly name: string; readonly options: readonly string[] };

const fieldOf = (value: unknown, key: string): ProjectField => {
  if (!isRecord(value) || typeof value.name !== "string") {
    throw new Error(`config.example/shared/project.yaml: fields.${key}.name is missing`);
  }
  if (value.options === undefined) return { name: value.name, options: [] };
  if (!isRecord(value.options)) throw new Error(`config.example/shared/project.yaml: fields.${key}.options is not a map`);
  return { name: value.name, options: Object.values(value.options).map(String) };
};

const stubProjectFields = (projectYaml: string): unknown => {
  const parsed: unknown = Bun.YAML.parse(projectYaml);
  if (!isRecord(parsed) || !isRecord(parsed.fields)) throw new Error("config.example/shared/project.yaml: fields is missing");
  const fields = parsed.fields;
  const select = (key: string) => {
    const field = fieldOf(fields[key], key);
    return {
      id: `field-${key}`,
      name: field.name,
      options: field.options.map((name, index) => ({ id: `option-${key}-${index}`, name })),
    };
  };
  return {
    id: "project-smoke",
    fields: {
      nodes: [
        select("status"),
        select("kind"),
        select("proposer"),
        { id: "field-agenda", name: fieldOf(fields.agenda, "agenda").name, dataType: "TEXT" },
      ],
    },
  };
};

export const stubCaddyfile = (token: string, projectFields: unknown): string => {
  const project = JSON.stringify({ data: { organization: { projectV2: projectFields } } });
  const items = JSON.stringify({ data: { node: { items: { nodes: [], pageInfo: { hasNextPage: false, endCursor: "" } } } } });
  const issue = JSON.stringify({ data: { repository: { issue: null } } });
  return `{
\tadmin off
\tlocal_certs
\tskip_install_trust
\tauto_https disable_redirects
}

https://api.github.com {
\ttls internal
\theader Content-Type application/json
\troute {
\t\t@anonymous not expression \`{http.request.header.Authorization} in ["token ${token}", "Bearer ${token}"]\`
\t\trespond @anonymous \`{"message":"Bad credentials"}\` 401
\t\t@project expression \`{http.request.body}.contains("organization(login:")\`
\t\trespond @project \`${project}\` 200
\t\t@items expression \`{http.request.body}.contains("items(first:100")\`
\t\trespond @items \`${items}\` 200
\t\t@issue expression \`{http.request.body}.contains("repository(owner:")\`
\t\trespond @issue \`${issue}\` 200
\t\t@rateLimit path /rate_limit
\t\trespond @rateLimit \`{"resources":{}}\` 200
\t\trespond \`{"message":"Not Found"}\` 404
\t}
}
`;
};

type Mapping = Record<string, unknown>;

const mapping = (value: unknown, where: string): Mapping => {
  if (!isRecord(value)) throw new Error(`${where} is not a mapping`);
  return value;
};

const rewriteRuntime = (path: string, edit: (runtime: Mapping) => void): void => {
  const runtime = mapping(Bun.YAML.parse(readFileSync(path, "utf8")), path);
  edit(runtime);
  writeFileSync(path, `${JSON.stringify(runtime, null, 2)}\n`);
};

const councilWebhookSecretFile = "/run/meerkat/council-webhook-secret";

const prepareSmokeConfig = (dir: string): void => {
  cpSync("config.example", dir, { recursive: true });
  rewriteRuntime(join(dir, "council/runtime.yaml"), (runtime) => {
    const app = mapping(runtime.app, "council/runtime.yaml app");
    app.listen = "0.0.0.0:7420";
    app.webhookSecretFile = councilWebhookSecretFile;
    app.daemonURL = "http://council-daemon:7421";
    mapping(runtime.daemon, "council/runtime.yaml daemon").listen = "0.0.0.0:7421";
    runtime.sessionsDir = "/var/lib/meerkat-council/sessions";
    runtime.checkoutDir = "/var/lib/meerkat-council/checkouts";
    runtime.guardiansURL = "http://guardians:7410";
    const omp = mapping(runtime.omp, "council/runtime.yaml omp");
    omp.agentDir = "/var/lib/meerkat-council/omp";
    omp.extension = "/opt/meerkat-council/plugin/index.ts";
  });
  rewriteRuntime(join(dir, "guardians/runtime.yaml"), (runtime) => {
    runtime.listen = "0.0.0.0:7410";
    runtime.sessionsDir = "/var/lib/meerkat-guardians/sessions";
    runtime.checkoutsDir = "/var/lib/meerkat-guardians/checkouts";
    const omp = mapping(runtime.omp, "guardians/runtime.yaml omp");
    omp.agentDir = "/var/lib/meerkat-guardians/omp";
    omp.extension = "/opt/meerkat-guardians/plugin/index.ts";
  });
  mkdirSync(join(dir, ".git"));
  writeFileSync(join(dir, ".git/HEAD"), "ref: refs/heads/main\n");
};

type Reply = { readonly status: number; readonly body: string };

const request = async (url: string, init: RequestInit = {}): Promise<Reply> => {
  const response = await fetch(url, { ...init, redirect: "manual", signal: AbortSignal.timeout(30_000) });
  return { status: response.status, body: await response.text() };
};

class Smoke {
  readonly containers: string[] = [];
  readonly network: string;
  readonly volume: string;
  readonly suffix: string;

  constructor(readonly work: string) {
    this.suffix = randomBytes(4).toString("hex");
    this.network = `meerkat-smoke-${this.suffix}`;
    this.volume = `meerkat-smoke-${this.suffix}-auth`;
  }

  name(role: string): string {
    return `meerkat-smoke-${this.suffix}-${role}`;
  }

  start(role: string, args: readonly string[]): string {
    const name = this.name(role);
    this.containers.push(name);
    must(["docker", "run", "-d", "--name", name, "--network", this.network, ...args]);
    return name;
  }

  running(name: string): boolean {
    return capture(["docker", "inspect", "-f", "{{.State.Running}}", name]).stdout.trim() === "true";
  }

  port(name: string, containerPort: number): string {
    const lines = must(["docker", "port", name, `${containerPort}/tcp`]).split("\n");
    const address = lines.find((line) => line.startsWith("127.0.0.1:")) ?? lines[0];
    return `http://${address}`;
  }

  async ready(name: string, url: string, status = 200): Promise<void> {
    const deadline = Date.now() + 120_000;
    while (Date.now() < deadline) {
      if (!this.running(name)) throw new Error(`${name} exited before ${url} answered`);
      try {
        if ((await request(url)).status === status) return;
      } catch {}
      await Bun.sleep(1000);
    }
    throw new Error(`${url} did not answer ${status} within 120 s`);
  }

  dumpLogs(): void {
    for (const name of this.containers) {
      const logs = capture(["docker", "logs", "--tail", "120", name]);
      console.error(`\n--- docker logs ${name} ---\n${logs.stdout}${logs.stderr}`);
    }
  }

  cleanup(): void {
    if (this.containers.length > 0) capture(["docker", "rm", "-fv", ...this.containers]);
    capture(["docker", "network", "rm", this.network]);
    capture(["docker", "volume", "rm", this.volume]);
    rmSync(this.work, { recursive: true, force: true });
  }
}

const expectStatus = (what: string, reply: Reply, status: number): Reply => {
  if (reply.status !== status) throw new Error(`${what}: got ${reply.status}, want ${status}: ${reply.body.slice(0, 300)}`);
  console.log(`smoke: ok ${what} -> ${status}`);
  return reply;
};

const expectTrue = (what: string, ok: boolean): void => {
  if (!ok) throw new Error(`${what}: failed`);
  console.log(`smoke: ok ${what}`);
};

const buildImage = (image: ImageName, tag: string, site: string): void => {
  const context = image === "meerkat-web" ? ["--build-context", `site=${site}`] : [];
  console.log(`\n==> docker build ${tag}`);
  const result = Bun.spawnSync(
    ["docker", "build", "-f", dockerfile(image), ...context, "-t", tag, "."],
    { stdin: "inherit", stdout: "inherit", stderr: "inherit" },
  );
  if (result.exitCode !== 0) throw new Error(`docker build ${tag} exited ${result.exitCode}`);
};

const credentialPaths: Readonly<Record<ImageName, readonly string[]>> = {
  "meerkat-council": ["/etc/meerkat", "/root/.omp"],
  "meerkat-guardians": ["/etc/meerkat", "/root/.omp"],
  "meerkat-web": ["/etc/meerkat"],
};

const expectNoBakedCredentials = (image: ImageName, tag: string): void => {
  for (const path of credentialPaths[image]) {
    const probe = capture(["docker", "run", "--rm", "--entrypoint", "sh", tag, "-c", `test ! -e ${path}`]);
    expectTrue(`${image} image has no ${path}`, probe.code === 0);
  }
  const envJson = must(["docker", "image", "inspect", "-f", "{{json .Config.Env}}", tag]);
  const names = (JSON.parse(envJson) as string[]).map((entry) => entry.split("=")[0]);
  expectTrue(
    `${image} image config sets no token or secret variable`,
    names.every((name) => !/TOKEN|SECRET/.test(name)),
  );
};

const signature = (secret: string, body: string): string =>
  `sha256=${createHmac("sha256", secret).update(body).digest("hex")}`;

const runContainerSmoke = async (): Promise<number> => {
  const revision = (env("CI_REVISION") ?? must(["git", "rev-parse", "HEAD"])).slice(0, 12);
  const work = mkdtempSync(join(tmpdir(), "meerkat-smoke-"));
  const smoke = new Smoke(work);
  try {
    let site = env("MEERKAT_WEB_SITE");
    if (site === null) {
      site = join(work, "site");
      mkdirSync(site);
      writeFileSync(join(site, "index.html"), "<!doctype html><title>meerkat-web smoke fixture</title>\n");
    }
    const tags = Object.fromEntries(images.map((image) => [image, `${image}:check-${revision}`])) as Record<
      ImageName,
      string
    >;
    for (const image of images) buildImage(image, tags[image], resolve(site));
    for (const image of images) expectNoBakedCredentials(image, tags[image]);

    const config = join(work, "config");
    prepareSmokeConfig(config);
    const secrets = join(work, "secrets");
    mkdirSync(secrets);
    const ghToken = randomBytes(16).toString("hex");
    const operatorToken = randomBytes(16).toString("hex");
    const webhookSecret = randomBytes(16).toString("hex");
    writeFileSync(join(secrets, "gh_token"), `${ghToken}\n`);
    writeFileSync(join(secrets, "auth_token"), `${operatorToken}\n`);
    writeFileSync(join(secrets, "webhook_secret"), `${webhookSecret}\n`);
    const stubDir = join(work, "stub");
    mkdirSync(stubDir);
    writeFileSync(
      join(stubDir, "Caddyfile"),
      stubCaddyfile(ghToken, stubProjectFields(readFileSync("config.example/shared/project.yaml", "utf8"))),
    );

    must(["docker", "network", "create", smoke.network]);
    must(["docker", "volume", "create", smoke.volume]);

    const stub = smoke.start("github", [
      "--network-alias",
      "api.github.com",
      "-v",
      `${stubDir}/Caddyfile:/etc/caddy/Caddyfile:ro`,
      "caddy:latest",
    ]);
    const rootCert = "/data/caddy/pki/authorities/local/root.crt";
    const certDeadline = Date.now() + 60_000;
    while (capture(["docker", "exec", stub, "test", "-s", rootCert]).code !== 0) {
      if (!smoke.running(stub) || Date.now() > certDeadline) throw new Error("the GitHub stub did not create its CA");
      await Bun.sleep(500);
    }
    const ca = join(work, "ca.pem");
    must(["docker", "cp", `${stub}:${rootCert}`, ca]);

    const common = ["-e", "SSL_CERT_FILE=/smoke/ca.pem", "-v", `${ca}:/smoke/ca.pem:ro`, "-v", `${config}:/config:ro`];
    const fileSecrets = ["-v", `${secrets}:/smoke/secrets:ro`];
    const swarmSecrets = [
      "-v",
      `${join(secrets, "gh_token")}:/run/secrets/meerkat_gh_token:ro`,
      "-v",
      `${join(secrets, "auth_token")}:/run/secrets/meerkat_auth_token:ro`,
    ];

    const guardians = smoke.start("guardians", [
      "--init",
      "--network-alias",
      "guardians",
      ...common,
      ...fileSecrets,
      "-e",
      "GH_TOKEN_FILE=/smoke/secrets/gh_token",
      "-e",
      "MEERKAT_AUTH_TOKEN_FILE=/smoke/secrets/auth_token",
      "-v",
      `${smoke.volume}:/var/lib/meerkat-auth`,
      "-p",
      "127.0.0.1::7410",
      tags["meerkat-guardians"],
    ]);
    const daemon = smoke.start("council-daemon", [
      "--init",
      "--network-alias",
      "council-daemon",
      ...common,
      ...swarmSecrets,
      "-v",
      `${smoke.volume}:/var/lib/meerkat-auth`,
      "-p",
      "127.0.0.1::7421",
      tags["meerkat-council"],
      "daemon",
    ]);
    const app = smoke.start("council-app", [
      ...common,
      ...fileSecrets,
      "-e",
      "COUNCIL_WEBHOOK_SECRET_FILE=/smoke/secrets/webhook_secret",
      "-p",
      "127.0.0.1::7420",
      tags["meerkat-council"],
      "app",
    ]);
    const web = smoke.start("web", [
      ...common,
      ...swarmSecrets,
      "-e",
      "CONFIG_DIR=/config",
      "-e",
      "CONFIG_REPO=mouriya-s-lab/meerkat-config",
      "-e",
      "COUNCIL_URL=http://council-daemon:7421",
      "-e",
      "GUARDIANS_URL=http://guardians:7410",
      "-e",
      "DISPATCH_URL=http://127.0.0.1:9",
      "-p",
      "127.0.0.1::8088",
      tags["meerkat-web"],
    ]);

    const guardiansURL = smoke.port(guardians, 7410);
    const daemonURL = smoke.port(daemon, 7421);
    const appURL = smoke.port(app, 7420);
    const webURL = smoke.port(web, 8088);
    const operator = { Authorization: `Bearer ${operatorToken}` };

    await smoke.ready(guardians, `${guardiansURL}/v1/health`);
    expectStatus("guardians GET /v1/health", await request(`${guardiansURL}/v1/health`), 200);
    const guardiansAuth = expectStatus("guardians GET /v1/auth/status", await request(`${guardiansURL}/v1/auth/status`), 200);
    expectTrue("guardians auth status lists omp providers", isRecord(JSON.parse(guardiansAuth.body).omp));
    expectStatus(
      "guardians POST /v1/bases/smoke/rewarm without the operator token",
      await request(`${guardiansURL}/v1/bases/smoke/rewarm`, { method: "POST" }),
      401,
    );
    expectStatus(
      "guardians POST /v1/bases/smoke/rewarm with the operator token from MEERKAT_AUTH_TOKEN_FILE",
      await request(`${guardiansURL}/v1/bases/smoke/rewarm`, { method: "POST", headers: operator }),
      404,
    );

    await smoke.ready(daemon, `${daemonURL}/v1/health`);
    expectStatus("council daemon GET /v1/health (GH_TOKEN from /run/secrets accepted by the GitHub stub)", await request(`${daemonURL}/v1/health`), 200);
    const daemonAuth = expectStatus("council daemon GET /v1/auth/status", await request(`${daemonURL}/v1/auth/status`), 200);
    expectTrue("council auth status lists omp providers", isRecord(JSON.parse(daemonAuth.body).omp));
    expectStatus(
      "council daemon POST /v1/queue/rebuild without the operator token",
      await request(`${daemonURL}/v1/queue/rebuild`, { method: "POST" }),
      401,
    );
    expectStatus(
      "council daemon POST /v1/queue/rebuild with the operator token from /run/secrets",
      await request(`${daemonURL}/v1/queue/rebuild`, { method: "POST", headers: operator }),
      202,
    );

    for (const [name, agentDir] of [
      [daemon, "/var/lib/meerkat-council/omp"],
      [guardians, "/var/lib/meerkat-guardians/omp"],
    ] as const) {
      const probe = capture([
        "docker",
        "exec",
        name,
        "sh",
        "-c",
        `test -d /var/lib/meerkat-auth/omp && test -d /var/lib/meerkat-auth/agy && test "$(readlink ${agentDir}/agent.db)" = /var/lib/meerkat-auth/omp/agent.db && test -f ${agentDir}/config.yml`,
      ]);
      expectTrue(`${name} links ${agentDir}/agent.db into /var/lib/meerkat-auth/omp`, probe.code === 0);
    }

    const ping = '{"zen":"smoke"}';
    await smoke.ready(app, `${appURL}/webhook`, 405);
    expectStatus(
      "council app POST /webhook ping signed with COUNCIL_WEBHOOK_SECRET_FILE",
      await request(`${appURL}/webhook`, {
        method: "POST",
        headers: { "X-GitHub-Event": "ping", "X-Hub-Signature-256": signature(webhookSecret, ping) },
        body: ping,
      }),
      200,
    );
    expectStatus(
      "council app POST /webhook with a wrong signature",
      await request(`${appURL}/webhook`, {
        method: "POST",
        headers: { "X-GitHub-Event": "ping", "X-Hub-Signature-256": signature("wrong", ping) },
        body: ping,
      }),
      401,
    );
    const agenda = mapping(
      mapping(Bun.YAML.parse(readFileSync("config.example/shared/repos.yaml", "utf8")), "shared/repos.yaml").agenda,
      "shared/repos.yaml agenda",
    ).repo;
    const issueEvent = JSON.stringify({ action: "edited", repository: { full_name: agenda }, issue: { number: 999999 } });
    expectStatus(
      "council app forwards a signed issues event to the daemon",
      await request(`${appURL}/webhook`, {
        method: "POST",
        headers: { "X-GitHub-Event": "issues", "X-Hub-Signature-256": signature(webhookSecret, issueEvent) },
        body: issueEvent,
      }),
      202,
    );

    await smoke.ready(web, `${webURL}/`);
    const index = expectStatus("web GET /", await request(`${webURL}/`), 200);
    expectTrue("web GET / serves the packaged site", index.body === readFileSync(join(site, "index.html"), "utf8"));
    const meerkatYaml = expectStatus(
      "web GET /config/meerkat/meerkat.yaml",
      await request(`${webURL}/config/meerkat/meerkat.yaml`),
      200,
    );
    expectTrue(
      "web serves the mounted meerkat.yaml",
      meerkatYaml.body === readFileSync(join(config, "meerkat/meerkat.yaml"), "utf8"),
    );
    expectStatus("web GET /config/.git/HEAD", await request(`${webURL}/config/.git/HEAD`), 404);
    expectStatus("web GET /config/council/runtime.yaml", await request(`${webURL}/config/council/runtime.yaml`), 404);
    expectStatus(
      "web POST /council/v1/events",
      await request(`${webURL}/council/v1/events`, { method: "POST", body: "{}" }),
      403,
    );
    expectStatus("web GET /council/v1/health", await request(`${webURL}/council/v1/health`), 200);
    expectStatus("web GET /guardians/v1/health", await request(`${webURL}/guardians/v1/health`), 200);
    expectStatus(
      "web POST /council/v1/queue/rebuild injects MEERKAT_AUTH_TOKEN from /run/secrets",
      await request(`${webURL}/council/v1/queue/rebuild`, { method: "POST" }),
      202,
    );
    expectStatus(
      "web GET /gh/rate_limit sends GH_TOKEN from /run/secrets to the GitHub API",
      await request(`${webURL}/gh/rate_limit`),
      200,
    );
    console.log("smoke: all container checks passed");
    return 0;
  } catch (error) {
    console.error(`smoke: ${error instanceof Error ? error.message : String(error)}`);
    smoke.dumpLogs();
    return 1;
  } finally {
    smoke.cleanup();
  }
};

const runCheck = async (target: CheckTarget): Promise<number> => {
  switch (target) {
    case "pr":
      return runSteps(checkPrSteps);
    case "go":
      return runSteps(checkGoSteps);
    case "console":
      return runSteps(checkConsoleSteps);
    case "containers":
      return runContainerSmoke();
    case "full": {
      const go = runSteps(checkGoSteps);
      return go !== 0 ? go : runContainerSmoke();
    }
    default:
      return assertNever(target);
  }
};

const usage =
  "usage: bun scripts/ci.ts <plan|gate|check pr|go|console|containers|full> [--event NAME] [--before SHA] [--after SHA] [--changed-files LIST]";

const main = async (): Promise<number> => {
  const [command, target] = Bun.argv.slice(2);
  if (command === "plan") return runPlan();
  if (command === "gate") return runGate();
  if (command === "check" && target !== undefined && Object.hasOwn(checkTargets, target)) {
    return runCheck(checkTargets[target]);
  }
  throw new Error(usage);
};

if (import.meta.main) {
  try {
    process.exitCode = await main();
  } catch (error) {
    console.error(error instanceof Error ? error.message : String(error));
    process.exitCode = 2;
  }
}
