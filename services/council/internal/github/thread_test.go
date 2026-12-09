package github

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
)

type threadStub struct {
	mu       sync.Mutex
	requests []string
}

func (s *threadStub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.requests = append(s.requests, r.URL.RequestURI())
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == "/repos/Org/Agenda/issues/7":
		fmt.Fprint(w, `{"title":"T","state":"open","body":null,"user":{"login":"alice"}}`)
	case r.URL.Path == "/repos/Org/Agenda/issues/8":
		fmt.Fprint(w, `{"title":"U","state":"closed","body":"b8","user":null}`)
	case r.URL.Path == "/repos/Org/Agenda/issues/7/comments" && r.URL.Query().Get("page") == "":
		w.Header().Set("Link", fmt.Sprintf(`<http://%s/repos/Org/Agenda/issues/7/comments?per_page=100&page=2>; rel="next"`, r.Host))
		fmt.Fprint(w, `[{"id":11,"body":"c1","created_at":"2026-11-07T12:00:01Z","user":{"login":"bob"}},`+
			`{"id":12,"body":null,"created_at":"2026-11-07T12:00:02Z","user":null}]`)
	case r.URL.Path == "/repos/Org/Agenda/issues/7/comments" && r.URL.Query().Get("page") == "2":
		fmt.Fprint(w, `[{"id":13,"body":"c3","created_at":"2026-11-07T12:00:03Z","user":{"login":"carol"}}]`)
	case r.URL.Path == "/repos/Org/Agenda/issues/8/comments":
		fmt.Fprint(w, `[]`)
	default:
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"message":"Not Found"}`)
	}
}

func TestReadThreadCarriesHeadAndEveryCommentPage(t *testing.T) {
	stub := &threadStub{}
	c := stubREST(t, stub)
	got, err := c.ReadThread(context.Background(), "Org/Agenda", 7)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "T" || got.State != "open" || got.Body != nil || got.Author == nil || *got.Author != "alice" {
		t.Fatalf("head = %+v", got)
	}
	if len(got.Comments) != 3 {
		t.Fatalf("comments = %+v, want the three comments of both pages", got.Comments)
	}
	want := []ThreadComment{
		{ID: 11, Author: new("bob"), CreatedAt: "2026-11-07T12:00:01Z", Body: new("c1")},
		{ID: 12, Author: nil, CreatedAt: "2026-11-07T12:00:02Z", Body: nil},
		{ID: 13, Author: new("carol"), CreatedAt: "2026-11-07T12:00:03Z", Body: new("c3")},
	}
	for i, w := range want {
		g := got.Comments[i]
		if g.ID != w.ID || g.CreatedAt != w.CreatedAt || !samePtr(g.Author, w.Author) || !samePtr(g.Body, w.Body) {
			t.Fatalf("comment %d = %+v, want %+v", i, g, w)
		}
	}
	if len(stub.requests) != 3 || stub.requests[0] != "/repos/Org/Agenda/issues/7" ||
		stub.requests[1] != "/repos/Org/Agenda/issues/7/comments?per_page=100" ||
		!strings.HasPrefix(stub.requests[2], "/repos/Org/Agenda/issues/7/comments?") || !strings.Contains(stub.requests[2], "page=2") {
		t.Fatalf("requests = %q", stub.requests)
	}
}

func samePtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func TestReadThreadKeepsANullAuthorAndAnEmptyCommentList(t *testing.T) {
	c := stubREST(t, &threadStub{})
	got, err := c.ReadThread(context.Background(), "Org/Agenda", 8)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "closed" || got.Author != nil || got.Body == nil || *got.Body != "b8" || len(got.Comments) != 0 {
		t.Fatalf("thread = %+v", got)
	}
}

func TestReadThreadNamesTheMissingIssue(t *testing.T) {
	c := stubREST(t, &threadStub{})
	_, err := c.ReadThread(context.Background(), "Org/Agenda", 99)
	if err == nil || !strings.Contains(err.Error(), "issue Org/Agenda#99") || !strings.Contains(err.Error(), "404") {
		t.Fatalf("err = %v, want the 404 of issue Org/Agenda#99", err)
	}
}
