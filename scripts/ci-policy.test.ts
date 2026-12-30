import { describe, expect, test } from "bun:test";
import { cpSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, readlinkSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  checkPrSteps,
  classifyPath,
  computePlan,
  gateProblems,
  goModules,
  images,
  isDocsOnlyPlan,
  parsePlan,
  prepareSmokeConfig,
  renderSummary,
  shellScripts,
  suites,
  type CiPlan,
  type NeedsResults,
  type SuiteId,
} from "./ci";

const repoRoot = new URL("../", import.meta.url);
const workflowDir = new URL(".github/workflows/", repoRoot);
const script = new URL("./ci.ts", import.meta.url).pathname;
const prepareOmpScript = new URL("./prepare-omp-dir.sh", import.meta.url).pathname;
const exampleConfigDir = new URL("config.example/", repoRoot).pathname;

type Node = Record<string, unknown>;

const workflowSource = (name: string): string => readFileSync(new URL(`${name}.yml`, workflowDir), "utf8");

const asNode = (value: unknown, where: string): Node => {
  if (typeof value !== "object" || value === null || Array.isArray(value)) throw new Error(`${where} is not a mapping`);
  return value as Node;
};

const workflow = (name: string): Node => asNode(Bun.YAML.parse(workflowSource(name)), `${name}.yml`);
const triggers = (definition: Node): Node => asNode(definition.on, "on");
const jobs = (definition: Node): Record<string, Node> => asNode(definition.jobs, "jobs") as Record<string, Node>;
const steps = (job: Node): Node[] => (Array.isArray(job.steps) ? (job.steps as Node[]) : []);
const withInput = (step: Node): Node => (typeof step.with === "object" && step.with !== null ? (step.with as Node) : {});

const stringList = (value: unknown): string[] =>
  Array.isArray(value) ? value.filter((item): item is string => typeof item === "string") : [];

const runnerLabels = (job: Node): string[] => {
  const value = job["runs-on"];
  return typeof value === "string" ? [value] : stringList(value);
};

const stepUsing = (job: Node, prefix: string): Node => {
  const match = steps(job).find((step) => typeof step.uses === "string" && step.uses.startsWith(prefix));
  if (match === undefined) throw new Error(`no step uses ${prefix}`);
  return match;
};

const runs = (job: Node): string =>
  steps(job)
    .map((step) => step.run)
    .filter((run): run is string => typeof run === "string")
    .join("\n");

const workflowNames = readdirSync(workflowDir)
  .filter((name) => name.endsWith(".yml"))
  .map((name) => name.replace(/\.yml$/, ""));

const baseSha = "b".repeat(40);
const planFor = (changedFiles: readonly string[]): CiPlan => computePlan({ eventName: "push", before: baseSha, changedFiles });

const selection = (selected: readonly SuiteId[]): Record<SuiteId, boolean> => ({
  go: selected.includes("go"),
  console: selected.includes("console"),
  containers: selected.includes("containers"),
});

const everySuite = selection(suites);

const needsOf = (entries: Record<string, string>): NeedsResults =>
  Object.fromEntries(Object.entries(entries).map(([job, result]) => [job, { result }]));

const allSucceeded = needsOf({ plan: "success", go: "success", console: "success", containers: "success" });
const allSkipped = needsOf({ plan: "success", go: "skipped", console: "skipped", containers: "skipped" });

const planShape = (selected: readonly SuiteId[]): CiPlan => ({ full: false, reasons: ["fixture"], suites: selection(selected) });

const runCli = (cwd: string, args: readonly string[], env: Record<string, string> = {}) => {
  const inherited = Object.fromEntries(
    Object.entries(process.env).filter(
      (entry): entry is [string, string] =>
        entry[1] !== undefined &&
        !["EVENT_NAME", "GITHUB_EVENT_NAME", "BEFORE", "AFTER", "GITHUB_SHA", "GITHUB_OUTPUT", "GITHUB_STEP_SUMMARY", "NEEDS_JSON"].includes(entry[0]),
    ),
  );
  return Bun.spawnSync([process.execPath, script, ...args], { cwd, env: { ...inherited, ...env }, stdout: "pipe", stderr: "pipe" });
};

const withTempDir = (body: (dir: string) => void): void => {
  const dir = mkdtempSync(join(tmpdir(), "meerkat-ci-policy-"));
  try {
    body(dir);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
};

describe("rule 1: an unregistered path runs every suite", () => {
  test("paths outside the routing table force a full plan", () => {
    for (const path of ["LICENSE", "tools/new.sh", ".github/CODEOWNERS", "scripts/other.sh"]) {
      const plan = planFor([path]);
      expect(`${path}: ${plan.full}`).toBe(`${path}: true`);
      expect(plan.suites).toEqual(everySuite);
      expect(plan.reasons.join(" ")).toContain("unregistered path");
    }
  });

  test("a full plan wins over routed paths in the same push", () => {
    const plan = planFor(["apps/console/src/App.tsx", "LICENSE"]);
    expect(plan.full).toBe(true);
    expect(plan.suites).toEqual(everySuite);
  });
});

describe("rule 2: shared configuration runs every suite", () => {
  test("mise, the Go workspace, lockfiles, workflows and the planner force a full plan", () => {
    for (const path of [
      "mise.toml",
      "go.work",
      "go.work.sum",
      "bun.lock",
      ".github/workflows/pr.yml",
      ".github/workflows/ci.yml",
      ".github/workflows/release.yml",
      "scripts/ci.ts",
    ]) {
      const plan = planFor([path]);
      expect(`${path}: ${plan.full}`).toBe(`${path}: true`);
      expect(plan.suites).toEqual(everySuite);
    }
  });

  test("the planner and shared config are named in the reasons", () => {
    expect(planFor(["scripts/ci.ts"]).reasons.join(" ")).toContain("planner changed");
    expect(planFor(["go.work"]).reasons.join(" ")).toContain("shared config changed");
  });
});

describe("rule 3: a docs-only change keeps the PR test check and skips the heavy suites", () => {
  test("markdown at the root and component READMEs select no suite", () => {
    const plan = planFor(["README.md", "services/council/README.md", "services/qa/README.md", "apps/console/README.md", "packages/omprpc/README.md"]);
    expect(plan.full).toBe(false);
    expect(plan.suites).toEqual(selection([]));
    expect(isDocsOnlyPlan(plan)).toBe(true);
    expect(gateProblems({ plan, needs: allSkipped })).toEqual([]);
  });

  test("markdown that programs read is not documentation", () => {
    expect(classifyPath("config.example/council/omp/prompts/Argon.md")).toEqual({
      kind: "suites",
      suites: ["go", "console", "containers"],
    });
  });

  test("the plan command writes false outputs for every suite on a docs-only push", () => {
    withTempDir((dir) => {
      const output = join(dir, "github-output");
      writeFileSync(output, "");
      const result = runCli(dir, ["plan", "--event", "push", "--before", baseSha, "--changed-files", "README.md"], {
        GITHUB_OUTPUT: output,
      });
      expect(result.exitCode).toBe(0);
      expect(readFileSync(output, "utf8").trim().split("\n").sort()).toEqual(
        ["full=false", "go=false", "console=false", "containers=false"].sort(),
      );
      expect(parsePlan(JSON.parse(readFileSync(join(dir, "ci-plan.json"), "utf8")))).toEqual(planFor(["README.md"]));
    });
  });

  test("pr.yml has no path filter, so a docs-only pull request still produces test", () => {
    const pullRequest = asNode(triggers(workflow("pr")).pull_request, "pull_request");
    expect(Object.keys(pullRequest)).toEqual(["branches"]);
    expect(Object.keys(jobs(workflow("pr")))).toEqual(["test"]);
  });

  test("every ci.yml suite job runs only when the plan selects it", () => {
    const ci = jobs(workflow("ci"));
    for (const suite of suites) {
      expect(ci[suite].needs).toBe("plan");
      expect(ci[suite].if).toBe(`needs.plan.outputs.${suite} == 'true'`);
      expect(asNode(ci.plan.outputs, "plan.outputs")[suite]).toBe(`\${{ steps.plan.outputs.${suite} }}`);
    }
  });
});

describe("plan routing", () => {
  test("each component selects the suites that build or test it", () => {
    const cases: [string, readonly SuiteId[]][] = [
      ["packages/omprpc/rpc.go", ["go", "containers"]],
      ["services/council/internal/daemon/daemon.go", ["go", "containers"]],
      ["services/qa/plugin/index.ts", ["go", "containers"]],
      ["apps/console/App.tsx", ["console"]],
      ["apps/console/ext/meerkat-native/src/lib.rs", ["console"]],
      ["apps/console/deploy/install-macos.sh", ["console"]],
      ["apps/console/deploy/Caddyfile", ["containers"]],
      ["deploy/images/meerkat-web/Dockerfile", ["containers"]],
      ["deploy/compose.yaml", ["containers"]],
      ["config.example/shared/repos.yaml", ["go", "console", "containers"]],
      ["scripts/prepare-omp-dir.sh", ["go", "containers"]],
      ["scripts/ci-policy.test.ts", ["go"]],
    ];
    for (const [path, expected] of cases) {
      const plan = planFor([path]);
      expect(`${path}: ${plan.full}`).toBe(`${path}: false`);
      expect(`${path}: ${JSON.stringify(plan.suites)}`).toBe(`${path}: ${JSON.stringify(selection(expected))}`);
    }
  });

  test("scheduled, dispatched and base-less runs plan everything", () => {
    expect(computePlan({ eventName: "schedule", before: baseSha, changedFiles: ["README.md"] }).full).toBe(true);
    expect(computePlan({ eventName: "workflow_dispatch", before: baseSha, changedFiles: ["README.md"] }).full).toBe(true);
    expect(computePlan({ eventName: "push", before: null, changedFiles: null }).full).toBe(true);
    expect(computePlan({ eventName: "push", before: "0".repeat(40), changedFiles: null }).full).toBe(true);
    expect(computePlan({ eventName: "push", before: baseSha, changedFiles: [] }).full).toBe(true);
  });

  test("plan json round-trips and malformed plans are rejected", () => {
    const plan = planFor(["deploy/compose.yaml", "README.md"]);
    expect(parsePlan(JSON.parse(JSON.stringify(plan)))).toEqual(plan);
    expect(parsePlan({ full: false, reasons: [], suites: { go: true } })).toBeNull();
    expect(parsePlan(null)).toBeNull();
  });
});

describe("rule 4: the gate fails when a selected suite did not succeed", () => {
  test("a selected suite that failed, was cancelled, skipped or is missing fails the gate", () => {
    for (const result of ["failure", "cancelled", "skipped"]) {
      const problems = gateProblems({ plan: planShape(["containers"]), needs: { ...allSkipped, ...needsOf({ containers: result }) } });
      expect(problems.join(" ")).toContain(`suite containers is selected but its result is ${result}`);
    }
    const missing = gateProblems({ plan: planShape(["go"]), needs: needsOf({ plan: "success", console: "skipped", containers: "skipped" }) });
    expect(missing.join(" ")).toContain("suite go is selected but its result is missing");
  });

  test("an unselected suite must have been skipped", () => {
    const problems = gateProblems({ plan: planShape(["go"]), needs: { ...allSucceeded } });
    expect(problems.join(" ")).toContain("suite console is not selected but its result is success");
  });

  test("an empty selection that is not docs-only and a failed or missing plan fail", () => {
    expect(gateProblems({ plan: planShape([]), needs: allSkipped }).join(" ")).toContain("not docs-only");
    expect(gateProblems({ plan: planShape(["go"]), needs: { ...allSucceeded, ...needsOf({ plan: "failure" }) } }).join(" ")).toContain(
      "plan job result is failure",
    );
    expect(gateProblems({ plan: null, needs: allSucceeded }).join(" ")).toContain("unreadable");
  });

  test("the gate command exits non-zero on a failed selected suite and zero when every selected suite passed", () => {
    withTempDir((dir) => {
      const plan = planFor(["services/council/cmd/meerkat-council/main.go"]);
      writeFileSync(join(dir, "ci-plan.json"), JSON.stringify(plan));
      const summary = join(dir, "summary.md");
      writeFileSync(summary, "");
      const failed = runCli(dir, ["gate"], {
        NEEDS_JSON: JSON.stringify({ ...allSkipped, ...needsOf({ go: "success", containers: "failure" }) }),
        GITHUB_STEP_SUMMARY: summary,
      });
      expect(failed.exitCode).toBe(1);
      expect(failed.stderr.toString()).toContain("suite containers is selected but its result is failure");
      expect(readFileSync(summary, "utf8")).toContain("gate: **fail**");
      const passed = runCli(dir, ["gate"], {
        NEEDS_JSON: JSON.stringify({ ...allSkipped, ...needsOf({ go: "success", containers: "success" }) }),
      });
      expect(passed.exitCode).toBe(0);
      expect(passed.stdout.toString()).toContain("gate: **pass**");
    });
  });

  test("the gate command fails when the plan artifact is missing", () => {
    withTempDir((dir) => {
      const result = runCli(dir, ["gate"], { NEEDS_JSON: JSON.stringify(allSucceeded) });
      expect(result.exitCode).toBe(1);
      expect(result.stderr.toString()).toContain("ci-plan.json is missing or unreadable");
    });
  });

  test("the summary lists every suite with its result", () => {
    const plan = planShape(["go", "containers"]);
    const needs = { ...allSkipped, ...needsOf({ go: "success", containers: "cancelled" }) };
    const summary = renderSummary({ plan, needs }, gateProblems({ plan, needs }));
    expect(summary).toContain("| `containers` | yes | `cancelled` |");
    expect(summary).toContain("| `console` | no | `skipped` |");
    expect(summary).toContain("gate: **fail**");
  });
});

describe("rule 5: pr.yml is the single hosted test gate", () => {
  const definition = workflow("pr");
  const on = triggers(definition);

  test("it triggers only on pull requests to main and tree/** and on the merge queue", () => {
    expect(Object.keys(on).sort()).toEqual(["merge_group", "pull_request"]);
    expect(stringList(asNode(on.pull_request, "pull_request").branches)).toEqual(["main", "tree/**"]);
    expect(on.merge_group).toBeNull();
  });

  test("it has no path filter and no continue-on-error", () => {
    const source = workflowSource("pr");
    expect(source).not.toMatch(/^\s*paths(-ignore)?:/m);
    expect(source).not.toContain("continue-on-error");
  });

  test("its only job is test on ubuntu-24.04, checked out without credentials, running check:pr", () => {
    const job = jobs(definition).test;
    expect(job.name).toBe("test");
    expect(runnerLabels(job)).toEqual(["ubuntu-24.04"]);
    expect(typeof job["timeout-minutes"]).toBe("number");
    expect(withInput(stepUsing(job, "actions/checkout@"))["persist-credentials"]).toBe(false);
    expect(withInput(stepUsing(job, "mouriya-devops/ci/actions/mise-check@")).task).toBe("check:pr");
  });
});

describe("ci.yml", () => {
  const definition = workflow("ci");
  const ci = jobs(definition);

  test("it runs on main and tree/** pushes, a schedule and manual dispatch", () => {
    const on = triggers(definition);
    expect(Object.keys(on).sort()).toEqual(["push", "schedule", "workflow_dispatch"]);
    const push = asNode(on.push, "push");
    expect(Object.keys(push)).toEqual(["branches"]);
    expect(stringList(push.branches)).toEqual(["main", "tree/**"]);
  });

  test("it has the plan, one job per suite and the gate", () => {
    expect(Object.keys(ci).sort()).toEqual(["gate", "plan", ...suites].sort());
  });

  test("the plan diffs the push and publishes its artifact", () => {
    const planStep = steps(ci.plan).find((step) => step.run === "bun scripts/ci.ts plan");
    expect(Object.keys(asNode(planStep?.env, "plan env")).sort()).toEqual(["AFTER", "BEFORE", "EVENT_NAME"]);
    expect(withInput(stepUsing(ci.plan, "actions/checkout@"))["fetch-depth"]).toBe(0);
    expect(withInput(stepUsing(ci.plan, "actions/upload-artifact@")).name).toBe("ci-plan");
  });

  test("each suite runs its own mise task on the runner that can build it", () => {
    const runners: Record<SuiteId, string> = { go: "ubuntu-24.04", console: "macos-latest", containers: "ubuntu-24.04" };
    const parsedMise = Bun.TOML.parse(readFileSync(new URL("mise.toml", repoRoot), "utf8")) as Node;
    const tasks = asNode(parsedMise.tasks, "tasks");
    for (const suite of suites) {
      expect(runnerLabels(ci[suite])).toEqual([runners[suite]]);
      const task = withInput(stepUsing(ci[suite], "mouriya-devops/ci/actions/mise-check@")).task;
      expect(task).toBe(`check:${suite}`);
      expect(stringList(asNode(tasks[`check:${suite}`], `task check:${suite}`).run)).toEqual([`bun scripts/ci.ts check ${suite}`]);
    }
  });

  test("the gate always runs on the plan artifact and every needs result", () => {
    const gate = ci.gate;
    expect(gate.if).toBe("always()");
    expect(stringList(gate.needs).sort()).toEqual(["plan", ...suites].sort());
    expect(withInput(stepUsing(gate, "actions/download-artifact@")).name).toBe("ci-plan");
    const gateStep = steps(gate).find((step) => step.run === "bun scripts/ci.ts gate");
    expect(asNode(gateStep?.env, "gate env").NEEDS_JSON).toBe("${{ toJSON(needs) }}");
  });
});

describe("release.yml", () => {
  const definition = workflow("release");
  const release = jobs(definition);
  const imageOf = (job: Node): string[] => {
    const matrix = asNode(asNode(job.strategy ?? { matrix: {} }, "strategy").matrix ?? {}, "matrix");
    const fromMatrix = runs(job).includes('deploy/images/$IMAGE/Dockerfile') ? stringList(matrix.image) : [];
    const literal = images.filter((image) => runs(job).includes(`deploy/images/${image}/Dockerfile`));
    return [...fromMatrix, ...literal];
  };
  const publishers = Object.entries(release).filter(([, job]) => imageOf(job).length > 0);

  test("it releases from main pushes and manual dispatch only", () => {
    const on = triggers(definition);
    expect(Object.keys(on).sort()).toEqual(["push", "workflow_dispatch"]);
    expect(stringList(asNode(on.push, "push").branches)).toEqual(["main"]);
    expect(asNode(definition.concurrency, "concurrency")).toEqual({ group: "release-meerkat-images", "cancel-in-progress": false });
  });

  test("every image is pushed to ghcr.io with the GITHUB_TOKEN as its short sha and latest", () => {
    expect(publishers.flatMap(([, job]) => imageOf(job)).sort()).toEqual([...images].sort());
    for (const [id, job] of publishers) {
      expect(`${id}: ${asNode(job.permissions, `${id}.permissions`).packages}`).toBe(`${id}: write`);
      const script = runs(job);
      expect(script).toContain("docker login ghcr.io");
      expect(script).toContain('-t "$repository:${GITHUB_SHA::7}" -t "$repository:latest"');
      expect(script).toContain("--push");
    }
  });

  test("the deployment is created after every image push, for the meerkat environment", () => {
    const deployment = release.deployment;
    expect(stringList(deployment.needs).sort()).toEqual(publishers.map(([id]) => id).sort());
    expect(asNode(deployment.permissions, "deployment.permissions").deployments).toBe("write");
    const script = runs(deployment);
    expect(script).toContain('gh api "repos/$GITHUB_REPOSITORY/deployments" --input -');
    expect(script).toContain('environment: "meerkat"');
    expect(script).toContain("required_contexts: []");
    expect(script).toContain("auto_merge: false");
    const imageRefs = [...script.matchAll(/"(meerkat-[a-z]+)": "\\\(\$registry\)\/\1:\\\(\$tag\)"/g)].map((match) => match[1]);
    expect(imageRefs.sort()).toEqual([...images].sort());
  });

  test("only the publishing and deployment jobs hold write permissions", () => {
    expect(asNode(definition.permissions, "permissions")).toEqual({ contents: "read" });
    for (const [id, job] of Object.entries(release)) {
      const writes = Object.entries(asNode(job.permissions ?? {}, `${id}.permissions`))
        .filter(([, level]) => level === "write")
        .map(([scope]) => scope);
      const expected = id === "deployment" ? ["deployments"] : publishers.some(([publisher]) => publisher === id) ? ["packages"] : [];
      expect(`${id}: ${writes.join(",")}`).toBe(`${id}: ${expected.join(",")}`);
    }
  });
});

describe("public repository workflow policy", () => {
  test("every job runs on a GitHub-hosted runner", () => {
    for (const name of workflowNames) {
      for (const [id, job] of Object.entries(jobs(workflow(name)))) {
        for (const label of runnerLabels(job)) {
          expect(`${name}.yml:${id}: ${label}`).toMatch(/: (ubuntu-24\.04|macos-latest)$/);
        }
      }
    }
  });

  test("no workflow reads a secret other than the GITHUB_TOKEN", () => {
    for (const name of workflowNames) {
      const secrets = [...workflowSource(name).matchAll(/secrets\.([A-Za-z0-9_]+)/g)].map((match) => match[1]);
      for (const secret of secrets) expect(`${name}.yml: ${secret}`).toBe(`${name}.yml: GITHUB_TOKEN`);
    }
  });

  test("every checkout drops its credentials and no step may fail silently", () => {
    for (const name of workflowNames) {
      expect(workflowSource(name)).not.toContain("continue-on-error");
      for (const [id, job] of Object.entries(jobs(workflow(name)))) {
        for (const step of steps(job).filter((candidate) => String(candidate.uses ?? "").startsWith("actions/checkout@"))) {
          expect(`${name}.yml:${id}: ${withInput(step)["persist-credentials"]}`).toBe(`${name}.yml:${id}: false`);
        }
      }
    }
  });

  test("every push trigger is limited to main or tree/**", () => {
    for (const name of workflowNames) {
      const on = triggers(workflow(name));
      if (!("push" in on)) continue;
      const branches = stringList(asNode(on.push, `${name}.yml push`).branches);
      expect(`${name}.yml: ${branches.length}`).not.toBe(`${name}.yml: 0`);
      for (const branch of branches) expect(`${name}.yml: ${branch}`).toMatch(/: (main|tree\/\*\*)$/);
    }
  });
});

describe("mise and the fast gate", () => {
  const parsed = Bun.TOML.parse(readFileSync(new URL("mise.toml", repoRoot), "utf8")) as Node;
  const tasks = asNode(parsed.tasks, "tasks");

  test("the toolchain is go, bun and yq at their latest versions", () => {
    expect(asNode(parsed.tools, "tools")).toEqual({ go: "latest", bun: "latest", yq: "latest" });
  });

  test("check:pr runs the fast gate and check adds the standalone modules and the container smoke", () => {
    expect(stringList(asNode(tasks["check:pr"], "check:pr").run)).toEqual(["bun scripts/ci.ts check pr"]);
    const check = asNode(tasks.check, "check");
    expect(stringList(check.depends)).toEqual(["check:pr"]);
    expect(stringList(check.run)).toEqual(["bun scripts/ci.ts check full"]);
  });

  test("the fast gate runs the policy tests first, then Go, both plugins and every shell script", () => {
    expect(checkPrSteps.map((step) => `${step.cwd}: ${step.command.join(" ")}`)).toEqual([
      ".: bun test ./scripts/ci-policy.test.ts",
      `.: go test -race -count=1 ${goModules.map((module) => `./${module}/...`).join(" ")}`,
      "services/council/plugin: bun test",
      "services/qa/plugin: bun test",
      ...shellScripts.map((path) => `.: sh -n ${path}`),
    ]);
    expect(images).toEqual(["meerkat-council", "meerkat-qa", "meerkat-web"]);
    expect(goModules).toEqual([
      "packages/omprpc",
      "packages/agentrpc",
      "packages/acprpc",
      "packages/authbridge",
      "services/council",
      "services/qa",
    ]);
    for (const image of images) expect(shellScripts).toContain(`deploy/images/${image}/entrypoint.sh`);
  });
});

describe("prepare-omp-dir.sh", () => {
  test("prepares omp directories for qa and council and links credentials", () => {
    withTempDir((dir) => {
      const configRoot = join(dir, "config");
      const credDir = join(dir, "cred");
      cpSync(exampleConfigDir, configRoot, { recursive: true });
      mkdirSync(credDir, { recursive: true });
      writeFileSync(join(credDir, "agent.db"), "db");
      writeFileSync(join(credDir, "models.yml"), "providers: {}\n");

      for (const component of ["qa", "council"] as const) {
        const agentDir = join(dir, `omp-${component}`);
        const runtimePath = join(configRoot, component, "runtime.yaml");
        const runtime = asNode(Bun.YAML.parse(readFileSync(runtimePath, "utf8")), runtimePath);
        const omp = asNode(runtime.omp, `${component}.omp`);
        omp.agentDir = agentDir;
        writeFileSync(runtimePath, `${JSON.stringify(runtime, null, 2)}\n`);

        const result = Bun.spawnSync(["sh", prepareOmpScript, component, configRoot], {
          env: { ...process.env, MEERKAT_OMP_CRED_DIR: credDir },
          stdout: "pipe",
          stderr: "pipe",
        });
        expect(result.exitCode).toBe(0);
        expect(result.stdout.toString().trim()).toBe(`prepared ${component} ${agentDir}`);
        expect(readFileSync(join(agentDir, "config.yml"), "utf8")).toBe(
          readFileSync(join(configRoot, component, "omp/config.yml"), "utf8"),
        );
        for (const name of ["agent.db", "agent.db-wal", "agent.db-shm", "models.yml"]) {
          expect(readlinkSync(join(agentDir, name))).toBe(join(credDir, name));
        }
      }
    });
  });

  test("rejects guardians and invalid arguments with exit code 2 and updated usage", () => {
    withTempDir((dir) => {
      const rejected = Bun.spawnSync(["sh", prepareOmpScript, "guardians", dir], {
        stdout: "pipe",
        stderr: "pipe",
      });
      expect(rejected.exitCode).toBe(2);
      expect(rejected.stderr.toString()).toContain("<council|qa> <config-root>");
      expect(rejected.stderr.toString()).not.toContain("guardians");

      const wrongArity = Bun.spawnSync(["sh", prepareOmpScript, "qa"], {
        stdout: "pipe",
        stderr: "pipe",
      });
      expect(wrongArity.exitCode).toBe(2);
      expect(wrongArity.stderr.toString()).toContain("<council|qa> <config-root>");
    });
  });
});

describe("container smoke configuration", () => {
  test("prepareSmokeConfig rewrites council qaURL and qa container runtime paths", () => {
    withTempDir((dir) => {
      const smokeConfig = join(dir, "config");
      prepareSmokeConfig(smokeConfig, exampleConfigDir);

      const council = asNode(
        Bun.YAML.parse(readFileSync(join(smokeConfig, "council/runtime.yaml"), "utf8")),
        "council/runtime.yaml",
      );
      expect(council.qaURL).toBe("http://qa:7410");
      expect(Object.keys(council).filter((key) => key.endsWith("URL"))).toEqual(["qaURL"]);

      const qa = asNode(
        Bun.YAML.parse(readFileSync(join(smokeConfig, "qa/runtime.yaml"), "utf8")),
        "qa/runtime.yaml",
      );
      expect(qa.listen).toBe("0.0.0.0:7410");
      expect(qa.sessionsDir).toBe("/var/lib/meerkat-qa/sessions");
      expect(qa.checkoutsDir).toBe("/var/lib/meerkat-qa/checkouts");
      const qaOmp = asNode(qa.omp, "qa/runtime.yaml omp");
      expect(qaOmp.agentDir).toBe("/var/lib/meerkat-qa/omp");
      expect(qaOmp.extension).toBe("/opt/meerkat-qa/plugin/index.ts");
    });
  });
});
