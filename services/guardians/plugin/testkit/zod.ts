export type JsonSchema = {
	type: string;
	description?: string;
	properties?: Record<string, JsonSchema>;
	required?: string[];
	additionalProperties?: false;
};

export interface Node {
	toJSONSchema(): JsonSchema;
}

class StringNode implements Node {
	constructor(private readonly text?: string) {}

	describe(text: string): StringNode {
		return new StringNode(text);
	}

	toJSONSchema(): JsonSchema {
		return this.text === undefined ? { type: "string" } : { type: "string", description: this.text };
	}
}

class ObjectNode implements Node {
	constructor(private readonly shape: Record<string, Node>) {}

	toJSONSchema(): JsonSchema {
		const entries = Object.entries(this.shape);
		const properties: Record<string, JsonSchema> = {};
		for (const [key, node] of entries) properties[key] = node.toJSONSchema();
		const schema: JsonSchema = { type: "object", properties };
		if (entries.length > 0) schema.required = entries.map(([key]) => key);
		schema.additionalProperties = false;
		return schema;
	}
}

export const zod = {
	string: () => new StringNode(),
	object: (shape: Record<string, Node>) => new ObjectNode(shape),
};
