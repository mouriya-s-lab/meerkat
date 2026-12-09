package ompauth

import (
	"errors"
	"os"
	"strings"
)

const (
	defaultBin  = "omp"
	envAgentDir = "PI_CODING_AGENT_DIR"
)

var bootstrapModel = "openai/gpt-5.2"

type Config struct{ Bin, AgentDir string }

type Provider struct {
	ID, Name                 string
	Available, Authenticated bool
}

type Account struct {
	CredentialID                  int64
	Provider, Label, Detail, Type string
	Active                        bool
}

type Prompt interface{ prompt() }

type OpenURL struct{ URL, LaunchURL, Instructions string }

type Input struct{ ID, Title, Placeholder string }

func (OpenURL) prompt() {}
func (Input) prompt()   {}

func (c Config) bin() string {
	if c.Bin == "" {
		return defaultBin
	}
	return c.Bin
}

func (c Config) validate() error {
	if c.AgentDir == "" {
		return errors.New("ompauth: agent dir is required")
	}
	return nil
}

func (c Config) env() []string {
	prefix := envAgentDir + "="
	base := os.Environ()
	env := make([]string, 0, len(base)+1)
	for _, kv := range base {
		if !strings.HasPrefix(kv, prefix) {
			env = append(env, kv)
		}
	}
	return append(env, prefix+c.AgentDir)
}
