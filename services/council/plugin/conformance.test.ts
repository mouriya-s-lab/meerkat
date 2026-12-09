import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { checkDeliver, emptyDeliverFields, isCodeRepo } from "./validate.ts";
import { type Kind, type Loaded, type LoadSpec, goalToolOf, guardiansBase, loadPlugin, recordedTools, serializeGolden, type ToolResult } from "./testkit/load.ts";

const dataDir = join(import.meta.dir, "..", "internal", "mcptools", "testdata");
const kinds: Kind[] = ["draft", "vote", "revise", "arbitrate"];

type Expect = { ok: string } | { error: string };

interface ManifestEntry {
	name: string;
	kind: Kind;
	context: string;
	golden: string;
}

interface GuardiansFixture {
	request: Record<string, unknown>;
	status: number;
	body: string;
}

interface IssueFixture {
	issue: { number: number } & Record<string, unknown>;
	comments: unknown[];
}

interface Case {
	name: string;
	kind: Kind;
	context: string;
	tool: string;
	params: Record<string, unknown>;
	expect: Expect;
	guardians?: GuardiansFixture;
	issue?: IssueFixture;
}

interface DeliverData {
	emptyDeliverFields: { name: string; repo: string; title: string; body: string; expect: string[] }[];
	checkDeliver: { name: string; repos: string[]; id: string; deliver?: { repo: string; title: string; body: string } | null; expect: { ok: true } | { error: string } }[];
	isCodeRepo: { name: string; repos: string[]; repo: string; expect: boolean }[];
}

const readJson = <T>(file: string): T => JSON.parse(readFileSync(join(dataDir, file), "utf8")) as T;
const dataPath = (file: string): string => join(dataDir, file);
const isOk = (e: Expect): e is { ok: string } => "ok" in e;

interface Call {
	url: string;
	init: RequestInit & { timeout?: false };
}

const realFetch = globalThis.fetch;
const savedToken = process.env.GH_TOKEN;

function stubFetch(handler: (url: string, calls: Call[]) => Response): Call[] {
	const calls: Call[] = [];
	globalThis.fetch = (async (input: string | URL | Request, init?: RequestInit) => {
		const url = String(input);
		calls.push({ url, init: (init ?? {}) as Call["init"] });
		return handler(url, calls);
	}) as typeof fetch;
	return calls;
}

const json = (value: unknown, headers: Record<string, string> = {}): Response => new Response(JSON.stringify(value), { status: 200, headers });

beforeEach(() => {
	process.env.GH_TOKEN = "test-token";
});

afterEach(() => {
	globalThis.fetch = realFetch;
	if (savedToken === undefined) delete process.env.GH_TOKEN;
	else process.env.GH_TOKEN = savedToken;
});

type Settled = { tag: "result"; result: ToolResult } | { tag: "threw"; error: unknown };

const settle = (run: Promise<ToolResult>): Promise<Settled> =>
	run.then(
		(result): Settled => ({ tag: "result", result }),
		(error: unknown): Settled => ({ tag: "threw", error }),
	);

function expectOutcome(settled: Settled, want: Expect): void {
	if (isOk(want)) {
		expect(settled.tag).toBe("result");
		if (settled.tag === "result") expect(settled.result.content).toEqual([{ type: "text", text: want.ok }]);
		return;
	}
	expect(settled.tag).toBe("threw");
	if (settled.tag === "threw") {
		expect(settled.error).toBeInstanceOf(Error);
		expect((settled.error as Error).message).toBe(want.error);
	}
}

function tool(loaded: Loaded, name: string) {
	const found = loaded.tools.find(t => t.name === name);
	if (found === undefined) throw new Error(`tool ${name} is not registered: [${loaded.tools.map(t => t.name).join(", ")}]`);
	return found;
}

const proxyReadsURL = `${guardiansBase}/v1/proxy-reads`;

describe("tool list goldens", () => {
	const manifest = readJson<ManifestEntry[]>("golden.json");

	test("the manifest names every kind and uses unique names and golden files", () => {
		expect(new Set(manifest.map(e => e.kind))).toEqual(new Set(kinds));
		expect(new Set(manifest.map(e => e.name)).size).toBe(manifest.length);
		expect(new Set(manifest.map(e => e.golden)).size).toBe(manifest.length);
	});

	for (const entry of manifest) {
		test(`${entry.kind}: ${entry.name}`, () => {
			const actual = serializeGolden(recordedTools(loadPlugin({ kind: entry.kind, contextFile: dataPath(entry.context) })));
			const file = dataPath(entry.golden);
			if (process.env.UPDATE_GOLDEN === "1") {
				mkdirSync(dirname(file), { recursive: true });
				writeFileSync(file, actual);
			}
			expect(actual).toBe(readFileSync(file, "utf8"));
		});
	}
});

describe("tool cases", () => {
	const cases = readJson<Case[]>("cases.json");

	test("case names are unique", () => {
		expect(new Set(cases.map(c => c.name)).size).toBe(cases.length);
	});

	test("every kind's goal tool and both reading tools have an accepted and a refused case", () => {
		const accepted = new Set(cases.filter(c => isOk(c.expect)).map(c => `${c.kind}/${c.tool}`));
		const refused = new Set(cases.filter(c => !isOk(c.expect)).map(c => `${c.kind}/${c.tool}`));
		for (const kind of kinds) {
			expect(accepted.has(`${kind}/${goalToolOf(kind)}`)).toBe(true);
			expect(refused.has(`${kind}/${goalToolOf(kind)}`)).toBe(true);
		}
		for (const name of ["meerkat_read_issue", "meerkat_proxy_read"]) {
			expect(cases.some(c => c.tool === name && isOk(c.expect))).toBe(true);
			expect(cases.some(c => c.tool === name && !isOk(c.expect))).toBe(true);
		}
	});

	for (const c of cases) {
		test(c.name, async () => {
			const loaded = loadPlugin({ kind: c.kind, contextFile: dataPath(c.context) });
			const context = readJson<{ agendaRepo: string }>(c.context);
			const issueURL = c.issue === undefined ? "" : `https://api.github.com/repos/${context.agendaRepo}/issues/${c.issue.issue.number}`;
			const calls = stubFetch(url => {
				if (c.guardians !== undefined && url === proxyReadsURL) return new Response(c.guardians.body, { status: c.guardians.status });
				if (c.issue !== undefined && url === issueURL) return json(c.issue.issue);
				if (c.issue !== undefined && url === `${issueURL}/comments?per_page=100`) return json(c.issue.comments);
				throw new Error(`unexpected fetch ${url}`);
			});

			expectOutcome(await settle(tool(loaded, c.tool).execute("call-1", c.params)), c.expect);

			if (c.guardians !== undefined) {
				expect(calls.map(call => call.url)).toEqual([proxyReadsURL]);
				const init = calls[0].init;
				expect(init.method).toBe("POST");
				expect(init.headers).toEqual({ "Content-Type": "application/json" });
				expect(JSON.parse(String(init.body))).toEqual(c.guardians.request);
				expect(init.body).toBe(JSON.stringify(c.guardians.request));
			} else if (c.issue !== undefined) {
				if (isOk(c.expect)) expect(calls.map(call => call.url)).toEqual([issueURL, `${issueURL}/comments?per_page=100`]);
			} else {
				expect(calls).toEqual([]);
			}
		});
	}
});

describe("deliver validation", () => {
	const data = readJson<DeliverData>("deliver.json");

	for (const c of data.emptyDeliverFields) {
		test(`emptyDeliverFields: ${c.name}`, () => {
			expect(emptyDeliverFields(c.repo, c.title, c.body)).toEqual(c.expect);
		});
	}

	for (const c of data.checkDeliver) {
		test(`checkDeliver: ${c.name}`, () => {
			expect(checkDeliver({ repos: c.repos }, c.id, c.deliver)).toBe("error" in c.expect ? c.expect.error : null);
		});
	}

	for (const c of data.isCodeRepo) {
		test(`isCodeRepo: ${c.name}`, () => {
			expect(isCodeRepo({ repos: c.repos }, c.repo)).toBe(c.expect);
		});
	}
});

describe("plugin loading", () => {
	const spec = (over: Partial<LoadSpec>): LoadSpec => ({ kind: "arbitrate", contextFile: dataPath("contexts/arbitrate-single.json"), ...over });

	test("an unknown kind is refused", () => {
		expect(() => loadPlugin(spec({ kind: "review" as Kind }))).toThrow("meerkat-council plugin: MEERKAT_KIND review is not draft, vote, revise or arbitrate");
	});

	const missing: [string, Partial<LoadSpec>][] = [
		["MEERKAT_GOAL_TOOLS", { goalTools: "" }],
		["MEERKAT_CONTINUE", { continueText: "" }],
		["MEERKAT_META", { meta: "" }],
		["MEERKAT_GUARDIANS_URL", { guardiansURL: "" }],
		["MEERKAT_CONTEXT", { contextFile: "" }],
	];
	for (const [name, over] of missing) {
		test(`an empty ${name} is refused`, () => {
			expect(() => loadPlugin(spec(over))).toThrow(`meerkat-council plugin: ${name} is not set`);
		});
	}

	test("the loader leaves the process environment as it found it", () => {
		const before = process.env.MEERKAT_KIND;
		loadPlugin(spec({}));
		expect(process.env.MEERKAT_KIND).toBe(before);
	});

	test("session start records the meerkat-meta entry", () => {
		const loaded = loadPlugin(spec({ meta: '{"seat":"Judge","round":2}' }));
		expect(loaded.meta).toEqual([]);
		loaded.emit("session_start");
		expect(loaded.meta).toEqual([{ seat: "Judge", round: 2 }]);
	});

	test("a session keeps being continued until a goal tool succeeds", async () => {
		const loaded = loadPlugin(spec({ continueText: "keep going" }));
		const want = { continue: true, additionalContext: "keep going" };
		expect(loaded.emit("session_stop")).toEqual(want);
		await settle(tool(loaded, "meerkat_ruling").execute("c1", { rows: [] }));
		expect(loaded.emit("session_stop")).toEqual(want);
		expectOutcome(await settle(tool(loaded, "meerkat_ruling").execute("c2", { rows: [{ row: "D7-01", category: "intent" }] })), { ok: "recorded" });
		expect(loaded.emit("session_stop")).toBeUndefined();
	});

	test("a successful call of a tool that is not a goal tool does not end the session", async () => {
		const loaded = loadPlugin(spec({ goalTools: "meerkat_other" }));
		expectOutcome(await settle(tool(loaded, "meerkat_ruling").execute("c1", { rows: [{ row: "D7-01", category: "intent" }] })), { ok: "recorded" });
		expect(loaded.emit("session_stop")).toEqual({ continue: true, additionalContext: "continue the task" });
	});
});

describe("transport", () => {
	const draftFull = (over: Partial<LoadSpec> = {}) => loadPlugin({ kind: "draft", contextFile: dataPath("contexts/agenda-full.json"), ...over });
	const issueBody = { title: "T", state: "open", body: "B", user: { login: "u" } };

	test("a proxy read posts to the guardians URL without trailing slashes, forwards the abort signal and disables the fetch timeout", async () => {
		const loaded = draftFull({ guardiansURL: `${guardiansBase}///` });
		const calls = stubFetch(() => json({ session: "s", facts: "f" }));
		const controller = new AbortController();
		await tool(loaded, "meerkat_proxy_read").execute("c1", { repo: "Org/Code", question: "q" }, controller.signal);
		expect(calls.map(c => c.url)).toEqual([proxyReadsURL]);
		expect(calls[0].init.signal).toBe(controller.signal);
		expect(calls[0].init.timeout).toBe(false);
	});

	test("an issue read sends the token and follows comment pages", async () => {
		const loaded = draftFull();
		const next = "https://api.github.com/repositories/1/issues/7/comments?per_page=100&page=2";
		const calls = stubFetch(url => {
			if (url === "https://api.github.com/repos/Org/Agenda/issues/7") return json(issueBody);
			if (url === "https://api.github.com/repos/Org/Agenda/issues/7/comments?per_page=100") {
				return json([{ id: 1, body: "one", created_at: "t1", user: { login: "a" } }], { link: `<${next}>; rel="next", <https://api.github.com/x>; rel="last"` });
			}
			if (url === next) return json([{ id: 2, body: "two", created_at: "t2", user: null }]);
			throw new Error(`unexpected fetch ${url}`);
		});
		const result = await tool(loaded, "meerkat_read_issue").execute("c1", { ref: "Org/Agenda#7" });
		expect(result.content).toEqual([{ type: "text", text: "# T\n\nOrg/Agenda#7 · open · by u\n\nB\n\n---\n## comment 1 by a at t1\n\none\n\n---\n## comment 2 by ? at t2\n\ntwo" }]);
		expect(calls).toHaveLength(3);
		for (const call of calls) {
			expect(call.init.headers).toEqual({ Authorization: "Bearer test-token", Accept: "application/vnd.github+json", "X-GitHub-Api-Version": "2022-11-28" });
		}
	});

	test("a GitHub error on the issue is reported with its status and body", async () => {
		const loaded = draftFull();
		stubFetch(() => new Response('{"message":"Not Found"}', { status: 404 }));
		expectOutcome(await settle(tool(loaded, "meerkat_read_issue").execute("c1", { ref: "Org/Agenda#7" })), { error: 'GitHub GET repos/Org/Agenda/issues/7: 404 {"message":"Not Found"}' });
	});

	test("a GitHub error on the comments is reported with their path", async () => {
		const loaded = draftFull();
		stubFetch(url => (url.endsWith("/comments?per_page=100") ? new Response("oops", { status: 500 }) : json(issueBody)));
		expectOutcome(await settle(tool(loaded, "meerkat_read_issue").execute("c1", { ref: "Org/Agenda#7" })), { error: "GitHub GET repos/Org/Agenda/issues/7/comments?per_page=100: 500 oops" });
	});

	test("an issue read without GH_TOKEN fails before any request", async () => {
		const loaded = draftFull();
		delete process.env.GH_TOKEN;
		const calls = stubFetch(() => json(issueBody));
		expectOutcome(await settle(tool(loaded, "meerkat_read_issue").execute("c1", { ref: "Org/Agenda#7" })), { error: "meerkat-council plugin: GH_TOKEN is not set" });
		expect(calls).toEqual([]);
	});
});
