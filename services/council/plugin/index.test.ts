import { afterEach, beforeEach, expect, test } from "bun:test";
import { mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import meerkatCouncil from "./index.ts";

type Tool = { name: string; execute: (id: string, params: Record<string, unknown>, signal?: AbortSignal) => Promise<unknown> };

const chain: unknown = new Proxy(function () {}, { get: () => chain, apply: () => chain });

function load(context: Record<string, unknown>): Map<string, Tool> {
	const dir = mkdtempSync(join(tmpdir(), "council-plugin-"));
	const file = join(dir, "context.json");
	writeFileSync(file, JSON.stringify(context));
	process.env.MEERKAT_CONTEXT = file;
	const tools = new Map<string, Tool>();
	const pi = { zod: chain, on() {}, appendEntry() {}, registerTool: (t: Tool) => tools.set(t.name, t) };
	meerkatCouncil(pi as never);
	return tools;
}

const baseContext = {
	ref: "Org/Agenda#7",
	seat: "Judge",
	rights: ["arbitrate"],
	agendaRepo: "Org/Agenda",
	repos: { code: ["Org/Code"], design: [], omp: [] },
	userIssues: [],
	draft: null,
	escalation: null,
	categories: ["需求"],
	disputed: ["D7-01"],
};

const env = { ...process.env };
const realFetch = globalThis.fetch;
beforeEach(() => {
	Object.assign(process.env, {
		MEERKAT_KIND: "arbitrate",
		MEERKAT_COMPLETION_TOOLS: "meerkat_ruling",
		MEERKAT_CONTINUE: "continue",
		MEERKAT_META: "{}",
		MEERKAT_QA_URL: "http://qa.invalid/",
	});
});
afterEach(() => {
	process.env = { ...env };
	globalThis.fetch = realFetch;
});

test("an arbitrate-only seat without a repo-access.yaml entry loads and refuses repo lookups", async () => {
	const tools = load({ ...baseContext, repoAccess: { seat: "", default: "", others: null, content: null, note: "" } });
	const lookup = tools.get("meerkat_lookup_repo");
	expect(lookup).toBeDefined();
	expect(tools.get("meerkat_ruling")).toBeDefined();
	await expect(lookup!.execute("c1", { repo: "Org/Code", question: "q" })).rejects.toThrow("is not in the repo-access mapping");
});

test("a repo lookup sends the configured repository name and omits empty agent", async () => {
	const tools = load({ ...baseContext, repoAccess: { seat: "Judge", default: "m/a", others: [], content: ["code"], note: "" } });
	let sent: Record<string, unknown> = {};
	globalThis.fetch = (async (_url: string, init: RequestInit) => {
		sent = JSON.parse(String(init.body));
		return new Response(JSON.stringify({ session: "s", facts: "f" }), { status: 200 });
	}) as typeof fetch;
	await tools.get("meerkat_lookup_repo")!.execute("c1", { repo: " org/code ", question: "q", agent: "" });
	expect(sent).toEqual({ seat: "Judge", model: "m/a", repo: "Org/Code", question: "q", agenda: "Org/Agenda#7" });
});

test("a repo lookup includes agent when non-empty", async () => {
	const tools = load({ ...baseContext, repoAccess: { seat: "Judge", default: "m/a", others: [], content: ["code"], note: "" } });
	let sent: Record<string, unknown> = {};
	globalThis.fetch = (async (_url: string, init: RequestInit) => {
		sent = JSON.parse(String(init.body));
		return new Response(JSON.stringify({ session: "s", facts: "f" }), { status: 200 });
	}) as typeof fetch;
	await tools.get("meerkat_lookup_repo")!.execute("c1", { repo: "Org/Code", question: "q", agent: "qa-code" });
	expect(sent).toEqual({ seat: "Judge", model: "m/a", repo: "Org/Code", question: "q", agenda: "Org/Agenda#7", agent: "qa-code" });
});
