package agentrpc

import (
	"context"
	"encoding/json"
	"time"
)

type MCPTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

type ToolHandler func(ctx context.Context, name string, args json.RawMessage) (string, error)

type Toolset struct {
	Tools  []MCPTool
	Handle ToolHandler
}

func (t Toolset) Names() []string {
	names := make([]string, len(t.Tools))
	for i, tool := range t.Tools {
		names[i] = tool.Name
	}
	return names
}

func (t Toolset) Has(name string) bool {
	for _, tool := range t.Tools {
		if tool.Name == name {
			return true
		}
	}
	return false
}

type SessionSpec struct {
	Model              string
	SystemPromptFile   string
	Tools              []string
	Toolset            Toolset
	SessionDir         string
	Cwd                string
	ForkFrom           string
	GoalTools          []string
	Opening            string
	Continue           string
	Meta               json.RawMessage
	Env                []string
	MaxContinuePrompts int
	MaxDuration        time.Duration
	OnReady            func(sessionID, sessionFile string)
}

type SessionResult struct {
	SessionID, SessionFile, ToolName string
	Args                             json.RawMessage
}

type SessionFailure struct{ Reason string }

func (f *SessionFailure) Error() string { return f.Reason }

type Runner interface {
	Run(ctx context.Context, s SessionSpec) (SessionResult, error)
}
