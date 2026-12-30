package mcptools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/mouriya-s-lab/meerkat/services/council/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/github"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/markers"
)

const (
	recorded       = "recorded"
	draftWithdrawn = "null: only a revise session may withdraw the agenda"
)

func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

func jsTrim(s string) string { return strings.TrimFunc(s, isJSSpace) }

func sameRef(a, b string) bool {
	return strings.ToLower(jsTrim(a)) == strings.ToLower(jsTrim(b))
}

var refPattern = regexp.MustCompile(`^([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)#([1-9][0-9]*)$`)

func parseRef(ref string) (repo string, number int, ok bool) {
	m := refPattern.FindStringSubmatch(jsTrim(ref))
	if m == nil {
		return "", 0, false
	}
	n, err := strconv.Atoi(m[2])
	if err != nil {
		return "", 0, false
	}
	return m[1], n, true
}

func joined(xs []string) string { return strings.Join(xs, ", ") }

func orElse(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func orQuestion(s *string) string {
	if s == nil {
		return "?"
	}
	return *s
}

func orEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

type readIssueArgs struct {
	Ref string `json:"ref"`
}

func (h *handlers) readIssue() tool {
	input := object{
		req("ref", str{}, fmt.Sprintf("Issue reference %s#<number>", h.c.AgendaRepo)),
	}
	return bind("meerkat_read_issue",
		fmt.Sprintf("Read an issue of the agenda repository %s: title, body and every comment.", h.c.AgendaRepo),
		input,
		func(ctx context.Context, a readIssueArgs) (string, error) {
			repo, number, ok := parseRef(a.Ref)
			if !ok || !sameRef(repo, h.c.AgendaRepo) {
				return "", fmt.Errorf("ref must be %s#<number>; got %s", h.c.AgendaRepo, a.Ref)
			}
			t, err := h.issues.ReadThread(ctx, h.c.AgendaRepo, number)
			if err != nil {
				return "", err
			}
			return renderThread(h.c.AgendaRepo, number, t), nil
		})
}

func renderThread(repo string, number int, t github.Thread) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n%s#%d · %s · by %s\n\n%s", t.Title, repo, number, t.State, orQuestion(t.Author), orEmpty(t.Body))
	for _, c := range t.Comments {
		fmt.Fprintf(&b, "\n\n---\n## comment %d by %s at %s\n\n%s", c.ID, orQuestion(c.Author), c.CreatedAt, orEmpty(c.Body))
	}
	return b.String()
}

type lookupRepoArgs struct {
	Repo     string  `json:"repo"`
	Question string  `json:"question"`
	Model    *string `json:"model"`
	Agent    *string `json:"agent"`
}

type lookupRepoRequest struct {
	Seat     string `json:"seat"`
	Model    string `json:"model"`
	Repo     string `json:"repo"`
	Question string `json:"question"`
	Agenda   string `json:"agenda"`
	Agent    string `json:"agent,omitempty"`
}

type lookupRepoResponse struct {
	Session string  `json:"session"`
	Facts   *string `json:"facts"`
}

func (h *handlers) lookupRepo() tool {
	repos := orElse(joined(h.accessRepos), "none")
	models := orElse(joined(h.accessModels), "none")
	def := orElse(h.c.RepoAccess.Default, "none")
	input := object{
		req("repo", str{}, "Repository owner/name, one of: "+repos),
		req("question", str{}, "What to find out in that repository"),
		opt("model", str{}, "Lookup model; default "+def),
		opt("agent", str{}, "Optional QA agent id; omit to use the repository's default route"),
	}
	description := "Ask repository QA to look up a code, design or omp repository for you and return facts with sources. " +
		fmt.Sprintf("Repositories you may query: %s. Models: %s (default %s).", repos, models, def)
	return bind("meerkat_lookup_repo", description, input, h.lookupRepoCall)
}

func (h *handlers) lookupRepoCall(ctx context.Context, a lookupRepoArgs) (string, error) {
	model := h.c.RepoAccess.Default
	if a.Model != nil {
		model = *a.Model
	}
	if !slices.Contains(h.accessModels, model) {
		return "", fmt.Errorf("model %s is not in the repo-access mapping of seat %s (repo-access.yaml: default %s, others [%s])",
			orElse(model, "(none)"), h.c.Seat, orElse(h.c.RepoAccess.Default, "none"), joined(h.c.RepoAccess.Others))
	}
	i := slices.IndexFunc(h.accessRepos, func(r string) bool { return sameRef(r, a.Repo) })
	if i < 0 {
		return "", fmt.Errorf("repo %s is not readable by seat %s: repo-access.yaml content [%s] covers [%s]",
			a.Repo, h.c.Seat, joined(h.accessContent), joined(h.accessRepos))
	}
	payload := lookupRepoRequest{Seat: h.c.Seat, Model: model, Repo: h.accessRepos[i], Question: a.Question, Agenda: string(h.c.Ref)}
	if a.Agent != nil && *a.Agent != "" {
		payload.Agent = *a.Agent
	}
	body, err := marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.qaURL+"/v1/lookups", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("meerkat-qa: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("meerkat-qa: %w", err)
	}
	defer resp.Body.Close()
	text, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("meerkat-qa: reading the response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("meerkat-qa %d: %s", resp.StatusCode, text)
	}
	var res lookupRepoResponse
	if err := json.Unmarshal(text, &res); err != nil {
		return "", fmt.Errorf("meerkat-qa: invalid response: %w", err)
	}
	if res.Facts == nil {
		return "", errors.New("meerkat-qa: the response has no facts")
	}
	return *res.Facts, nil
}

type resolveArgs struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

type draftRow struct {
	ID       string           `json:"id"`
	Category string           `json:"category"`
	Deliver  *markers.Deliver `json:"deliver"`
}

type draftArgs struct {
	Rows      []draftRow   `json:"rows"`
	Resolve   *resolveArgs `json:"resolve"`
	Withdrawn *string      `json:"withdrawn"`
}

func (h *handlers) draft() tool {
	withdrawnDesc := draftWithdrawn
	if h.c.Kind == config.KindRevise {
		withdrawnDesc = "Reason the agenda is withdrawn, or null"
	}
	row := object{
		req("id", str{}, "Row id <agenda>-<two-digit sequence>, e.g. D3-01"),
		req("what", str{}, ""),
		req("where", str{}, ""),
		req("how", str{}, ""),
		req("tradeoff", str{}, ""),
		req("category", str{}, "One of: "+h.categories),
		req("missingDesign", boolean{}, ""),
		opt("deliver", nullable{object{
			req("repo", str{}, ""),
			req("title", str{}, ""),
			req("body", str{}, ""),
		}}, fmt.Sprintf("Implementation issue to create in one of %s; omit this field (do not pass a key at all) when the row has no implementation issue",
			orElse(joined(h.c.Repos.Code), "no repository"))),
	}
	input := object{
		req("rows", array{row}, ""),
		req("supersedes", array{str{}}, "Old proposal issue refs a user issue supersedes; [] for proposal issues"),
		opt("resolve", nullable{object{
			req("kind", enum{"reply", "replace"}, ""),
			req("text", str{}, ""),
		}}, "How the escalated question is resolved; null when the issue was not raised from a question"),
		opt("withdrawn", nullable{str{}}, withdrawnDesc),
	}
	return bind("meerkat_draft",
		"Submit this review's decision table; a successful call ends your task. The program assigns the version.",
		input, h.draftCall)
}

func (h *handlers) draftCall(_ context.Context, a draftArgs) (string, error) {
	if h.c.Kind == config.KindDraft && a.Withdrawn != nil {
		return "", errors.New("withdrawn must be " + draftWithdrawn)
	}
	if a.Withdrawn != nil && jsTrim(*a.Withdrawn) == "" {
		return "", errors.New("withdrawn is an empty reason; give the reason or null")
	}
	if len(a.Rows) == 0 && a.Withdrawn == nil {
		return "", errors.New("rows is empty and withdrawn is null")
	}
	ids := make(map[string]bool, len(a.Rows))
	for i, r := range a.Rows {
		if jsTrim(r.ID) == "" {
			return "", fmt.Errorf("rows[%d].id is empty", i)
		}
		if ids[r.ID] {
			return "", fmt.Errorf("rows[%d].id %s is used twice", i, r.ID)
		}
		ids[r.ID] = true
		if !slices.Contains(h.c.Categories, r.Category) {
			return "", fmt.Errorf("rows[%d] (%s): category %s is not one of: %s", i, r.ID, r.Category, h.categories)
		}
		if r.Deliver == nil {
			continue
		}
		if empties := emptyDeliverFields(r.Deliver.Repo, r.Deliver.Title, r.Deliver.Body); len(empties) > 0 {
			return "", fmt.Errorf("rows[%d] (%s): deliver.%s must be non-blank; omit deliver entirely (no key) for a row with no implementation issue",
				i, r.ID, strings.Join(empties, ", deliver."))
		}
		if err := checkDeliver(h.c.Repos.Code, r.ID, r.Deliver); err != nil {
			return "", err
		}
	}
	if h.c.Escalation != nil && a.Resolve == nil {
		return "", fmt.Errorf("resolve required: %s question %d", h.c.Escalation.Issue, h.c.Escalation.Question)
	}
	return recorded, nil
}

const (
	choiceApprove = "approve"
	choiceOppose  = "oppose"
	choiceVeto    = "veto"
)

type voteRow struct {
	Row            string  `json:"row"`
	Choice         string  `json:"choice"`
	Counterexample *string `json:"counterexample"`
	Citation       *string `json:"citation"`
}

type voteArgs struct {
	Rows []voteRow `json:"rows"`
}

func (h *handlers) vote() tool {
	input := object{
		req("rows", array{object{
			req("row", str{}, "Row id of the draft"),
			req("choice", enum{choiceApprove, choiceOppose, choiceVeto}, ""),
			req("counterexample", nullable{str{}}, "Reproducible counterexample; required for oppose"),
			req("citation", nullable{str{}}, "User issue ref the veto cites; required for veto"),
			req("classification", nullable{str{}}, "Your view of the row's category, or null"),
		}}, ""),
	}
	return bind("meerkat_vote",
		"Cast this seat's vote on every row of the current draft; a successful call ends your task.",
		input, h.voteCall)
}

func (h *handlers) voteCall(_ context.Context, a voteArgs) (string, error) {
	draft := h.c.Draft
	if draft == nil {
		return "", errors.New("no draft to vote on")
	}
	want := make([]string, len(draft.Rows))
	for i, r := range draft.Rows {
		want[i] = r.ID
	}
	seen := make(map[string]bool, len(a.Rows))
	for i, r := range a.Rows {
		if !slices.Contains(want, r.Row) {
			return "", fmt.Errorf("rows[%d].row %s is not a row of draft v%d: [%s]", i, r.Row, draft.Version, joined(want))
		}
		if seen[r.Row] {
			return "", fmt.Errorf("rows[%d].row %s is voted twice", i, r.Row)
		}
		seen[r.Row] = true
		switch r.Choice {
		case choiceOppose:
			if r.Counterexample == nil || jsTrim(*r.Counterexample) == "" {
				return "", fmt.Errorf("rows[%d] (%s): oppose needs a non-empty counterexample", i, r.Row)
			}
		case choiceVeto:
			if !slices.Contains(h.c.Rights, config.RightVeto) {
				return "", fmt.Errorf("rows[%d] (%s): seat %s has no veto right", i, r.Row, h.c.Seat)
			}
			if r.Citation == nil || *r.Citation == "" || !slices.ContainsFunc(h.userRefs, func(ref string) bool { return sameRef(ref, *r.Citation) }) {
				return "", fmt.Errorf("rows[%d] (%s): veto must cite a user issue: [%s]", i, r.Row, joined(h.userRefs))
			}
		case choiceApprove:
		}
	}
	var missing []string
	for _, id := range want {
		if !seen[id] {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		return "", fmt.Errorf("rows missing for draft v%d: [%s]", draft.Version, joined(missing))
	}
	return recorded, nil
}

type rulingRow struct {
	Row      string `json:"row"`
	Category string `json:"category"`
}

type rulingArgs struct {
	Rows []rulingRow `json:"rows"`
}

func (h *handlers) ruling() tool {
	disputed := joined(h.c.Disputed)
	input := object{
		req("rows", array{object{
			req("row", str{}, "Disputed row id: "+disputed),
			req("category", str{}, "One of: "+h.categories),
		}}, ""),
	}
	return bind("meerkat_ruling",
		fmt.Sprintf("Rule the category of every disputed row (%s); a successful call ends your task.", disputed),
		input, h.rulingCall)
}

func (h *handlers) rulingCall(_ context.Context, a rulingArgs) (string, error) {
	seen := make(map[string]bool, len(a.Rows))
	for i, r := range a.Rows {
		if !slices.Contains(h.c.Disputed, r.Row) {
			return "", fmt.Errorf("rows[%d].row %s is not disputed: [%s]", i, r.Row, joined(h.c.Disputed))
		}
		if seen[r.Row] {
			return "", fmt.Errorf("rows[%d].row %s is ruled twice", i, r.Row)
		}
		seen[r.Row] = true
		if !slices.Contains(h.c.Categories, r.Category) {
			return "", fmt.Errorf("rows[%d] (%s): category %s is not one of: %s", i, r.Row, r.Category, h.categories)
		}
	}
	var missing []string
	for _, id := range h.c.Disputed {
		if !seen[id] {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		return "", fmt.Errorf("disputed rows not ruled: [%s]", joined(missing))
	}
	return recorded, nil
}
