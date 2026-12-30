import { spawnSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { isDeepStrictEqual } from "node:util";

export interface RestEntry {
	method: string;
	path: string;
	status: number;
	body: unknown;
}

export interface GraphqlEntry {
	match: string;
	variables?: Record<string, unknown>;
	data?: unknown;
	errors?: { message: string }[];
}

export interface Canned {
	rest: RestEntry[];
	graphql: GraphqlEntry[];
}

export type Write =
	| { method: string; path: string; body: unknown }
	| { graphql: string; variables: Record<string, unknown> };

export interface ExecResult {
	code: number;
	stdout: string;
	stderr: string;
}

type Request =
	| { kind: "rest"; method: string; endpoint: string; body: unknown }
	| { kind: "scan"; endpoint: string; jq: string }
	| { kind: "graphql"; query: string; variables: Record<string, unknown> };

function parseArgv(args: string[]): Request {
	if (args[0] !== "api") throw new Error("not a gh api call");
	const input = args.indexOf("--input");
	const body: unknown = input < 0 ? undefined : JSON.parse(readFileSync(args[input + 1], "utf8"));
	const rest = input < 0 ? args : args.slice(0, input);
	if (rest.length === 2 && rest[1] === "graphql") {
		const { query, variables } = body as { query: string; variables: Record<string, unknown> };
		return { kind: "graphql", query, variables };
	}
	if (rest.length === 5 && rest[1] === "--paginate" && rest[2] === "--jq" && input < 0) {
		return { kind: "scan", jq: rest[3], endpoint: rest[4] };
	}
	if (rest.length === 4 && rest[1] === "-X") return { kind: "rest", method: rest[2], endpoint: rest[3], body };
	throw new Error("unsupported gh argv form");
}

function splitEndpoint(endpoint: string): { path: string; params: string[] } {
	const q = endpoint.indexOf("?");
	if (q < 0) return { path: endpoint, params: [] };
	const params = [...new URLSearchParams(endpoint.slice(q + 1))].map(([k, v]) => `${k}=${v}`).sort();
	return { path: endpoint.slice(0, q), params };
}

function sameEndpoint(a: string, b: string): boolean {
	const x = splitEndpoint(a);
	const y = splitEndpoint(b);
	return x.path === y.path && isDeepStrictEqual(x.params, y.params);
}

function variablesMatch(want: Record<string, unknown> | undefined, got: Record<string, unknown>): boolean {
	return Object.entries(want ?? {}).every(([key, value]) => isDeepStrictEqual(got[key], value));
}

export class FakeGh {
	readonly writes: Write[] = [];
	readonly unserved: string[] = [];
	private readonly uses = new Map<object, number>();

	constructor(private readonly canned: Canned) {}

	unusedEntries(): string[] {
		const unused: string[] = [];
		for (const e of this.canned.rest) if (!this.uses.has(e)) unused.push(`rest ${e.method} ${e.path}`);
		for (const e of this.canned.graphql) if (!this.uses.has(e)) unused.push(`graphql ${e.match} ${JSON.stringify(e.variables ?? {})}`);
		return unused;
	}

	exec = async (command: string, args: string[]): Promise<ExecResult> => {
		if (command !== "gh") return this.refuse(`unexpected command ${command}`);
		let request: Request;
		try {
			request = parseArgv(args);
		} catch (err) {
			return this.refuse(`${(err as Error).message}: ${args.join(" ")}`);
		}
		switch (request.kind) {
			case "scan":
				return this.scan(request.endpoint, request.jq);
			case "rest":
				return this.rest(request.method, request.endpoint, request.body);
			case "graphql":
				return this.graphql(request.query, request.variables);
		}
	};

	private refuse(reason: string): ExecResult {
		this.unserved.push(reason);
		return { code: 1, stdout: "", stderr: `fake gh: ${reason}` };
	}

	private pick<T extends object>(entries: T[]): T {
		const entry = entries.find(e => !this.uses.has(e)) ?? entries[entries.length - 1];
		this.uses.set(entry, (this.uses.get(entry) ?? 0) + 1);
		return entry;
	}

	private restEntry(method: string, endpoint: string): RestEntry | undefined {
		const entries = this.canned.rest.filter(e => e.method === method && sameEndpoint(e.path, endpoint));
		return entries.length === 0 ? undefined : this.pick(entries);
	}

	private answer(entry: RestEntry): ExecResult {
		const stdout = entry.body === undefined ? "" : JSON.stringify(entry.body);
		if (entry.status < 400) return { code: 0, stdout, stderr: "" };
		const message = (entry.body as { message?: string } | null)?.message ?? "error";
		return { code: 1, stdout, stderr: `gh: ${message} (HTTP ${entry.status})` };
	}

	private scan(endpoint: string, jq: string): ExecResult {
		const entry = this.restEntry("GET", endpoint);
		if (!entry) return this.refuse(`no canned GET ${endpoint}`);
		const served = this.answer(entry);
		if (served.code !== 0) return served;
		const r = spawnSync("jq", ["-c", jq], { input: served.stdout, encoding: "utf8" });
		return { code: r.status ?? 1, stdout: r.stdout, stderr: r.stderr };
	}

	private rest(method: string, endpoint: string, body: unknown): ExecResult {
		if (method !== "GET") this.writes.push({ method, path: endpoint, body });
		const entry = this.restEntry(method, endpoint);
		if (!entry) return this.refuse(`no canned ${method} ${endpoint}`);
		return this.answer(entry);
	}

	private graphql(query: string, variables: Record<string, unknown>): ExecResult {
		const entries = this.canned.graphql.filter(e => query.includes(e.match) && variablesMatch(e.variables, variables));
		if (entries.length === 0) {
			return this.refuse(`no canned graphql for ${query.trim().slice(0, 60)} ${JSON.stringify(variables)}`);
		}
		const entry = this.pick(entries);
		if (/^\s*mutation\b/.test(query)) this.writes.push({ graphql: entry.match, variables });
		const response: { data?: unknown; errors?: { message: string }[] } = {};
		if (entry.data !== undefined) response.data = entry.data;
		if (entry.errors !== undefined) response.errors = entry.errors;
		return { code: 0, stdout: JSON.stringify(response), stderr: "" };
	}
}
