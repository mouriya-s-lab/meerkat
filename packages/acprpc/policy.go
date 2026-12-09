package acprpc

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"

	"github.com/mouriya-s-lab/meerkat/packages/agentrpc"
)

const mcpToolPrefix = "mcp_" + mcpServerName + "_"

var nativeReadOnly = map[string]string{
	"read_file":    "read",
	"view_file":    "read",
	"grep_search":  "grep",
	"find_by_name": "glob",
}

func normalizeTool(name string) (normalized string, meerkat bool) {
	if rest, ok := strings.CutPrefix(name, mcpToolPrefix); ok {
		return rest, true
	}
	if n, ok := nativeReadOnly[name]; ok {
		return n, false
	}
	return name, false
}

func enabledTools(spec agentrpc.SessionSpec) []string {
	var out []string
	for native, name := range nativeReadOnly {
		for _, t := range spec.Tools {
			if t == name {
				out = append(out, native)
			}
		}
	}
	for _, t := range spec.Toolset.Tools {
		out = append(out, mcpToolPrefix+t.Name)
	}
	return sortedUnique(out)
}

func sortedUnique(in []string) []string {
	slices.Sort(in)
	return slices.Compact(in)
}

type policy struct {
	builtins map[string]bool
	toolset  agentrpc.Toolset
}

func newPolicy(spec agentrpc.SessionSpec) policy {
	p := policy{builtins: map[string]bool{}, toolset: spec.Toolset}
	for _, name := range nativeReadOnly {
		for _, t := range spec.Tools {
			if t == name {
				p.builtins[name] = true
			}
		}
	}
	return p
}

func (p policy) allows(name string, meerkat bool) bool {
	if meerkat {
		return p.toolset.Has(name)
	}
	return p.builtins[name]
}

func stripSummary(args json.RawMessage) json.RawMessage {
	args = bytes.TrimSpace(args)
	if len(args) == 0 || args[0] != '{' {
		return args
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(args, &fields) != nil {
		return args
	}
	if _, ok := fields["toolSummary"]; !ok {
		return args
	}
	delete(fields, "toolSummary")
	out, err := json.Marshal(fields)
	if err != nil {
		return args
	}
	return out
}
