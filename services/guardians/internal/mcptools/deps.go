package mcptools

import (
	"context"

	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/github"
)

type GitHub interface {
	CommentLines(ctx context.Context, repo string, number int) ([]github.Line, error)
	IssueLines(ctx context.Context, repo, since string) ([]github.Line, error)
	CommentCreatedAt(ctx context.Context, repo string, id int64) (string, error)
	CreateComment(ctx context.Context, repo string, number int, body string) (string, error)
	IssueInfo(ctx context.Context, repo string, number int) (github.Info, error)
	CreateIssue(ctx context.Context, repo, title, body string) (github.Info, error)
	SetIssueBody(ctx context.Context, repo string, number int, body string) error
	CloseNotPlanned(ctx context.Context, repo string, number int) error
	ResolveProject(ctx context.Context, owner string, number int) (github.Project, bool, error)
	ProjectItemOf(ctx context.Context, contentID, projectID string) (string, bool, error)
	AddProjectItem(ctx context.Context, projectID, contentID string) (string, error)
	SetProjectOption(ctx context.Context, projectID, itemID, fieldID, optionID string) error
	ParentIssues(ctx context.Context, owner, name string, oldNumber, newNumber int) (github.Parents, error)
	AddSubIssue(ctx context.Context, parentID, subIssueID string) error
}

var _ GitHub = (*github.Client)(nil)

type Deps struct {
	GitHub GitHub
}
