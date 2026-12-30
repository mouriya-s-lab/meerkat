import { readFileSync } from "node:fs";
import * as path from "node:path";
import meerkatQA from "../index.ts";
import { type ExecResult } from "./gh.ts";
import { type JsonSchema, type Node, zod } from "./zod.ts";

export const testdata = path.join(import.meta.dir, "..", "..", "internal", "mcptools", "testdata");

export interface Session {
	kind: string;
	completionTools: string[];
	continue: string;
	meta: unknown;
	github?: unknown;
	link?: unknown;
}

export type SessionRef = string | { from: string; patch: unknown };

export interface ToolResult {
	content: { type: string; text: string }[];
}

export interface RegisteredTool {
	name: string;
	description: string;
	parameters: Node;
	execute(toolCallId: string, params: Record<string, unknown>, signal?: AbortSignal): Promise<ToolResult>;
}

export interface ToolListing {
	name: string;
	description: string;
	inputSchema: JsonSchema;
}

type Exec = (command: string, args: string[]) => Promise<ExecResult>;

const ENV_KEYS = ["MEERKAT_KIND", "MEERKAT_COMPLETION_TOOLS", "MEERKAT_CONTINUE", "MEERKAT_META", "MEERKAT_GITHUB", "MEERKAT_LAUNCH_LINK"];

export function readJson(file: string): unknown {
	return JSON.parse(readFileSync(path.join(testdata, file), "utf8"));
}

function plainObject(value: unknown): Record<string, unknown> | undefined {
	return typeof value === "object" && value !== null && !Array.isArray(value) ? (value as Record<string, unknown>) : undefined;
}

export function mergePatch(target: unknown, patch: unknown): unknown {
	const changes = plainObject(patch);
	if (!changes) return patch;
	const out: Record<string, unknown> = { ...plainObject(target) };
	for (const [key, value] of Object.entries(changes)) {
		if (value === null) delete out[key];
		else out[key] = mergePatch(out[key], value);
	}
	return out;
}

export function loadSession(ref: SessionRef): Session {
	const base = readJson(typeof ref === "string" ? ref : ref.from);
	return (typeof ref === "string" ? base : mergePatch(base, ref.patch)) as Session;
}

export function sessionEnv(session: Session): Record<string, string> {
	const env: Record<string, string> = {
		MEERKAT_KIND: session.kind,
		MEERKAT_COMPLETION_TOOLS: session.completionTools.join(","),
		MEERKAT_CONTINUE: session.continue,
		MEERKAT_META: JSON.stringify(session.meta),
	};
	if (session.github !== undefined) env.MEERKAT_GITHUB = JSON.stringify(session.github);
	if (session.link !== undefined) env.MEERKAT_LAUNCH_LINK = JSON.stringify(session.link);
	return env;
}

export async function withSession<T>(session: Session, run: () => Promise<T>): Promise<T> {
	const saved = ENV_KEYS.map(key => [key, process.env[key]] as const);
	for (const key of ENV_KEYS) delete process.env[key];
	Object.assign(process.env, sessionEnv(session));
	try {
		return await run();
	} finally {
		for (const [key, value] of saved) {
			if (value === undefined) delete process.env[key];
			else process.env[key] = value;
		}
	}
}

export function registerTools(exec: Exec): RegisteredTool[] {
	const tools: RegisteredTool[] = [];
	const pi = {
		zod,
		on() {},
		appendEntry() {},
		registerTool: (tool: RegisteredTool) => tools.push(tool),
		exec,
	};
	meerkatQA(pi as never);
	return tools;
}

export function listTools(tools: RegisteredTool[]): ToolListing[] {
	return tools.map(t => ({ name: t.name, description: t.description, inputSchema: t.parameters.toJSONSchema() }));
}
