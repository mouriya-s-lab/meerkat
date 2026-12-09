package mcptools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/mouriya-s-lab/meerkat/packages/agentrpc"

	"github.com/mouriya-s-lab/meerkat/services/council/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/github"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/markers"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/queue"
)

type Repos struct {
	Code   []string `json:"code"`
	Design []string `json:"design"`
	OMP    []string `json:"omp"`
}

type HumanIssue struct {
	Ref     queue.Ref `json:"ref"`
	Decided bool      `json:"decided"`
}

type Context struct {
	Kind        config.SessionKind  `json:"-"`
	Ref         queue.Ref           `json:"ref"`
	Seat        string              `json:"seat"`
	Rights      []config.Right      `json:"rights"`
	AgendaRepo  string              `json:"agendaRepo"`
	Repos       Repos               `json:"repos"`
	Proxy       config.ProxyReader  `json:"proxy"`
	HumanIssues []HumanIssue        `json:"humanIssues"`
	Draft       *markers.Draft      `json:"draft"`
	Escalation  *markers.Escalation `json:"escalation"`
	Categories  []string            `json:"categories"`
	Disputed    []string            `json:"disputed"`
}

type IssueReader interface {
	ReadThread(ctx context.Context, repo string, number int) (github.Thread, error)
}

type Deps struct {
	Issues       IssueReader
	GuardiansURL string
	HTTP         *http.Client
}

type tool struct {
	def   agentrpc.MCPTool
	input object
	call  func(ctx context.Context, args json.RawMessage) (string, error)
}

func bind[A any](name, description string, input object, run func(context.Context, A) (string, error)) tool {
	return tool{
		def:   agentrpc.MCPTool{Name: name, Description: description, InputSchema: input.schemaJSON()},
		input: input,
		call: func(ctx context.Context, args json.RawMessage) (string, error) {
			var a A
			if err := json.Unmarshal(args, &a); err != nil {
				return "", fmt.Errorf("arguments: %w", err)
			}
			return run(ctx, a)
		},
	}
}

func New(c Context, d Deps) (agentrpc.Toolset, error) {
	h, err := newHandlers(c, d)
	if err != nil {
		return agentrpc.Toolset{}, err
	}
	tools := []tool{h.readIssue(), h.proxyRead()}
	switch c.Kind {
	case config.KindDraft, config.KindRevise:
		tools = append(tools, h.draft())
	case config.KindVote:
		tools = append(tools, h.vote())
	case config.KindArbitrate:
		tools = append(tools, h.ruling())
	}
	defs := make([]agentrpc.MCPTool, len(tools))
	for i, t := range tools {
		defs[i] = t.def
	}
	handle := func(ctx context.Context, name string, args json.RawMessage) (string, error) {
		i := slices.IndexFunc(tools, func(t tool) bool { return t.def.Name == name })
		if i < 0 {
			return "", fmt.Errorf("unknown tool %s", name)
		}
		v, err := decodeArgs(args)
		if err != nil {
			return "", err
		}
		if err := tools[i].input.check("", v); err != nil {
			return "", err
		}
		return tools[i].call(ctx, args)
	}
	return agentrpc.Toolset{Tools: defs, Handle: handle}, nil
}

func FromContextFile(kind config.SessionKind, path string, d Deps) (agentrpc.Toolset, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return agentrpc.Toolset{}, err
	}
	var c Context
	if err := json.Unmarshal(b, &c); err != nil {
		return agentrpc.Toolset{}, fmt.Errorf("%s: %w", path, err)
	}
	c.Kind = kind
	return New(c, d)
}

type handlers struct {
	c            Context
	issues       IssueReader
	http         *http.Client
	guardians    string
	proxyModels  []string
	proxyRepos   []string
	humanRefs    []string
	categories   string
	proxyContent []string
}

func newHandlers(c Context, d Deps) (*handlers, error) {
	switch c.Kind {
	case "":
		return nil, errors.New("meerkat-council plugin: MEERKAT_KIND is not set")
	case config.KindDraft, config.KindVote, config.KindRevise, config.KindArbitrate:
	default:
		return nil, fmt.Errorf("meerkat-council plugin: MEERKAT_KIND %s is not draft, vote, revise or arbitrate", c.Kind)
	}
	if d.GuardiansURL == "" {
		return nil, errors.New("meerkat-council plugin: MEERKAT_GUARDIANS_URL is not set")
	}
	h := &handlers{
		c:          c,
		issues:     d.Issues,
		http:       d.HTTP,
		guardians:  strings.TrimRight(d.GuardiansURL, "/"),
		categories: strings.Join(c.Categories, ", "),
	}
	if h.http == nil {
		h.http = http.DefaultClient
	}
	h.proxyModels = slices.DeleteFunc(append([]string{c.Proxy.Default}, c.Proxy.Others...), func(m string) bool { return m == "" })
	for _, content := range c.Proxy.Content {
		h.proxyContent = append(h.proxyContent, string(content))
		switch content {
		case config.ContentCode:
			h.proxyRepos = append(h.proxyRepos, c.Repos.Code...)
		case config.ContentDesign:
			h.proxyRepos = append(h.proxyRepos, c.Repos.Design...)
		case config.ContentOMP:
			h.proxyRepos = append(h.proxyRepos, c.Repos.OMP...)
		}
	}
	for _, hi := range c.HumanIssues {
		h.humanRefs = append(h.humanRefs, string(hi.Ref))
	}
	return h, nil
}
