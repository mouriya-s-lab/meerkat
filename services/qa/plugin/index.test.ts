import { afterEach, beforeEach, expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import meerkatQA, { insertBeforeMarker, parseMarker } from "./index.ts";

type Tool = { name: string; execute: (id: string, params: Record<string, unknown>, signal?: AbortSignal) => Promise<unknown> };
type Call = { args: string[]; endpoint: string; body: { query?: string } | undefined; signal: AbortSignal | undefined };

const chain: unknown = new Proxy(function () {}, { get: () => chain, apply: () => chain });

function load(answer: (call: Call) => unknown): { tools: Map<string, Tool>; calls: Call[] } {
	const tools = new Map<string, Tool>();
	const calls: Call[] = [];
	const pi = {
		zod: chain,
		on() {},
		appendEntry() {},
		registerTool: (t: Tool) => tools.set(t.name, t),
		exec: async (_cmd: string, args: string[], options?: { signal?: AbortSignal }) => {
			const input = args.indexOf("--input");
			const body = input < 0 ? undefined : JSON.parse(readFileSync(args[input + 1], "utf8"));
			const endpoint = input < 0 ? args[args.length - 1] : args[input - 1];
			const call = { args, endpoint, body, signal: options?.signal };
			calls.push(call);
			const out = answer(call);
			return { code: 0, stdout: typeof out === "string" ? out : JSON.stringify(out), stderr: "" };
		},
	};
	meerkatQA(pi as never);
	return { tools, calls };
}

const options = (names: Record<string, string>) => Object.values(names).map((name, i) => ({ id: `O${i}-${name}`, name }));
const fields = {
	status: { name: "Status", options: { todo: "Todo", inProgress: "In Progress", done: "Done", superseded: "Superseded" } },
	kind: { name: "Kind", options: { user: "User", proposal: "Proposal", implementation: "Implementation" } },
	agenda: { name: "Agenda" },
	proposer: { name: "Proposer", options: { user: "User", qa: "QA", coordination: "Coordination" } },
};
const projectData = {
	data: {
		repositoryOwner: {
			projectV2: {
				id: "P1",
				fields: {
					nodes: [
						{ id: "F1", name: "Status", options: options(fields.status.options) },
						{ id: "F2", name: "Kind", options: options(fields.kind.options) },
						{ id: "F3", name: "Proposer", options: options(fields.proposer.options) },
						{ id: "F4", name: "Agenda" },
					],
				},
			},
		},
	},
};

const env = { ...process.env };
beforeEach(() => {
	Object.assign(process.env, {
		MEERKAT_KIND: "question",
		MEERKAT_COMPLETION_TOOLS: "meerkat_reply,meerkat_replace,meerkat_escalate",
		MEERKAT_CONTINUE: "continue",
		MEERKAT_META: JSON.stringify({ kind: "question", ref: "O/Code#3", question: 5 }),
		MEERKAT_GITHUB: JSON.stringify({ agendaRepo: "o/agenda", project: { owner: "o", number: 1 }, fields, code: [{ repo: "o/code", cwd: "/w/code" }] }),
		MEERKAT_LAUNCH_LINK: JSON.stringify({ base: "http://launch.invalid", frontend: { kind: "terminal" } }),
	});
});
afterEach(() => {
	process.env = { ...env };
});

const replacesMarker = `<!-- meerkat:replaces {"v":1,"old":"o/code#3","question":5} -->`;

test("plugin validates MEERKAT_KIND and MEERKAT_COMPLETION_TOOLS", () => {
	process.env.MEERKAT_KIND = "base";
	expect(() => load(() => "")).toThrow('meerkat-qa plugin: MEERKAT_KIND "base" must be prewarm, lookup or question');

	process.env.MEERKAT_KIND = "prewarm";
	delete process.env.MEERKAT_COMPLETION_TOOLS;
	expect(() => load(() => "")).toThrow("meerkat-qa plugin: MEERKAT_COMPLETION_TOOLS is not set");
});

test("insertBeforeMarker keeps a marker that is the whole body intact", () => {
	expect(insertBeforeMarker(replacesMarker, "[启动 dispatch](http://l/x)")).toBe(`[启动 dispatch](http://l/x)\n\n${replacesMarker}`);
	expect(insertBeforeMarker(`  ${replacesMarker}\n`, "L")).toBe(`L\n\n${replacesMarker}`);
	expect(insertBeforeMarker("", "L")).toBe("L");
	expect(insertBeforeMarker(`text\n\n${replacesMarker}`, "L")).toBe(`text\n\nL\n\n${replacesMarker}`);
	expect(parseMarker(insertBeforeMarker(replacesMarker, "L"))?.kind).toBe("replaces");
});

test("meerkat_reply hands the tool call's abort signal to every gh call", async () => {
	const { tools, calls } = load(c => (c.args.includes("--paginate") ? "" : { html_url: "https://github.com/o/code/issues/3#c1" }));
	const signal = new AbortController().signal;
	await tools.get("meerkat_reply")!.execute("t", { body: "answer" }, signal);
	expect(calls.length).toBe(2);
	for (const c of calls) expect(c.signal).toBe(signal);
});

test("meerkat_escalate hands the tool call's abort signal to every gh call", async () => {
	const { tools, calls } = load(c => {
		if (c.args.includes("--paginate")) return "";
		const q = c.body?.query ?? "";
		if (q.includes("projectV2(number")) return projectData;
		if (q.includes("projectItems")) return { data: { node: { projectItems: { nodes: [{ id: "I1", project: { id: "P1" } }] } } } };
		if (q.includes("updateProjectV2ItemFieldValue")) return { data: { updateProjectV2ItemFieldValue: { projectV2Item: { id: "I1" } } } };
		if (c.endpoint === "repos/o/agenda/issues") return { number: 9, node_id: "N9", html_url: "https://github.com/o/agenda/issues/9" };
		return { html_url: "https://github.com/o/code/issues/3#c2" };
	});
	const signal = new AbortController().signal;
	await tools.get("meerkat_escalate")!.execute("t", { title: "t", body: "b" }, signal);
	expect(calls.length).toBeGreaterThan(5);
	for (const c of calls) expect(c.signal).toBe(signal);
});

test("meerkat_replace finds the code repository and its earlier new issue whatever case the ref uses", async () => {
	const { tools } = load(c => {
		if (c.endpoint.includes("/comments?")) return "";
		if (c.endpoint === "repos/O/Code/issues/comments/5") return { created_at: "2026-11-07T00:00:00Z" };
		if (c.endpoint.startsWith("repos/O/Code/issues?state=all")) return `${JSON.stringify({ number: 12, line: replacesMarker })}\n`;
		if (c.endpoint === "repos/O/Code/issues/12") throw new Error("stop: reused #12");
		throw new Error(`stop: ${c.args.join(" ")}`);
	});
	await expect(tools.get("meerkat_replace")!.execute("t", { title: "t", body: "b" })).rejects.toThrow("stop: reused #12");
});

test("meerkat_escalate reuses the proposal issue that names the ref in another case", async () => {
	const { tools } = load(c => {
		if (c.endpoint.includes("/comments?")) return "";
		if (c.endpoint.startsWith("repos/o/agenda/issues?state=all")) {
			return `${JSON.stringify({ number: 9, node_id: "N9", url: "u9", line: `<!-- meerkat:escalation {"v":1,"issue":"o/code#3","question":5} -->` })}\n`;
		}
		if (c.body?.query?.includes("projectV2(number")) throw new Error("stop: reused proposal");
		throw new Error(`stop: ${c.args.join(" ")}`);
	});
	await expect(tools.get("meerkat_escalate")!.execute("t", { title: "t", body: "b" })).rejects.toThrow("stop: reused proposal");
});
