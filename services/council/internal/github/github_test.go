package github

// Paginated streaming: EachComment visits every comment across pages oldest
// first and releases each page before fetching the next. The stub serves two
// pages; the Link header chains them exactly like GitHub's rel="next".

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"

	"github.com/mouriya-s-lab/meerkat/services/council/internal/markers"
)

func stubComments(t *testing.T, bodies []string) (*Client, func()) {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.RawQuery, "page=2") {
			fmt.Fprintf(w, `[{"body":%q,"created_at":"2026-11-07T12:00:03Z"}]`, bodies[2])
			return
		}
		w.Header().Set("Link", fmt.Sprintf(`<%s/repos/o/agenda/issues/1/comments?per_page=100&page=2>; rel="next"`, srv.URL))
		fmt.Fprintf(w, `[{"body":%q,"created_at":"2026-11-07T12:00:01Z"},{"body":%q,"created_at":"2026-11-07T12:00:02Z"}]`, bodies[0], bodies[1])
	}))
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	rest, err := api.NewRESTClient(api.ClientOptions{
		AuthToken: "test",
		Host:      u.Hostname(),
		Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			// Rewrite the request at the stub server regardless of the
			// api.<host> prefix go-gh builds for non-localhost hosts.
			r2 := r.Clone(r.Context())
			r2.URL.Scheme = u.Scheme
			r2.URL.Host = u.Host
			r2.URL.Path = strings.TrimPrefix(r.URL.Path, "/api/v3")
			if r2.URL.Path == "" {
				r2.URL.Path = "/"
			}
			return http.DefaultTransport.RoundTrip(r2)
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	return &Client{rest: rest}, srv.Close
}

func stubGraphQL(t *testing.T, respond func(query string) string) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Query string `json:"query"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode GraphQL request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, respond(req.Query))
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      u.Hostname(),
		Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			r2 := r.Clone(r.Context())
			r2.URL.Scheme, r2.URL.Host = u.Scheme, u.Host
			return http.DefaultTransport.RoundTrip(r2)
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	return &Client{gql: gql}
}

func TestProjectItemsCarryTheCommentCountAndLastComment(t *testing.T) {
	c := stubGraphQL(t, func(query string) string {
		comments := ""
		if strings.Contains(query, "comments(last:1){totalCount nodes{id}}") {
			comments = `,"comments":{"totalCount":3,"nodes":[{"id":"IC_3"}]}`
		}
		return `{"data":{"node":{"items":{"nodes":[{"id":"PVTI_1","content":{"number":7,"closed":false,` +
			`"updatedAt":"2026-11-07T12:00:00Z","repository":{"nameWithOwner":"o/agenda"}` + comments + `},` +
			`"fieldValues":{"nodes":[]}}],"pageInfo":{"hasNextPage":false,"endCursor":""}}}}}`
	})
	items, err := c.ProjectItems(context.Background(), "P")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Comments != 3 || items[0].LastComment != "IC_3" {
		t.Fatalf("items = %+v, want the issue's comment count 3 and last comment IC_3", items)
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestEachCommentStreamsPages(t *testing.T) {
	bodies := []string{"first", "second <!-- meerkat:superseded {\"v\":1,\"by\":\"o/agenda#9\"} -->", "third"}
	c, close := stubComments(t, bodies)
	defer close()
	var got []string
	var ats []time.Time
	if err := c.EachComment(context.Background(), "o/agenda", 1, func(body string, at time.Time) error {
		got = append(got, body)
		ats = append(ats, at)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0] != bodies[0] || got[1] != bodies[1] || got[2] != bodies[2] {
		t.Fatalf("got %q, want %q", got, bodies)
	}
	for i := 1; i < len(ats); i++ {
		if !ats[i].After(ats[i-1]) {
			t.Fatalf("not oldest-first: %v", ats)
		}
	}
}

func TestCommentMarkersSkipsNonMarkers(t *testing.T) {
	bodies := []string{
		"plain discussion",
		"with marker\n\n<!-- meerkat:superseded {\"v\":1,\"by\":\"o/agenda#9\"} -->",
		"<!-- meerkat:ask {\"v\":1} -->", // malformed for the council: skipped
	}
	c, close := stubComments(t, bodies)
	defer close()
	count := 0
	if err := c.CommentMarkers(context.Background(), "o/agenda", 1, func(m markers.Marker) error {
		count++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("markers = %d, want 1", count)
	}
}
