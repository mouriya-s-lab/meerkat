package mcptools

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/github"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/markers"
)

type fakeComment struct {
	url  string
	body string
}

type fakeIssue struct {
	number int
	nodeID string
	url    string
	body   string
	closed bool
}

type fakeGitHub struct {
	t *testing.T

	calls []string

	comments  map[string][]fakeComment
	issues    map[string][]*fakeIssue
	createdAt string

	project        github.Project
	projectMissing bool
	resolveErrs    []error
	resolves       int

	items    map[string]string
	addErr   error
	addRaces bool

	parents github.Parents

	nextIssue int
	options   []string
}

func newFake(t *testing.T) *fakeGitHub {
	return &fakeGitHub{
		t:         t,
		comments:  map[string][]fakeComment{},
		issues:    map[string][]*fakeIssue{},
		createdAt: "2026-11-07T00:00:00Z",
		project:   defaultProject(),
		items:     map[string]string{},
		parents:   github.Parents{Old: github.ParentedIssue{ID: "I_old"}, New: github.ParentedIssue{ID: "I_new"}},
		nextIssue: 12,
	}
}

func defaultProject() github.Project {
	options := func(names ...string) map[string]string {
		m := map[string]string{}
		for i, n := range names {
			m[n] = fmt.Sprintf("O%d-%s", i, n)
		}
		return m
	}
	return github.Project{ID: "P1", Fields: map[string]github.ProjectField{
		"Status":   {ID: "F1", Options: options("Todo", "In Progress", "Done", "Superseded")},
		"Kind":     {ID: "F2", Options: options("Human", "Agenda", "Implementation")},
		"Proposer": {ID: "F3", Options: options("Human", "Guardians", "Coordination")},
		"Agenda":   {ID: "F4", Options: map[string]string{}},
	}}
}

func (f *fakeGitHub) log(format string, args ...any) {
	f.calls = append(f.calls, fmt.Sprintf(format, args...))
}

func (f *fakeGitHub) addComment(repo string, number int, body string) {
	key := fmt.Sprintf("%s#%d", repo, number)
	f.comments[key] = append(f.comments[key], fakeComment{url: fmt.Sprintf("https://github.com/%s/issues/%d#c%d", repo, number, len(f.comments[key])+1), body: body})
}

func (f *fakeGitHub) addIssue(repo string, i fakeIssue) *fakeIssue {
	if i.nodeID == "" {
		i.nodeID = fmt.Sprintf("N%d", i.number)
	}
	if i.url == "" {
		i.url = fmt.Sprintf("https://github.com/%s/issues/%d", repo, i.number)
	}
	f.issues[repo] = append(f.issues[repo], &i)
	return &i
}

func (f *fakeGitHub) issue(repo string, number int) *fakeIssue {
	for _, i := range f.issues[repo] {
		if i.number == number {
			return i
		}
	}
	f.t.Fatalf("no issue %s#%d", repo, number)
	return nil
}

func (f *fakeGitHub) CommentLines(_ context.Context, repo string, number int) ([]github.Line, error) {
	f.log("GET comments %s#%d", repo, number)
	var out []github.Line
	for _, c := range f.comments[fmt.Sprintf("%s#%d", repo, number)] {
		out = append(out, github.Line{URL: c.url, Line: markers.LastLine(c.body)})
	}
	return out, nil
}

func (f *fakeGitHub) IssueLines(_ context.Context, repo, since string) ([]github.Line, error) {
	f.log("GET issues %s since=%q", repo, since)
	var out []github.Line
	for _, i := range f.issues[repo] {
		out = append(out, github.Line{Number: i.number, NodeID: i.nodeID, URL: i.url, Line: markers.LastLine(i.body)})
	}
	return out, nil
}

func (f *fakeGitHub) CommentCreatedAt(_ context.Context, repo string, id int64) (string, error) {
	f.log("GET comment %s %d", repo, id)
	return f.createdAt, nil
}

func (f *fakeGitHub) CreateComment(_ context.Context, repo string, number int, body string) (string, error) {
	f.log("POST comment %s#%d %q", repo, number, body)
	f.addComment(repo, number, body)
	cs := f.comments[fmt.Sprintf("%s#%d", repo, number)]
	return cs[len(cs)-1].url, nil
}

func (f *fakeGitHub) IssueInfo(_ context.Context, repo string, number int) (github.Info, error) {
	f.log("GET issue %s#%d", repo, number)
	i := f.issue(repo, number)
	return github.Info{Number: i.number, NodeID: i.nodeID, URL: i.url, Body: i.body}, nil
}

func (f *fakeGitHub) CreateIssue(_ context.Context, repo, title, body string) (github.Info, error) {
	f.log("POST issue %s %q %q", repo, title, body)
	i := f.addIssue(repo, fakeIssue{number: f.nextIssue, body: body})
	f.nextIssue++
	return github.Info{Number: i.number, NodeID: i.nodeID, URL: i.url, Body: i.body}, nil
}

func (f *fakeGitHub) SetIssueBody(_ context.Context, repo string, number int, body string) error {
	f.log("PATCH issue %s#%d body %q", repo, number, body)
	f.issue(repo, number).body = body
	return nil
}

func (f *fakeGitHub) CloseNotPlanned(_ context.Context, repo string, number int) error {
	f.log("PATCH issue %s#%d closed not_planned", repo, number)
	f.issue(repo, number).closed = true
	return nil
}

func (f *fakeGitHub) ResolveProject(_ context.Context, owner string, number int) (github.Project, bool, error) {
	f.log("GraphQL project %s #%d", owner, number)
	f.resolves++
	if len(f.resolveErrs) > 0 {
		err := f.resolveErrs[0]
		f.resolveErrs = f.resolveErrs[1:]
		return github.Project{}, false, err
	}
	return f.project, !f.projectMissing, nil
}

func (f *fakeGitHub) ProjectItemOf(_ context.Context, contentID, projectID string) (string, bool, error) {
	f.log("GraphQL project items of %s in %s", contentID, projectID)
	id, ok := f.items[contentID]
	return id, ok, nil
}

func (f *fakeGitHub) AddProjectItem(_ context.Context, projectID, contentID string) (string, error) {
	f.log("GraphQL add %s to %s", contentID, projectID)
	if f.addErr != nil {
		if f.addRaces {
			f.items[contentID] = "PVTI_raced"
		}
		return "", f.addErr
	}
	id := "PVTI_" + contentID
	f.items[contentID] = id
	return id, nil
}

func (f *fakeGitHub) SetProjectOption(_ context.Context, projectID, itemID, fieldID, optionID string) error {
	f.log("GraphQL set %s %s %s %s", projectID, itemID, fieldID, optionID)
	f.options = append(f.options, itemID+" "+fieldID+" "+optionID)
	return nil
}

func (f *fakeGitHub) ParentIssues(_ context.Context, owner, name string, oldNumber, newNumber int) (github.Parents, error) {
	f.log("GraphQL parents %s/%s %d %d", owner, name, oldNumber, newNumber)
	return f.parents, nil
}

func (f *fakeGitHub) AddSubIssue(_ context.Context, parentID, subIssueID string) error {
	f.log("GraphQL addSubIssue %s %s", parentID, subIssueID)
	return nil
}

func (f *fakeGitHub) called(prefix string) int {
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func querySession() Session {
	ask := int64(5)
	return Session{
		Meta: Meta{Kind: KindQuery, Ref: "O/Code#3", Ask: &ask},
		GitHub: &GitHubEnv{
			AgendaRepo: "o/agenda",
			Project:    config.Project{Owner: "o", Number: 1},
			Fields: config.ProjectFields{
				Status:   config.SelectField[config.StatusOptions]{Name: "Status", Options: config.StatusOptions{Todo: "Todo", InProgress: "In Progress", Done: "Done", Superseded: "Superseded"}},
				Kind:     config.SelectField[config.KindOptions]{Name: "Kind", Options: config.KindOptions{Human: "Human", Agenda: "Agenda", Implementation: "Implementation"}},
				Agenda:   config.NamedField{Name: "Agenda"},
				Proposer: config.SelectField[config.ProposerOptions]{Name: "Proposer", Options: config.ProposerOptions{Human: "Human", Guardians: "Guardians", Coordination: "Coordination"}},
			},
			Code: []config.CodeRepo{{Repo: "o/code", Cwd: "/w/code"}},
		},
		Link: &config.LaunchLink{Base: "http://launch.invalid/", Frontend: config.Frontend{Kind: "terminal"}},
	}
}

var errBoom = errors.New("boom")
