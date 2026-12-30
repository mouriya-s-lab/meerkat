package mcptools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"

	"github.com/mouriya-s-lab/meerkat/packages/agentrpc"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/github"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/markers"
)

const contentExists = "Content already exists in this project"

type handler struct {
	session Session
	gh      GitHub

	mu      sync.Mutex
	project *github.Project
}

func Tools() []agentrpc.MCPTool { return slices.Clone(toolList) }

func New(s Session, d Deps) agentrpc.Toolset {
	h := &handler{session: s, gh: d.GitHub}
	return agentrpc.Toolset{Tools: Tools(), Handle: h.handle}
}

type summaryArgs struct {
	Summary *string `json:"summary"`
}

type factsArgs struct {
	Facts *string `json:"facts"`
}

type bodyArgs struct {
	Body *string `json:"body"`
}

type titleBodyArgs struct {
	Title *string `json:"title"`
	Body  *string `json:"body"`
}

func decodeArgs(tool string, args json.RawMessage, v any) error {
	if len(bytes.TrimSpace(args)) == 0 {
		args = json.RawMessage("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%s: invalid arguments: %w", tool, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%s: invalid arguments: unexpected data after the arguments object", tool)
	}
	return nil
}

func required(tool, field string, v *string) (string, error) {
	if v == nil {
		return "", fmt.Errorf("%s: invalid arguments: %s is required", tool, field)
	}
	return *v, nil
}

func (h *handler) handle(ctx context.Context, name string, args json.RawMessage) (string, error) {
	switch name {
	case ToolPrewarmReady:
		var a summaryArgs
		if err := decodeArgs(name, args, &a); err != nil {
			return "", err
		}
		if _, err := required(name, "summary", a.Summary); err != nil {
			return "", err
		}
		return "recorded", nil
	case ToolReturnFacts:
		var a factsArgs
		if err := decodeArgs(name, args, &a); err != nil {
			return "", err
		}
		if _, err := required(name, "facts", a.Facts); err != nil {
			return "", err
		}
		return "recorded", nil
	case ToolReply:
		var a bodyArgs
		if err := decodeArgs(name, args, &a); err != nil {
			return "", err
		}
		body, err := required(name, "body", a.Body)
		if err != nil {
			return "", err
		}
		return h.reply(ctx, body)
	case ToolReplace:
		var a titleBodyArgs
		if err := decodeArgs(name, args, &a); err != nil {
			return "", err
		}
		title, err := required(name, "title", a.Title)
		if err != nil {
			return "", err
		}
		body, err := required(name, "body", a.Body)
		if err != nil {
			return "", err
		}
		return h.replace(ctx, title, body)
	case ToolEscalate:
		var a titleBodyArgs
		if err := decodeArgs(name, args, &a); err != nil {
			return "", err
		}
		title, err := required(name, "title", a.Title)
		if err != nil {
			return "", err
		}
		body, err := required(name, "body", a.Body)
		if err != nil {
			return "", err
		}
		return h.escalate(ctx, title, body)
	}
	return "", fmt.Errorf("unknown tool %q", name)
}

type settlement struct {
	kind string
	url  string
}

func (h *handler) settlement(ctx context.Context, q questionMeta) (settlement, bool, error) {
	lines, err := h.gh.CommentLines(ctx, q.Ref.Repo, q.Ref.Number)
	if err != nil {
		return settlement{}, false, err
	}
	for _, l := range lines {
		m, ok := markers.ParseRaw(l.Line)
		if !ok || !m.IsInt("question", q.Question) {
			continue
		}
		switch m.Kind {
		case "reply", "replaced", "escalated":
			return settlement{kind: m.Kind, url: l.URL}, true, nil
		}
	}
	return settlement{}, false, nil
}

func alreadyRecorded(q questionMeta, s settlement) string {
	return fmt.Sprintf("Question %d on %s is already settled (%s): %s. Nothing new was written.", q.Question, q.Ref.Text, s.kind, s.url)
}

func (h *handler) reply(ctx context.Context, body string) (string, error) {
	q, err := h.session.questionMeta()
	if err != nil {
		return "", err
	}
	existing, settled, err := h.settlement(ctx, q)
	if err != nil {
		return "", err
	}
	if settled {
		return alreadyRecorded(q, existing), nil
	}
	url, err := h.gh.CreateComment(ctx, q.Ref.Repo, q.Ref.Number, body+markers.FormatReply(q.Question))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Replied to question %d on %s: %s", q.Question, q.Ref.Text, url), nil
}

func (h *handler) replace(ctx context.Context, title, body string) (string, error) {
	q, err := h.session.questionMeta()
	if err != nil {
		return "", err
	}
	env, err := h.session.github()
	if err != nil {
		return "", err
	}
	launch, err := h.session.launchLink()
	if err != nil {
		return "", err
	}
	codeIdx := slices.IndexFunc(env.Code, func(c config.CodeRepo) bool { return sameRepo(c.Repo, q.Ref.Repo) })
	if codeIdx < 0 {
		return "", fmt.Errorf("%s is not a code repository in MEERKAT_GITHUB", q.Ref.Repo)
	}
	code := env.Code[codeIdx]
	existing, settled, err := h.settlement(ctx, q)
	if err != nil {
		return "", err
	}
	if settled && existing.kind != "replaced" {
		return alreadyRecorded(q, existing), nil
	}
	var done []string

	questionCreatedAt, err := h.gh.CommentCreatedAt(ctx, q.Ref.Repo, q.Question)
	if err != nil {
		return "", err
	}
	candidates, err := h.gh.IssueLines(ctx, q.Ref.Repo, questionCreatedAt)
	if err != nil {
		return "", err
	}
	reused := slices.IndexFunc(candidates, func(c github.Line) bool {
		m, ok := markers.ParseRaw(c.Line)
		if !ok || m.Kind != "replaces" || !m.IsInt("question", q.Question) {
			return false
		}
		old, isString := m.String("old")
		return isString && q.Ref.matches(old)
	})
	var created github.Info
	if reused >= 0 {
		created, err = h.gh.IssueInfo(ctx, q.Ref.Repo, candidates[reused].Number)
		if err != nil {
			return "", err
		}
		done = append(done, "reused new issue "+created.URL)
	} else {
		created, err = h.gh.CreateIssue(ctx, q.Ref.Repo, title, body+markers.FormatReplaces(q.Ref.Text, q.Question))
		if err != nil {
			return "", err
		}
		done = append(done, "created new issue "+created.URL)
	}
	newRef, err := parseRef(fmt.Sprintf("%s#%d", q.Ref.Repo, created.Number))
	if err != nil {
		return "", err
	}

	issues, err := h.gh.ParentIssues(ctx, q.Ref.Owner, q.Ref.Name, q.Ref.Number, created.Number)
	if err != nil {
		return "", err
	}
	oldIssue, newIssue := issues.Old, issues.New
	if oldIssue.Parent != nil {
		if newIssue.Parent == nil || newIssue.Parent.ID != oldIssue.Parent.ID {
			if err := h.gh.AddSubIssue(ctx, oldIssue.Parent.ID, newIssue.ID); err != nil {
				return "", err
			}
		}
		done = append(done, "sub-issue of "+oldIssue.Parent.URL)
	} else {
		done = append(done, q.Ref.Text+" has no parent issue, so the new issue has none")
	}
	f := env.Fields
	link := dispatchLink(launch, newRef, code.Cwd)
	published := strings.Contains(created.Body, link)
	newItem, err := h.projectItem(ctx, newIssue.ID)
	if err != nil {
		return "", err
	}
	if err := h.setOption(ctx, newItem, f.Kind.Name, f.Kind.Options.Implementation); err != nil {
		return "", err
	}
	if !published {
		if err := h.setOption(ctx, newItem, f.Status.Name, f.Status.Options.Todo); err != nil {
			return "", err
		}
	}
	if err := h.setOption(ctx, newItem, f.Proposer.Name, f.Proposer.Options.QA); err != nil {
		return "", err
	}
	if published {
		done = append(done, fmt.Sprintf("Project %s=%s, %s=%s (%s left to dispatch: the link was already published)",
			f.Kind.Name, f.Kind.Options.Implementation, f.Proposer.Name, f.Proposer.Options.QA, f.Status.Name))
	} else {
		done = append(done, fmt.Sprintf("Project %s=%s, %s=%s, %s=%s",
			f.Kind.Name, f.Kind.Options.Implementation, f.Status.Name, f.Status.Options.Todo, f.Proposer.Name, f.Proposer.Options.QA))
	}

	if !published {
		linked := markers.InsertBeforeMarker(created.Body, "[启动 dispatch]("+link+")")
		if err := h.gh.SetIssueBody(ctx, q.Ref.Repo, created.Number, linked); err != nil {
			return "", err
		}
		done = append(done, "added the dispatch link")
	}

	if settled {
		done = append(done, "old issue already has the replaced marker "+existing.url)
	} else {
		url, err := h.gh.CreateComment(ctx, q.Ref.Repo, q.Ref.Number, markers.FirstParagraph(body)+markers.FormatReplaced(q.Question, newRef.Text))
		if err != nil {
			return "", err
		}
		done = append(done, "replaced marker on the old issue "+url)
	}
	oldItem, err := h.projectItem(ctx, oldIssue.ID)
	if err != nil {
		return "", err
	}
	if err := h.setOption(ctx, oldItem, f.Status.Name, f.Status.Options.Superseded); err != nil {
		return "", err
	}
	if err := h.gh.CloseNotPlanned(ctx, q.Ref.Repo, q.Ref.Number); err != nil {
		return "", err
	}
	done = append(done, fmt.Sprintf("%s %s=%s, closed as not planned", q.Ref.Text, f.Status.Name, f.Status.Options.Superseded))

	return fmt.Sprintf("Replaced %s by %s for question %d:\n- %s", q.Ref.Text, newRef.Text, q.Question, strings.Join(done, "\n- ")), nil
}

func (h *handler) escalate(ctx context.Context, title, body string) (string, error) {
	q, err := h.session.questionMeta()
	if err != nil {
		return "", err
	}
	env, err := h.session.github()
	if err != nil {
		return "", err
	}
	existing, settled, err := h.settlement(ctx, q)
	if err != nil {
		return "", err
	}
	if settled {
		return alreadyRecorded(q, existing), nil
	}
	var done []string

	agendas, err := h.gh.IssueLines(ctx, env.AgendaRepo, "")
	if err != nil {
		return "", err
	}
	reused := slices.IndexFunc(agendas, func(a github.Line) bool {
		m, ok := markers.ParseRaw(a.Line)
		if !ok || m.Kind != "escalation" || !m.IsInt("question", q.Question) {
			return false
		}
		issue, isString := m.String("issue")
		return isString && q.Ref.matches(issue)
	})
	var agenda github.Info
	if reused >= 0 {
		l := agendas[reused]
		agenda = github.Info{Number: l.Number, NodeID: l.NodeID, URL: l.URL}
		done = append(done, "reused proposal issue "+agenda.URL)
	} else {
		agenda, err = h.gh.CreateIssue(ctx, env.AgendaRepo, title, body+markers.FormatEscalation(q.Ref.Text, q.Question))
		if err != nil {
			return "", err
		}
		done = append(done, "created proposal issue "+agenda.URL)
	}
	agendaRef := fmt.Sprintf("%s#%d", env.AgendaRepo, agenda.Number)
	f := env.Fields
	item, err := h.projectItem(ctx, agenda.NodeID)
	if err != nil {
		return "", err
	}
	if err := h.setOption(ctx, item, f.Kind.Name, f.Kind.Options.Proposal); err != nil {
		return "", err
	}
	if err := h.setOption(ctx, item, f.Proposer.Name, f.Proposer.Options.QA); err != nil {
		return "", err
	}
	done = append(done, fmt.Sprintf("Project %s=%s, %s=%s", f.Kind.Name, f.Kind.Options.Proposal, f.Proposer.Name, f.Proposer.Options.QA))

	text := "该提问需要议会决策，已提为方案议题 " + agendaRef + "；议会定案后以答复或取代处理。" + markers.FormatEscalated(q.Question, agendaRef)
	url, err := h.gh.CreateComment(ctx, q.Ref.Repo, q.Ref.Number, text)
	if err != nil {
		return "", err
	}
	done = append(done, fmt.Sprintf("escalated marker on %s %s", q.Ref.Text, url))
	return fmt.Sprintf("Escalated question %d on %s to %s:\n- %s", q.Question, q.Ref.Text, agendaRef, strings.Join(done, "\n- ")), nil
}

func (h *handler) projectIDs(ctx context.Context) (github.Project, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.project != nil {
		return *h.project, nil
	}
	p, err := h.resolveProject(ctx)
	if err != nil {
		return github.Project{}, err
	}
	h.project = &p
	return p, nil
}

func (h *handler) resolveProject(ctx context.Context) (github.Project, error) {
	env, err := h.session.github()
	if err != nil {
		return github.Project{}, err
	}
	p, found, err := h.gh.ResolveProject(ctx, env.Project.Owner, env.Project.Number)
	if err != nil {
		return github.Project{}, err
	}
	if !found {
		return github.Project{}, fmt.Errorf("Project %s #%d not found", env.Project.Owner, env.Project.Number)
	}
	f := env.Fields
	selects := []struct {
		name    string
		options []string
	}{
		{f.Status.Name, []string{f.Status.Options.Todo, f.Status.Options.InProgress, f.Status.Options.Done, f.Status.Options.Superseded}},
		{f.Kind.Name, []string{f.Kind.Options.User, f.Kind.Options.Proposal, f.Kind.Options.Implementation}},
		{f.Proposer.Name, []string{f.Proposer.Options.User, f.Proposer.Options.QA, f.Proposer.Options.Coordination}},
	}
	for _, sel := range selects {
		field, ok := p.Fields[sel.name]
		if !ok {
			return github.Project{}, fmt.Errorf("Project field %s not found", sel.name)
		}
		for _, option := range sel.options {
			if _, ok := field.Options[option]; !ok {
				return github.Project{}, fmt.Errorf("Project field %s has no option %s", sel.name, option)
			}
		}
	}
	if _, ok := p.Fields[f.Agenda.Name]; !ok {
		return github.Project{}, fmt.Errorf("Project field %s not found", f.Agenda.Name)
	}
	return p, nil
}

func (h *handler) existingItem(ctx context.Context, contentID string) (string, bool, error) {
	p, err := h.projectIDs(ctx)
	if err != nil {
		return "", false, err
	}
	return h.gh.ProjectItemOf(ctx, contentID, p.ID)
}

func (h *handler) projectItem(ctx context.Context, contentID string) (string, error) {
	if id, found, err := h.existingItem(ctx, contentID); err != nil || found {
		return id, err
	}
	p, err := h.projectIDs(ctx)
	if err != nil {
		return "", err
	}
	id, err := h.gh.AddProjectItem(ctx, p.ID, contentID)
	if err == nil {
		return id, nil
	}
	if !strings.Contains(err.Error(), contentExists) {
		return "", err
	}
	raced, found, lookupErr := h.existingItem(ctx, contentID)
	if lookupErr != nil {
		return "", lookupErr
	}
	if !found {
		return "", err
	}
	return raced, nil
}

func (h *handler) setOption(ctx context.Context, itemID, fieldName, optionName string) error {
	p, err := h.projectIDs(ctx)
	if err != nil {
		return err
	}
	field, ok := p.Fields[fieldName]
	optionID := field.Options[optionName]
	if !ok || optionID == "" {
		return fmt.Errorf("Project field %s option %s not resolved", fieldName, optionName)
	}
	return h.gh.SetProjectOption(ctx, p.ID, itemID, field.ID, optionID)
}
