package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/markers"
)

type Line struct {
	Number int
	NodeID string
	URL    string
	Line   string
}

type Info struct {
	Number int    `json:"number"`
	NodeID string `json:"node_id"`
	URL    string `json:"html_url"`
	Body   string `json:"body"`
}

type ProjectField struct {
	ID      string
	Options map[string]string
}

type Project struct {
	ID     string
	Fields map[string]ProjectField
}

type Parent struct {
	ID  string
	URL string
}

type ParentedIssue struct {
	ID     string
	Parent *Parent
}

type Parents struct {
	Old ParentedIssue
	New ParentedIssue
}

func EncodeURIComponent(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(s))
	for i := range len(s) {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', strings.IndexByte("-_.!~*'()", c) >= 0:
			b.WriteByte(c)
		default:
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0xf])
		}
	}
	return b.String()
}

func (c *Client) lines(ctx context.Context, path string) ([]Line, error) {
	var out []Line
	err := pages(ctx, c, path, func(page []json.RawMessage) error {
		for _, raw := range page {
			if trimmed := bytes.TrimSpace(raw); len(trimmed) == 0 || trimmed[0] != '{' {
				continue
			}
			var item struct {
				Number      int             `json:"number"`
				NodeID      string          `json:"node_id"`
				URL         string          `json:"html_url"`
				Body        string          `json:"body"`
				PullRequest json.RawMessage `json:"pull_request"`
			}
			if err := json.Unmarshal(raw, &item); err != nil {
				return err
			}
			if len(item.PullRequest) > 0 && string(item.PullRequest) != "null" {
				continue
			}
			out = append(out, Line{Number: item.Number, NodeID: item.NodeID, URL: item.URL, Line: markers.LastLine(item.Body)})
		}
		return nil
	})
	return out, err
}

func (c *Client) CommentLines(ctx context.Context, repo string, number int) ([]Line, error) {
	return c.lines(ctx, fmt.Sprintf("repos/%s/issues/%d/comments?per_page=100", repo, number))
}

func (c *Client) IssueLines(ctx context.Context, repo, since string) ([]Line, error) {
	path := fmt.Sprintf("repos/%s/issues?state=all", repo)
	if since != "" {
		path += "&since=" + EncodeURIComponent(since)
	}
	return c.lines(ctx, path+"&per_page=100")
}

func (c *Client) send(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		buf := new(bytes.Buffer)
		enc := json.NewEncoder(buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(in); err != nil {
			return err
		}
		body = buf
	}
	return c.rest.DoWithContext(ctx, method, path, body, out)
}

func (c *Client) CommentCreatedAt(ctx context.Context, repo string, id int64) (string, error) {
	var cm struct {
		CreatedAt string `json:"created_at"`
	}
	if err := c.send(ctx, http.MethodGet, fmt.Sprintf("repos/%s/issues/comments/%d", repo, id), nil, &cm); err != nil {
		return "", fmt.Errorf("comment %d of %s: %w", id, repo, err)
	}
	return cm.CreatedAt, nil
}

func (c *Client) CreateComment(ctx context.Context, repo string, number int, body string) (string, error) {
	var cm struct {
		URL string `json:"html_url"`
	}
	in := struct {
		Body string `json:"body"`
	}{body}
	if err := c.send(ctx, http.MethodPost, fmt.Sprintf("repos/%s/issues/%d/comments", repo, number), in, &cm); err != nil {
		return "", fmt.Errorf("comment on %s#%d: %w", repo, number, err)
	}
	return cm.URL, nil
}

func (c *Client) IssueInfo(ctx context.Context, repo string, number int) (Info, error) {
	var info Info
	if err := c.send(ctx, http.MethodGet, fmt.Sprintf("repos/%s/issues/%d", repo, number), nil, &info); err != nil {
		return Info{}, fmt.Errorf("issue %s#%d: %w", repo, number, err)
	}
	return info, nil
}

func (c *Client) CreateIssue(ctx context.Context, repo, title, body string) (Info, error) {
	in := struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}{title, body}
	var info Info
	if err := c.send(ctx, http.MethodPost, fmt.Sprintf("repos/%s/issues", repo), in, &info); err != nil {
		return Info{}, fmt.Errorf("create issue in %s: %w", repo, err)
	}
	return info, nil
}

func (c *Client) SetIssueBody(ctx context.Context, repo string, number int, body string) error {
	in := struct {
		Body string `json:"body"`
	}{body}
	var res json.RawMessage
	if err := c.send(ctx, http.MethodPatch, fmt.Sprintf("repos/%s/issues/%d", repo, number), in, &res); err != nil {
		return fmt.Errorf("update %s#%d: %w", repo, number, err)
	}
	return nil
}

func (c *Client) CloseNotPlanned(ctx context.Context, repo string, number int) error {
	in := struct {
		State       string `json:"state"`
		StateReason string `json:"state_reason"`
	}{"closed", "not_planned"}
	var res json.RawMessage
	if err := c.send(ctx, http.MethodPatch, fmt.Sprintf("repos/%s/issues/%d", repo, number), in, &res); err != nil {
		return fmt.Errorf("close %s#%d: %w", repo, number, err)
	}
	return nil
}

func (c *Client) graphql(ctx context.Context, query string, variables map[string]any, out any) error {
	var data json.RawMessage
	err := c.gql.DoWithContext(ctx, query, variables, &data)
	var gqlErr *api.GraphQLError
	if errors.As(err, &gqlErr) {
		messages := make([]string, len(gqlErr.Errors))
		for i, e := range gqlErr.Errors {
			messages[i] = e.Message
		}
		return fmt.Errorf("GraphQL: %s", strings.Join(messages, "; "))
	}
	if err != nil {
		return err
	}
	if len(data) == 0 || string(data) == "null" {
		return errors.New("GraphQL: no data")
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

func (c *Client) ResolveProject(ctx context.Context, owner string, number int) (Project, bool, error) {
	var res struct {
		RepositoryOwner *struct {
			ProjectV2 *struct {
				ID     string `json:"id"`
				Fields struct {
					Nodes []struct {
						ID      string `json:"id"`
						Name    string `json:"name"`
						Options []struct {
							ID   string `json:"id"`
							Name string `json:"name"`
						} `json:"options"`
					} `json:"nodes"`
				} `json:"fields"`
			} `json:"projectV2"`
		} `json:"repositoryOwner"`
	}
	if err := c.graphql(ctx, queryProject, map[string]any{"owner": owner, "number": number}, &res); err != nil {
		return Project{}, false, err
	}
	if res.RepositoryOwner == nil || res.RepositoryOwner.ProjectV2 == nil {
		return Project{}, false, nil
	}
	p := res.RepositoryOwner.ProjectV2
	out := Project{ID: p.ID, Fields: make(map[string]ProjectField, len(p.Fields.Nodes))}
	for _, n := range p.Fields.Nodes {
		if n.ID == "" || n.Name == "" {
			continue
		}
		options := make(map[string]string, len(n.Options))
		for _, o := range n.Options {
			options[o.Name] = o.ID
		}
		out.Fields[n.Name] = ProjectField{ID: n.ID, Options: options}
	}
	return out, true, nil
}

func (c *Client) ProjectItemOf(ctx context.Context, contentID, projectID string) (string, bool, error) {
	var res struct {
		Node *struct {
			ProjectItems struct {
				Nodes []struct {
					ID      string `json:"id"`
					Project struct {
						ID string `json:"id"`
					} `json:"project"`
				} `json:"nodes"`
			} `json:"projectItems"`
		} `json:"node"`
	}
	if err := c.graphql(ctx, queryProjectItems, map[string]any{"contentId": contentID}, &res); err != nil {
		return "", false, err
	}
	if res.Node == nil {
		return "", false, nil
	}
	for _, n := range res.Node.ProjectItems.Nodes {
		if n.Project.ID == projectID {
			return n.ID, true, nil
		}
	}
	return "", false, nil
}

func (c *Client) AddProjectItem(ctx context.Context, projectID, contentID string) (string, error) {
	var res struct {
		Add struct {
			Item struct {
				ID string `json:"id"`
			} `json:"item"`
		} `json:"addProjectV2ItemById"`
	}
	if err := c.graphql(ctx, mutationAddProjectItem, map[string]any{"projectId": projectID, "contentId": contentID}, &res); err != nil {
		return "", err
	}
	return res.Add.Item.ID, nil
}

func (c *Client) SetProjectOption(ctx context.Context, projectID, itemID, fieldID, optionID string) error {
	vars := map[string]any{"projectId": projectID, "itemId": itemID, "fieldId": fieldID, "optionId": optionID}
	return c.graphql(ctx, mutationSetOption, vars, nil)
}

func (c *Client) ParentIssues(ctx context.Context, owner, name string, oldNumber, newNumber int) (Parents, error) {
	type issue struct {
		ID     string `json:"id"`
		Parent *struct {
			ID  string `json:"id"`
			URL string `json:"url"`
		} `json:"parent"`
	}
	var res struct {
		Repository *struct {
			OldIssue *issue `json:"oldIssue"`
			NewIssue *issue `json:"newIssue"`
		} `json:"repository"`
	}
	if err := c.graphql(ctx, queryParents, map[string]any{"owner": owner, "name": name, "old": oldNumber, "new": newNumber}, &res); err != nil {
		return Parents{}, err
	}
	if res.Repository == nil || res.Repository.OldIssue == nil || res.Repository.NewIssue == nil {
		return Parents{}, fmt.Errorf("issues %s/%s#%d and #%d not found", owner, name, oldNumber, newNumber)
	}
	conv := func(i *issue) ParentedIssue {
		out := ParentedIssue{ID: i.ID}
		if i.Parent != nil {
			out.Parent = &Parent{ID: i.Parent.ID, URL: i.Parent.URL}
		}
		return out
	}
	return Parents{Old: conv(res.Repository.OldIssue), New: conv(res.Repository.NewIssue)}, nil
}

func (c *Client) AddSubIssue(ctx context.Context, parentID, subIssueID string) error {
	return c.graphql(ctx, mutationAddSubIssue, map[string]any{"issueId": parentID, "subIssueId": subIssueID}, nil)
}
