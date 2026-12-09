package github

import (
	"context"
	"fmt"
	"net/http"
)

type Thread struct {
	Title    string
	State    string
	Author   *string
	Body     *string
	Comments []ThreadComment
}

type ThreadComment struct {
	ID        int64
	Author    *string
	CreatedAt string
	Body      *string
}

type threadUser struct {
	Login string `json:"login"`
}

func (u *threadUser) login() *string {
	if u == nil {
		return nil
	}
	return &u.Login
}

func (c *Client) ReadThread(ctx context.Context, repo string, number int) (Thread, error) {
	var is struct {
		Title string      `json:"title"`
		State string      `json:"state"`
		Body  *string     `json:"body"`
		User  *threadUser `json:"user"`
	}
	if err := c.rest.DoWithContext(ctx, http.MethodGet, fmt.Sprintf("repos/%s/issues/%d", repo, number), nil, &is); err != nil {
		return Thread{}, fmt.Errorf("issue %s#%d: %w", repo, number, err)
	}
	t := Thread{Title: is.Title, State: is.State, Author: is.User.login(), Body: is.Body}
	type comment struct {
		ID        int64       `json:"id"`
		Body      *string     `json:"body"`
		CreatedAt string      `json:"created_at"`
		User      *threadUser `json:"user"`
	}
	err := eachPage(ctx, c.rest, fmt.Sprintf("repos/%s/issues/%d/comments?per_page=100", repo, number), func(page []comment) error {
		for _, cm := range page {
			t.Comments = append(t.Comments, ThreadComment{ID: cm.ID, Author: cm.User.login(), CreatedAt: cm.CreatedAt, Body: cm.Body})
		}
		return nil
	})
	if err != nil {
		return Thread{}, fmt.Errorf("comments of %s#%d: %w", repo, number, err)
	}
	return t, nil
}
