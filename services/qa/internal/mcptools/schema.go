package mcptools

import (
	"encoding/json"
	"strings"

	"github.com/mouriya-s-lab/meerkat/packages/agentrpc"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/markers"
)

const (
	ToolPrewarmReady = "meerkat_prewarm_ready"
	ToolReturnFacts  = "meerkat_return_facts"
	ToolReply        = "meerkat_reply"
	ToolReplace      = "meerkat_replace"
	ToolEscalate     = "meerkat_escalate"
)

type property struct{ name, description string }

func objectSchema(props ...property) json.RawMessage {
	var b strings.Builder
	b.WriteString(`{"type":"object","properties":{`)
	for i, p := range props {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(markers.JSONString(p.name))
		b.WriteString(`:{"type":"string","description":`)
		b.WriteString(markers.JSONString(p.description))
		b.WriteByte('}')
	}
	b.WriteString(`},"required":[`)
	for i, p := range props {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(markers.JSONString(p.name))
	}
	b.WriteString(`],"additionalProperties":false}`)
	return json.RawMessage(b.String())
}

var toolList = []agentrpc.MCPTool{
	{
		Name:        ToolPrewarmReady,
		Description: "Call once you have finished reading the repository as instructed; summary = what the repo is and where the main parts live.",
		InputSchema: objectSchema(property{"summary", "What the repository is and where its main parts live"}),
	},
	{
		Name:        ToolReturnFacts,
		Description: "Return the facts answering the question, each with repo-relative path and line numbers or design section; this ends your task.",
		InputSchema: objectSchema(property{"facts", "Markdown facts, each citing a repo-relative path with line numbers or a design section"}),
	},
	{
		Name:        ToolReply,
		Description: "Resolve the implementation agent's question by replying on the implementation issue; body = the answer the agent continues with. This ends your task.",
		InputSchema: objectSchema(property{"body", "The reply in markdown, citing repo paths with line numbers where relevant"}),
	},
	{
		Name:        ToolReplace,
		Description: "Resolve the implementation agent's question by replacing the implementation issue with a new one in the same repository; the old issue is closed as not planned. title = new issue title; body = first paragraph the reason for replacing, then what to build and how to accept it. This ends your task.",
		InputSchema: objectSchema(
			property{"title", "Title of the new implementation issue"},
			property{"body", "Markdown: first paragraph = why the old issue is replaced; then what to implement and the acceptance"},
		),
	},
	{
		Name:        ToolEscalate,
		Description: "Resolve the implementation agent's question by raising it as a proposal issue in the agenda repository for the council to decide. title = proposal title; body = what the council must decide and its background. This ends your task.",
		InputSchema: objectSchema(
			property{"title", "Title of the proposal issue"},
			property{"body", "Markdown: the decision the council must make and its background"},
		),
	},
}
