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
	humanIssues: [],
	draft: null,
	escalation: null,
	categories: ["intent"],
	disputed: ["D7-01"],
};

const env = { ...process.env };
const realFetch = globalThis.fetch;
beforeEach(() => {
	Object.assign(process.env, {
		MEERKAT_KIND: "arbitrate",
		MEERKAT_GOAL_TOOLS: "meerkat_ruling",
		MEERKAT_CONTINUE: "continue",
		MEERKAT_META: "{}",
		MEERKAT_GUARDIANS_URL: "http://guardians.invalid/",
	});
});
afterEach(() => {
	process.env = { ...env };
	globalThis.fetch = realFetch;
});

test("an arbitrate-only seat without a proxy-readers.yaml entry loads and refuses proxy reads", async () => {
	const tools = load({ ...baseContext, proxy: { seat: "", default: "", others: null, content: null, note: "" } });
	const read = tools.get("meerkat_proxy_read");
	expect(read).toBeDefined();
	expect(tools.get("meerkat_ruling")).toBeDefined();
	await expect(read!.execute("c1", { repo: "Org/Code", question: "q" })).rejects.toThrow("is not in the proxy-read mapping");
});

test("a proxy read sends the configured repository name, whatever case the seat typed", async () => {
	const tools = load({ ...baseContext, proxy: { seat: "Judge", default: "m/a", others: [], content: ["code"], note: "" } });
	let sent: { repo?: string } = {};
	globalThis.fetch = (async (_url: string, init: RequestInit) => {
		sent = JSON.parse(String(init.body));
		return new Response(JSON.stringify({ session: "s", facts: "f" }), { status: 200 });
	}) as typeof fetch;
	await tools.get("meerkat_proxy_read")!.execute("c1", { repo: " org/code ", question: "q" });
	expect(sent.repo).toBe("Org/Code");
});
