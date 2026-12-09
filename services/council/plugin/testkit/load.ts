import meerkatCouncil from "../index.ts";
import { type JsonSchema, recorderZod, toJSONSchema, ZodNode } from "./zod.ts";

export type Kind = "draft" | "vote" | "revise" | "arbitrate";

export interface ToolResult {
	content: { type: "text"; text: string }[];
}

export interface PluginTool {
	name: string;
	label: string;
	description: string;
	parameters: unknown;
	execute: (id: string, params: Record<string, unknown>, signal?: AbortSignal) => Promise<ToolResult>;
}

export interface Loaded {
	tools: PluginTool[];
	meta: unknown[];
	emit: (event: "session_start" | "session_stop") => unknown;
}

export interface LoadSpec {
	kind: Kind;
	contextFile: string;
	goalTools?: string;
	continueText?: string;
	meta?: string;
	guardiansURL?: string;
}

export interface GoldenTool {
	name: string;
	description: string;
	inputSchema: JsonSchema;
}

export const goalToolOf = (kind: Kind): string => {
	switch (kind) {
		case "draft":
		case "revise":
			return "meerkat_draft";
		case "vote":
			return "meerkat_vote";
		case "arbitrate":
			return "meerkat_ruling";
	}
};

export const guardiansBase = "http://guardians.invalid";

const envKeys = ["MEERKAT_KIND", "MEERKAT_GOAL_TOOLS", "MEERKAT_CONTINUE", "MEERKAT_META", "MEERKAT_CONTEXT", "MEERKAT_GUARDIANS_URL"] as const;

export function loadPlugin(spec: LoadSpec, zod: unknown = recorderZod): Loaded {
	const saved = new Map<string, string | undefined>(envKeys.map(k => [k, process.env[k]]));
	const values: Record<(typeof envKeys)[number], string> = {
		MEERKAT_KIND: spec.kind,
		MEERKAT_GOAL_TOOLS: spec.goalTools ?? goalToolOf(spec.kind),
		MEERKAT_CONTINUE: spec.continueText ?? "continue the task",
		MEERKAT_META: spec.meta ?? "{}",
		MEERKAT_CONTEXT: spec.contextFile,
		MEERKAT_GUARDIANS_URL: spec.guardiansURL ?? `${guardiansBase}/`,
	};
	const tools: PluginTool[] = [];
	const meta: unknown[] = [];
	const hooks = new Map<string, () => unknown>();
	const pi = {
		zod,
		on: (event: string, handler: () => unknown) => {
			hooks.set(event, handler);
		},
		appendEntry: (type: string, data: unknown) => {
			if (type === "meerkat-meta") meta.push(data);
		},
		registerTool: (tool: PluginTool) => {
			tools.push(tool);
		},
	};
	Object.assign(process.env, values);
	try {
		meerkatCouncil(pi as never);
	} finally {
		for (const [key, value] of saved) {
			if (value === undefined) delete process.env[key];
			else process.env[key] = value;
		}
	}
	return {
		tools,
		meta,
		emit: event => hooks.get(event)?.(),
	};
}

export function recordedTools(loaded: Loaded): GoldenTool[] {
	return loaded.tools.map(tool => {
		if (!(tool.parameters instanceof ZodNode)) throw new Error(`tool ${tool.name} parameters were not built by the recorder`);
		return { name: tool.name, description: tool.description, inputSchema: toJSONSchema(tool.parameters) };
	});
}

export const serializeGolden = (tools: GoldenTool[]): string => `${JSON.stringify(tools, null, 2)}\n`;
