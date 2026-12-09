package mcptools

import (
	"slices"
	"testing"

	"github.com/mouriya-s-lab/meerkat/services/council/internal/markers"
)

func TestEmptyDeliverFieldsListsBlankFieldsInFieldOrder(t *testing.T) {
	tests := []struct {
		repo, title, body string
		want              []string
	}{
		{"Org/Code", "t", "b", nil},
		{"", "t", "b", []string{"repo"}},
		{"Org/Code", " \t\n ", "b", []string{"title"}},
		{" ", "t", "", []string{"repo", "body"}},
		{"", "", "", []string{"repo", "title", "body"}},
		{"\uFEFF", "\u00a0", "\u2028", []string{"repo", "title", "body"}},
		{"\u0085", "t", "b", nil},
	}
	for _, tt := range tests {
		if got := emptyDeliverFields(tt.repo, tt.title, tt.body); !slices.Equal(got, tt.want) {
			t.Errorf("emptyDeliverFields(%q, %q, %q) = %v, want %v", tt.repo, tt.title, tt.body, got, tt.want)
		}
	}
}

func TestCheckDeliver(t *testing.T) {
	code := []string{"Org/Code", "Org/Tools"}
	d := func(repo, title, body string) *markers.Deliver {
		return &markers.Deliver{Repo: repo, Title: title, Body: body}
	}
	tests := []struct {
		name    string
		repos   []string
		deliver *markers.Deliver
		want    string
	}{
		{"no deliver is no delivery", code, nil, ""},
		{"a code repository", code, d("Org/Code", "t", "b"), ""},
		{"matched ignoring case and padding", code, d(" ORG/tools ", "t", "b"), ""},
		{"a blank repo", code, d("", "t", "b"), "rows (D7-01): deliver.repo is empty"},
		{"a blank title and body", code, d("Org/Code", " ", ""), "rows (D7-01): deliver.title, deliver.body is empty"},
		{"blank fields before the repository check", nil, d("", "t", "b"), "rows (D7-01): deliver.repo is empty"},
		{"not a code repository", code, d("Org/Design", "t", "b"), "rows (D7-01): deliver.repo Org/Design is not a code repository: [Org/Code, Org/Tools]"},
		{"no code repositories", nil, d("Org/Code", "t", "b"), "rows (D7-01): deliver.repo Org/Code is not a code repository: []"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkDeliver(tt.repos, "D7-01", tt.deliver)
			switch {
			case tt.want == "" && err != nil:
				t.Fatalf("err = %v, want none", err)
			case tt.want != "" && (err == nil || err.Error() != tt.want):
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestIsCodeRepoIgnoresCaseAndPadding(t *testing.T) {
	code := []string{"Org/Code", "Org/Tools"}
	for repo, want := range map[string]bool{"Org/Tools": true, "  org/CODE ": true, "Org/Design": false, "": false} {
		if got := isCodeRepo(code, repo); got != want {
			t.Errorf("isCodeRepo(%q) = %v, want %v", repo, got, want)
		}
	}
	if isCodeRepo(nil, "Org/Code") {
		t.Error("no code repositories: nothing is a code repository")
	}
}
