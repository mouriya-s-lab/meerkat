package mcptools

import (
	"fmt"
	"slices"
	"strings"

	"github.com/mouriya-s-lab/meerkat/services/council/internal/markers"
)

func emptyDeliverFields(repo, title, body string) []string {
	var empties []string
	if jsTrim(repo) == "" {
		empties = append(empties, "repo")
	}
	if jsTrim(title) == "" {
		empties = append(empties, "title")
	}
	if jsTrim(body) == "" {
		empties = append(empties, "body")
	}
	return empties
}

func isCodeRepo(repos []string, repo string) bool {
	return slices.ContainsFunc(repos, func(c string) bool { return sameRef(c, repo) })
}

func checkDeliver(repos []string, id string, deliver *markers.Deliver) error {
	if deliver == nil {
		return nil
	}
	if empties := emptyDeliverFields(deliver.Repo, deliver.Title, deliver.Body); len(empties) > 0 {
		return fmt.Errorf("rows (%s): deliver.%s is empty", id, strings.Join(empties, ", deliver."))
	}
	if !isCodeRepo(repos, deliver.Repo) {
		return fmt.Errorf("rows (%s): deliver.repo %s is not a code repository: [%s]", id, deliver.Repo, joined(repos))
	}
	return nil
}
