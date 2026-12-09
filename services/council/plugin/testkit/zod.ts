export type Json = null | boolean | number | string | Json[] | { [key: string]: Json };

export type JsonSchema = { [key: string]: Json };

type Def =
	| { tag: "string" }
	| { tag: "boolean" }
	| { tag: "enum"; values: readonly string[] }
	| { tag: "array"; element: ZodNode }
	| { tag: "object"; shape: Readonly<Record<string, ZodNode>> }
	| { tag: "nullable"; inner: ZodNode }
	| { tag: "optional"; inner: ZodNode };

function assertNever(value: never): never {
	throw new Error(`unhandled zod recorder node ${JSON.stringify(value)}`);
}

export class ZodNode {
	constructor(
		readonly def: Def,
		readonly description: string | undefined,
	) {}

	describe(description: string): ZodNode {
		return new ZodNode(this.def, description);
	}

	nullable(): ZodNode {
		return new ZodNode({ tag: "nullable", inner: this }, undefined);
	}

	optional(): ZodNode {
		return new ZodNode({ tag: "optional", inner: this }, undefined);
	}

	omittable(): boolean {
		switch (this.def.tag) {
			case "optional":
				return true;
			case "nullable":
				return this.def.inner.omittable();
			case "string":
			case "boolean":
			case "enum":
			case "array":
			case "object":
				return false;
			default:
				return assertNever(this.def);
		}
	}
}

export const recorderZod = {
	string: () => new ZodNode({ tag: "string" }, undefined),
	boolean: () => new ZodNode({ tag: "boolean" }, undefined),
	enum: (values: readonly string[]) => new ZodNode({ tag: "enum", values }, undefined),
	array: (element: ZodNode) => new ZodNode({ tag: "array", element }, undefined),
	object: (shape: Readonly<Record<string, ZodNode>>) => new ZodNode({ tag: "object", shape }, undefined),
};

function typeUnion(options: Json[]): Json | null {
	const types: string[] = [];
	for (const option of options) {
		if (option === null || typeof option !== "object" || Array.isArray(option)) return null;
		const keys = Object.keys(option);
		if (keys.length !== 1 || keys[0] !== "type") return null;
		const type = option.type;
		for (const member of Array.isArray(type) ? type : [type]) {
			if (typeof member !== "string") return null;
			if (!types.includes(member)) types.push(member);
		}
	}
	return types.length === 1 ? types[0] : types;
}

function withDescription(schema: JsonSchema, node: ZodNode): JsonSchema {
	if (node.description !== undefined) schema.description = node.description;
	return schema;
}

export function toJSONSchema(node: ZodNode): JsonSchema {
	const def = node.def;
	switch (def.tag) {
		case "string":
			return withDescription({ type: "string" }, node);
		case "boolean":
			return withDescription({ type: "boolean" }, node);
		case "enum":
			return withDescription({ type: "string", enum: [...def.values] }, node);
		case "array":
			return withDescription({ type: "array", items: toJSONSchema(def.element) }, node);
		case "object": {
			const properties: { [key: string]: Json } = {};
			const required: string[] = [];
			for (const [key, child] of Object.entries(def.shape)) {
				properties[key] = toJSONSchema(child);
				if (!child.omittable()) required.push(key);
			}
			const schema: JsonSchema = { type: "object", properties };
			if (required.length > 0) schema.required = required;
			schema.additionalProperties = false;
			return withDescription(schema, node);
		}
		case "nullable": {
			const options: Json[] = [toJSONSchema(def.inner), { type: "null" }];
			const schema = withDescription({ anyOf: options }, node);
			const union = typeUnion(options);
			if (union !== null) {
				delete schema.anyOf;
				schema.type = union;
			}
			return schema;
		}
		case "optional": {
			const own = withDescription({}, node);
			return { ...own, ...toJSONSchema(def.inner), ...own };
		}
		default:
			return assertNever(def);
	}
}
