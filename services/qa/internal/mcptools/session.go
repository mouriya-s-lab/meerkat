package mcptools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/github"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/markers"
)

type Kind string

const (
	KindPrewarm  Kind = "prewarm"
	KindLookup   Kind = "lookup"
	KindQuestion Kind = "question"
)

type Meta struct {
	Kind     Kind   `json:"kind"`
	Ref      string `json:"ref,omitempty"`
	Question *int64 `json:"question,omitempty"`

	refSet    bool
	notObject bool
}

func (m *Meta) UnmarshalJSON(b []byte) error {
	*m = Meta{}
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 || (trimmed[0] != '{' && trimmed[0] != '[') {
		m.notObject = true
		return nil
	}
	if trimmed[0] == '[' {
		return nil
	}
	var raw struct {
		Kind     json.RawMessage `json:"kind"`
		Ref      json.RawMessage `json:"ref"`
		Question json.RawMessage `json:"question"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	var kind string
	if json.Unmarshal(raw.Kind, &kind) == nil {
		m.Kind = Kind(kind)
	}
	if json.Unmarshal(raw.Ref, &m.Ref) == nil && len(raw.Ref) > 0 && raw.Ref[0] == '"' {
		m.refSet = true
	}
	var question *float64
	if json.Unmarshal(raw.Question, &question) == nil && question != nil && *question == math.Trunc(*question) && math.Abs(*question) <= 1<<53 {
		n := int64(*question)
		m.Question = &n
	}
	return nil
}

type GitHubEnv struct {
	AgendaRepo string               `json:"agendaRepo"`
	Project    config.Project       `json:"project"`
	Fields     config.ProjectFields `json:"fields"`
	Code       []config.CodeRepo    `json:"code"`

	malformed bool
}

func jsonAt(v any, keys ...string) any {
	for _, k := range keys {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

func wellFormedGitHubEnv(tree any) bool {
	for _, path := range [][]string{
		{"agendaRepo"},
		{"project", "owner"},
		{"fields", "status", "name"},
		{"fields", "kind", "name"},
		{"fields", "agenda", "name"},
		{"fields", "proposer", "name"},
	} {
		if _, ok := jsonAt(tree, path...).(string); !ok {
			return false
		}
	}
	if _, ok := jsonAt(tree, "project", "number").(float64); !ok {
		return false
	}
	_, ok := jsonAt(tree, "code").([]any)
	return ok
}

func (e *GitHubEnv) UnmarshalJSON(b []byte) error {
	var tree any
	if err := json.Unmarshal(b, &tree); err != nil {
		return err
	}
	type plain GitHubEnv
	var p plain
	typed := json.Unmarshal(b, &p)
	*e = GitHubEnv(p)
	e.malformed = typed != nil || !wellFormedGitHubEnv(tree)
	return nil
}

type Session struct {
	Meta   Meta               `json:"meta"`
	GitHub *GitHubEnv         `json:"github,omitempty"`
	Link   *config.LaunchLink `json:"link,omitempty"`
}

func (s *Session) UnmarshalJSON(b []byte) error {
	var raw struct {
		Meta   json.RawMessage `json:"meta"`
		GitHub json.RawMessage `json:"github"`
		Link   json.RawMessage `json:"link"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*s = Session{}
	if len(raw.Meta) > 0 {
		if err := json.Unmarshal(raw.Meta, &s.Meta); err != nil {
			return err
		}
	}
	if len(raw.GitHub) > 0 && string(raw.GitHub) != "null" {
		s.GitHub = new(GitHubEnv)
		if err := json.Unmarshal(raw.GitHub, s.GitHub); err != nil {
			return err
		}
	}
	if len(raw.Link) > 0 && string(raw.Link) != "null" {
		s.Link = new(config.LaunchLink)
		if json.Unmarshal(raw.Link, s.Link) != nil {
			*s.Link = config.LaunchLink{}
		}
	}
	return nil
}

const pluginPrefix = "meerkat-qa plugin: "

func pluginError(format string, args ...any) error {
	return fmt.Errorf(pluginPrefix+format, args...)
}

type ref struct {
	Owner  string
	Name   string
	Repo   string
	Number int
	Text   string
}

var refPattern = regexp.MustCompile(`^([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)#([1-9][0-9]*)$`)

func parseRef(text string) (ref, error) {
	m := refPattern.FindStringSubmatch(text)
	if m == nil {
		return ref{}, pluginError("%s is not owner/name#n", markers.JSONString(text))
	}
	n, err := strconv.Atoi(m[3])
	if err != nil {
		return ref{}, pluginError("%s is not owner/name#n", markers.JSONString(text))
	}
	return ref{Owner: m[1], Name: m[2], Repo: m[1] + "/" + m[2], Number: n, Text: text}, nil
}

type questionMeta struct {
	Ref      ref
	Question int64
}

func (s Session) questionMeta() (questionMeta, error) {
	if s.Meta.notObject {
		return questionMeta{}, pluginError("MEERKAT_META is not an object")
	}
	if s.Meta.Kind != KindQuestion || (s.Meta.Ref == "" && !s.Meta.refSet) || s.Meta.Question == nil {
		return questionMeta{}, pluginError("this tool needs a question session (MEERKAT_META kind=question with ref and question)")
	}
	r, err := parseRef(s.Meta.Ref)
	if err != nil {
		return questionMeta{}, err
	}
	return questionMeta{Ref: r, Question: *s.Meta.Question}, nil
}

func (s Session) github() (*GitHubEnv, error) {
	env := s.GitHub
	if env == nil {
		return nil, pluginError("MEERKAT_GITHUB is not set")
	}
	if env.malformed || env.Code == nil {
		return nil, pluginError("MEERKAT_GITHUB lacks agendaRepo, project, fields or code")
	}
	return env, nil
}

func (s Session) launchLink() (config.LaunchLink, error) {
	link := s.Link
	if link == nil {
		return config.LaunchLink{}, pluginError("MEERKAT_LAUNCH_LINK is not set")
	}
	if link.Base == "" || link.Frontend.Kind == "" {
		return config.LaunchLink{}, pluginError("MEERKAT_LAUNCH_LINK lacks base or frontend.kind")
	}
	return *link, nil
}

func sameRepo(a, b string) bool {
	return strings.EqualFold(markers.TrimSpace(a), markers.TrimSpace(b))
}

func (r ref) matches(value string) bool {
	hash := strings.LastIndexByte(value, '#')
	return hash > 0 && value[hash+1:] == strconv.Itoa(r.Number) && sameRepo(value[:hash], r.Repo)
}

func dispatchLink(link config.LaunchLink, r ref, cwd string) string {
	spec := `{"cwd":` + markers.JSONString(cwd) + `,"frontend":{"kind":` + markers.JSONString(link.Frontend.Kind) + `}}`
	return strings.TrimRight(link.Base, "/") + "/" + r.Owner + "/" + r.Name + "/issues/" + strconv.Itoa(r.Number) + "?spec=" + github.EncodeURIComponent(spec)
}
