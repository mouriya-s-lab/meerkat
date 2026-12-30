package github

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/cli/go-gh/v2/pkg/api"
)

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type request struct {
	Method string
	Path   string
	Query  string
	Body   string
}

type stub struct {
	*Client
	URL string

	mu       sync.Mutex
	requests []request
}

func (s *stub) seen() []request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]request(nil), s.requests...)
}

func newStub(t *testing.T, respond func(w http.ResponseWriter, r request)) *stub {
	t.Helper()
	s := &stub{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		req := request{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: string(b)}
		s.mu.Lock()
		s.requests = append(s.requests, req)
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		respond(w, req)
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	s.URL = srv.URL
	opts := api.ClientOptions{
		AuthToken: "test",
		Host:      u.Hostname(),
		Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			r2 := r.Clone(r.Context())
			r2.URL.Scheme, r2.URL.Host = u.Scheme, u.Host
			r2.URL.Path = strings.TrimPrefix(r.URL.Path, "/api/v3")
			return http.DefaultTransport.RoundTrip(r2)
		}),
	}
	rest, err := api.NewRESTClient(opts)
	if err != nil {
		t.Fatal(err)
	}
	gql, err := api.NewGraphQLClient(opts)
	if err != nil {
		t.Fatal(err)
	}
	s.Client = &Client{rest: rest, gql: gql}
	return s
}

func jsonReply(w http.ResponseWriter, v string) { fmt.Fprint(w, v) }

type gqlRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables"`
}

func gqlOf(t *testing.T, r request) gqlRequest {
	t.Helper()
	if r.Method != http.MethodPost || r.Path != "/api/graphql" {
		t.Fatalf("GraphQL request is %s %s", r.Method, r.Path)
	}
	var g gqlRequest
	if err := json.Unmarshal([]byte(r.Body), &g); err != nil {
		t.Fatal(err)
	}
	return g
}

func TestCommentLinesFollowsLinksAndKeepsOnlyTheLastLine(t *testing.T) {
	var s *stub
	s = newStub(t, func(w http.ResponseWriter, r request) {
		if strings.Contains(r.Query, "page=2") {
			jsonReply(w, `[{"html_url":"https://github.com/o/c/issues/3#c3","body":""},{"html_url":"https://github.com/o/c/issues/3#c4","body":null},{"html_url":"https://github.com/o/c/issues/3#c5","body":"  \n \r\n "}]`)
			return
		}
		w.Header().Set("Link", fmt.Sprintf(`<%s/repos/O/Code/issues/3/comments?per_page=100&page=2>; rel="next"`, s.URL))
		jsonReply(w, `[{"html_url":"https://github.com/o/c/issues/3#c1","body":"plain"},`+
			`{"html_url":"https://github.com/o/c/issues/3#c2","body":"answer\r\n\r\n<!-- meerkat:reply {\"v\":1,\"question\":5} -->  \r\n\r\n"}]`)
	})
	lines, err := s.CommentLines(context.Background(), "O/Code", 3)
	if err != nil {
		t.Fatal(err)
	}
	want := []Line{
		{URL: "https://github.com/o/c/issues/3#c1", Line: "plain"},
		{URL: "https://github.com/o/c/issues/3#c2", Line: `<!-- meerkat:reply {"v":1,"question":5} -->`},
		{URL: "https://github.com/o/c/issues/3#c3"},
		{URL: "https://github.com/o/c/issues/3#c4"},
		{URL: "https://github.com/o/c/issues/3#c5"},
	}
	if !reflect.DeepEqual(lines, want) {
		t.Fatalf("lines = %#v, want %#v", lines, want)
	}
	reqs := s.seen()
	if len(reqs) != 2 {
		t.Fatalf("requests = %#v", reqs)
	}
	if reqs[0].Method != "GET" || reqs[0].Path != "/repos/O/Code/issues/3/comments" || reqs[0].Query != "per_page=100" {
		t.Fatalf("first request = %#v", reqs[0])
	}
	if reqs[1].Path != "/repos/O/Code/issues/3/comments" || reqs[1].Query != "per_page=100&page=2" {
		t.Fatalf("second request = %#v", reqs[1])
	}
}

func TestIssueLinesAsksForAllStatesAndSkipsPullRequests(t *testing.T) {
	s := newStub(t, func(w http.ResponseWriter, r request) {
		jsonReply(w, `[`+
			`{"number":1,"node_id":"N1","html_url":"u1","body":"b\n<!-- meerkat:replaces {\"v\":1} -->","pull_request":null},`+
			`{"number":2,"node_id":"N2","html_url":"u2","body":"pr","pull_request":{"url":"x"}},`+
			`{"number":3,"node_id":"N3","html_url":"u3","body":null},`+
			`null,"text",7,[1]]`)
	})
	lines, err := s.IssueLines(context.Background(), "o/code", "2026-11-07T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	want := []Line{
		{Number: 1, NodeID: "N1", URL: "u1", Line: `<!-- meerkat:replaces {"v":1} -->`},
		{Number: 3, NodeID: "N3", URL: "u3"},
	}
	if !reflect.DeepEqual(lines, want) {
		t.Fatalf("lines = %#v, want %#v", lines, want)
	}
	if _, err := s.IssueLines(context.Background(), "o/agenda", ""); err != nil {
		t.Fatal(err)
	}
	reqs := s.seen()
	if reqs[0].Path != "/repos/o/code/issues" || reqs[0].Query != "state=all&since=2026-11-07T00%3A00%3A00Z&per_page=100" {
		t.Fatalf("scan with since = %#v", reqs[0])
	}
	if reqs[1].Path != "/repos/o/agenda/issues" || reqs[1].Query != "state=all&per_page=100" {
		t.Fatalf("scan without since = %#v", reqs[1])
	}
}

func TestRESTWritesSendTheBodiesThePluginSends(t *testing.T) {
	s := newStub(t, func(w http.ResponseWriter, r request) {
		switch {
		case r.Method == "GET" && r.Path == "/repos/o/code/issues/comments/5":
			jsonReply(w, `{"created_at":"2026-11-07T00:00:00Z"}`)
		case r.Method == "POST" && r.Path == "/repos/o/code/issues/3/comments":
			jsonReply(w, `{"html_url":"https://github.com/o/code/issues/3#c9"}`)
		case r.Method == "GET" && r.Path == "/repos/o/code/issues/12":
			jsonReply(w, `{"number":12,"node_id":"N12","html_url":"https://github.com/o/code/issues/12","body":null}`)
		case r.Method == "POST" && r.Path == "/repos/o/code/issues":
			jsonReply(w, `{"number":13,"node_id":"N13","html_url":"https://github.com/o/code/issues/13","body":"b <x> & y"}`)
		case r.Method == "PATCH":
			jsonReply(w, `{}`)
		default:
			http.NotFound(w, nil)
		}
	})
	ctx := context.Background()
	at, err := s.CommentCreatedAt(ctx, "o/code", 5)
	if err != nil || at != "2026-11-07T00:00:00Z" {
		t.Fatalf("CommentCreatedAt = %q, %v", at, err)
	}
	url, err := s.CreateComment(ctx, "o/code", 3, "a <b> & c")
	if err != nil || url != "https://github.com/o/code/issues/3#c9" {
		t.Fatalf("CreateComment = %q, %v", url, err)
	}
	info, err := s.IssueInfo(ctx, "o/code", 12)
	if err != nil || info != (Info{Number: 12, NodeID: "N12", URL: "https://github.com/o/code/issues/12"}) {
		t.Fatalf("IssueInfo = %#v, %v", info, err)
	}
	info, err = s.CreateIssue(ctx, "o/code", "T <1>", "b <x> & y")
	if err != nil || info != (Info{Number: 13, NodeID: "N13", URL: "https://github.com/o/code/issues/13", Body: "b <x> & y"}) {
		t.Fatalf("CreateIssue = %#v, %v", info, err)
	}
	if err := s.SetIssueBody(ctx, "o/code", 13, "new\n\nbody"); err != nil {
		t.Fatal(err)
	}
	if err := s.CloseNotPlanned(ctx, "o/code", 3); err != nil {
		t.Fatal(err)
	}
	want := []request{
		{"GET", "/repos/o/code/issues/comments/5", "", ""},
		{"POST", "/repos/o/code/issues/3/comments", "", `{"body":"a <b> & c"}` + "\n"},
		{"GET", "/repos/o/code/issues/12", "", ""},
		{"POST", "/repos/o/code/issues", "", `{"title":"T <1>","body":"b <x> & y"}` + "\n"},
		{"PATCH", "/repos/o/code/issues/13", "", `{"body":"new\n\nbody"}` + "\n"},
		{"PATCH", "/repos/o/code/issues/3", "", `{"state":"closed","state_reason":"not_planned"}` + "\n"},
	}
	if got := s.seen(); !reflect.DeepEqual(got, want) {
		t.Fatalf("requests = %#v\nwant %#v", got, want)
	}
}

func TestRESTFailureIsAnError(t *testing.T) {
	s := newStub(t, func(w http.ResponseWriter, r request) {
		w.WriteHeader(http.StatusNotFound)
		jsonReply(w, `{"message":"Not Found"}`)
	})
	ctx := context.Background()
	if _, err := s.CommentLines(ctx, "o/code", 3); err == nil || !strings.Contains(err.Error(), "Not Found") {
		t.Fatalf("CommentLines error = %v", err)
	}
	if _, err := s.CreateIssue(ctx, "o/code", "t", "b"); err == nil || !strings.Contains(err.Error(), "Not Found") {
		t.Fatalf("CreateIssue error = %v", err)
	}
	if err := s.CloseNotPlanned(ctx, "o/code", 3); err == nil || !strings.Contains(err.Error(), "Not Found") {
		t.Fatalf("CloseNotPlanned error = %v", err)
	}
}

func TestResolveProjectReadsFieldsAndOptionsByName(t *testing.T) {
	s := newStub(t, func(w http.ResponseWriter, r request) {
		jsonReply(w, `{"data":{"repositoryOwner":{"projectV2":{"id":"P1","fields":{"nodes":[`+
			`{"id":"F1","name":"Status","options":[{"id":"O1","name":"Todo"},{"id":"O2","name":"Done"}]},`+
			`{},`+
			`{"id":"F4","name":"Agenda"},`+
			`{"id":"F5"}]}}}}}`)
	})
	p, found, err := s.ResolveProject(context.Background(), "o", 7)
	if err != nil || !found {
		t.Fatalf("ResolveProject = %v, %v", found, err)
	}
	want := Project{ID: "P1", Fields: map[string]ProjectField{
		"Status": {ID: "F1", Options: map[string]string{"Todo": "O1", "Done": "O2"}},
		"Agenda": {ID: "F4", Options: map[string]string{}},
	}}
	if !reflect.DeepEqual(p, want) {
		t.Fatalf("project = %#v, want %#v", p, want)
	}
	g := gqlOf(t, s.seen()[0])
	if !strings.Contains(g.Query, "projectV2(number: $number)") || !reflect.DeepEqual(g.Variables, map[string]any{"owner": "o", "number": float64(7)}) {
		t.Fatalf("request = %#v", g)
	}
	if strings.Contains(s.seen()[0].Body, `"number":"7"`) {
		t.Fatal("number must be sent as a JSON number")
	}
}

func TestResolveProjectReportsMissingProject(t *testing.T) {
	for _, body := range []string{
		`{"data":{"repositoryOwner":null}}`,
		`{"data":{"repositoryOwner":{"projectV2":null}}}`,
	} {
		s := newStub(t, func(w http.ResponseWriter, r request) { jsonReply(w, body) })
		if _, found, err := s.ResolveProject(context.Background(), "o", 7); err != nil || found {
			t.Fatalf("%s: found = %v, err = %v", body, found, err)
		}
	}
}

func TestProjectItemOfMatchesTheProject(t *testing.T) {
	s := newStub(t, func(w http.ResponseWriter, r request) {
		switch gqlOf(t, r).Variables["contentId"] {
		case "I_two":
			jsonReply(w, `{"data":{"node":{"projectItems":{"nodes":[{"id":"PVTI_a","project":{"id":"P_other"}},{"id":"PVTI_b","project":{"id":"P1"}}]}}}}`)
		case "I_none":
			jsonReply(w, `{"data":{"node":{"projectItems":{"nodes":[{"id":"PVTI_a","project":{"id":"P_other"}}]}}}}`)
		default:
			jsonReply(w, `{"data":{"node":null}}`)
		}
	})
	ctx := context.Background()
	for content, want := range map[string]struct {
		id    string
		found bool
	}{"I_two": {"PVTI_b", true}, "I_none": {"", false}, "I_gone": {"", false}} {
		id, found, err := s.ProjectItemOf(ctx, content, "P1")
		if err != nil || id != want.id || found != want.found {
			t.Fatalf("ProjectItemOf(%s) = %q, %v, %v; want %q, %v", content, id, found, err, want.id, want.found)
		}
	}
	if q := gqlOf(t, s.seen()[0]).Query; !strings.Contains(q, "projectItems(first: 50)") {
		t.Fatalf("query = %q", q)
	}
}

func TestAddProjectItemKeepsTheGitHubMessage(t *testing.T) {
	calls := 0
	s := newStub(t, func(w http.ResponseWriter, r request) {
		calls++
		if calls == 1 {
			jsonReply(w, `{"data":{"addProjectV2ItemById":{"item":{"id":"PVTI_new"}}}}`)
			return
		}
		jsonReply(w, `{"data":{"addProjectV2ItemById":null},"errors":[{"type":"UNPROCESSABLE","path":["addProjectV2ItemById"],"message":"Content already exists in this project"}]}`)
	})
	ctx := context.Background()
	id, err := s.AddProjectItem(ctx, "P1", "I_1")
	if err != nil || id != "PVTI_new" {
		t.Fatalf("AddProjectItem = %q, %v", id, err)
	}
	g := gqlOf(t, s.seen()[0])
	if !strings.Contains(g.Query, "addProjectV2ItemById") || !reflect.DeepEqual(g.Variables, map[string]any{"projectId": "P1", "contentId": "I_1"}) {
		t.Fatalf("request = %#v", g)
	}
	if _, err := s.AddProjectItem(ctx, "P1", "I_1"); err == nil || !strings.Contains(err.Error(), "Content already exists in this project") {
		t.Fatalf("second AddProjectItem error = %v", err)
	}
}

func TestSetProjectOptionSendsTheOptionIDAsString(t *testing.T) {
	s := newStub(t, func(w http.ResponseWriter, r request) {
		jsonReply(w, `{"data":{"updateProjectV2ItemFieldValue":{"projectV2Item":{"id":"PVTI_1"}}}}`)
	})
	if err := s.SetProjectOption(context.Background(), "P1", "PVTI_1", "F1", "O3"); err != nil {
		t.Fatal(err)
	}
	g := gqlOf(t, s.seen()[0])
	want := map[string]any{"projectId": "P1", "itemId": "PVTI_1", "fieldId": "F1", "optionId": "O3"}
	if !strings.Contains(g.Query, "updateProjectV2ItemFieldValue") || !reflect.DeepEqual(g.Variables, want) {
		t.Fatalf("request = %#v", g)
	}
}

func TestParentIssuesAndAddSubIssue(t *testing.T) {
	s := newStub(t, func(w http.ResponseWriter, r request) {
		if strings.Contains(gqlOf(t, r).Query, "addSubIssue") {
			jsonReply(w, `{"data":{"addSubIssue":{"issue":{"id":"I_parent"}}}}`)
			return
		}
		jsonReply(w, `{"data":{"repository":{`+
			`"oldIssue":{"id":"I_old","parent":{"id":"I_parent","url":"https://github.com/o/code/issues/1"}},`+
			`"newIssue":{"id":"I_new","parent":null}}}}`)
	})
	ctx := context.Background()
	got, err := s.ParentIssues(ctx, "O", "Code", 3, 12)
	if err != nil {
		t.Fatal(err)
	}
	want := Parents{
		Old: ParentedIssue{ID: "I_old", Parent: &Parent{ID: "I_parent", URL: "https://github.com/o/code/issues/1"}},
		New: ParentedIssue{ID: "I_new"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parents = %#v, want %#v", got, want)
	}
	g := gqlOf(t, s.seen()[0])
	vars := map[string]any{"owner": "O", "name": "Code", "old": float64(3), "new": float64(12)}
	if !strings.Contains(g.Query, "oldIssue: issue(number: $old)") || !reflect.DeepEqual(g.Variables, vars) {
		t.Fatalf("request = %#v", g)
	}
	if err := s.AddSubIssue(ctx, "I_parent", "I_new"); err != nil {
		t.Fatal(err)
	}
	g = gqlOf(t, s.seen()[1])
	if !reflect.DeepEqual(g.Variables, map[string]any{"issueId": "I_parent", "subIssueId": "I_new"}) {
		t.Fatalf("addSubIssue variables = %#v", g.Variables)
	}
}

func TestParentIssuesRejectsMissingIssues(t *testing.T) {
	s := newStub(t, func(w http.ResponseWriter, r request) {
		jsonReply(w, `{"data":{"repository":{"oldIssue":{"id":"I_old","parent":null},"newIssue":null}}}`)
	})
	if _, err := s.ParentIssues(context.Background(), "o", "code", 3, 12); err == nil {
		t.Fatal("expected an error for a missing new issue")
	}
}

func TestGraphQLFailuresReadLikeThePlugin(t *testing.T) {
	cases := map[string]struct{ response, want string }{
		"messages joined":    {`{"errors":[{"message":"Resource not accessible","path":["addSubIssue"]},{"message":"rate limited"}]}`, "GraphQL: Resource not accessible; rate limited"},
		"errors beside data": {`{"data":{"addSubIssue":null},"errors":[{"message":"nope"}]}`, "GraphQL: nope"},
		"no data":            {`{}`, "GraphQL: no data"},
		"null data":          {`{"data":null}`, "GraphQL: no data"},
	}
	for name, c := range cases {
		s := newStub(t, func(w http.ResponseWriter, r request) { jsonReply(w, c.response) })
		err := s.AddSubIssue(context.Background(), "I_parent", "I_new")
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: error = %v, want %s", name, err, c.want)
		}
	}
}

func TestEncodeURIComponentKeepsWhatJavaScriptKeeps(t *testing.T) {
	got := EncodeURIComponent("{\"cwd\":\"/w/my dir/é\"} ()!*'~-_.&=+%#?")
	want := "%7B%22cwd%22%3A%22%2Fw%2Fmy%20dir%2F%C3%A9%22%7D%20()!*'~-_.%26%3D%2B%25%23%3F"
	if got != want {
		t.Fatalf("EncodeURIComponent = %s, want %s", got, want)
	}
}
