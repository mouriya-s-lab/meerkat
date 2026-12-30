import { expect, test } from "bun:test";
import { readFileSync, writeFileSync } from "node:fs";
import * as path from "node:path";
import { type Canned, FakeGh, type Write } from "./testkit/gh.ts";
import {
	listTools,
	loadSession,
	readJson,
	registerTools,
	type SessionRef,
	type ToolResult,
	testdata,
	withSession,
} from "./testkit/session.ts";

type Expectation = { text: string } | { error: string };

interface Scenario {
	name: string;
	session: SessionRef;
	tool: string;
	params: Record<string, unknown>;
	github: Canned;
	expect: Expectation;
	writes: Write[];
}

type Outcome = { content: ToolResult["content"] } | { error: string };

const SCENARIO_KEYS = ["name", "session", "tool", "params", "github", "expect", "writes"];
const TOOL_NAMES = ["meerkat_prewarm_ready", "meerkat_return_facts", "meerkat_reply", "meerkat_replace", "meerkat_escalate"];
const goldenFile = path.join(testdata, "tools.golden.json");

function parseScenarios(raw: unknown): Scenario[] {
	if (!Array.isArray(raw)) throw new Error("scenarios.json is not an array");
	const names = new Set<string>();
	return raw.map((item: Record<string, unknown>, i) => {
		const extra = Object.keys(item).filter(key => !SCENARIO_KEYS.includes(key));
		if (extra.length > 0) throw new Error(`scenario ${i} has unknown keys ${extra.join(", ")}`);
		const missing = SCENARIO_KEYS.filter(key => !(key in item));
		if (missing.length > 0) throw new Error(`scenario ${i} lacks ${missing.join(", ")}`);
		const name = item.name as string;
		if (names.has(name)) throw new Error(`scenario name ${name} is used twice`);
		names.add(name);
		const want = item.expect as Record<string, unknown>;
		if (Object.keys(want).length !== 1 || !("text" in want || "error" in want)) {
			throw new Error(`scenario ${name}: expect must hold exactly one of text and error`);
		}
		const github = item.github as Partial<Canned>;
		return { ...item, github: { rest: github.rest ?? [], graphql: github.graphql ?? [] } } as unknown as Scenario;
	});
}

const scenarios = parseScenarios(readJson("scenarios.json"));

async function toolListing(sessionFile: string): Promise<string> {
	return withSession(loadSession(sessionFile), async () => {
		const tools = registerTools(async () => ({ code: 1, stdout: "", stderr: "" }));
		return `${JSON.stringify(listTools(tools), null, 2)}\n`;
	});
}

test("every session kind registers the five tools with the same byte-identical listing as the golden file", async () => {
	const listings: string[] = [];
	for (const file of ["sessions/prewarm.json", "sessions/lookup.json", "sessions/question.json"]) listings.push(await toolListing(file));
	const names = (JSON.parse(listings[0]) as { name: string }[]).map(t => t.name);
	expect(names).toEqual(TOOL_NAMES);
	expect(listings[1]).toBe(listings[0]);
	expect(listings[2]).toBe(listings[0]);
	if (process.env.UPDATE_GOLDEN === "1") writeFileSync(goldenFile, listings[2]);
	expect(listings[2]).toBe(readFileSync(goldenFile, "utf8"));
});

async function run(sc: Scenario, gh: FakeGh): Promise<Outcome> {
	return withSession(loadSession(sc.session), async () => {
		const tool = registerTools(gh.exec).find(t => t.name === sc.tool);
		if (!tool) return { error: `tool ${sc.tool} is not registered` };
		try {
			const result = await tool.execute("call-1", sc.params, new AbortController().signal);
			return { content: result.content };
		} catch (err) {
			return { error: (err as Error).message };
		}
	});
}

for (const sc of scenarios) {
	test(`scenario ${sc.name}`, async () => {
		const gh = new FakeGh(sc.github);
		const outcome = await run(sc, gh);
		expect(gh.unserved).toEqual([]);
		const want: Outcome = "text" in sc.expect ? { content: [{ type: "text", text: sc.expect.text }] } : { error: sc.expect.error };
		expect(outcome).toEqual(want);
		expect(gh.writes).toEqual(sc.writes);
		expect(gh.unusedEntries()).toEqual([]);
	});
}
