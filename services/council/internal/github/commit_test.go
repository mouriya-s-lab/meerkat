package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"
)

type gitStub struct {
	mu        sync.Mutex
	head      string
	parents   map[string]string
	n         int
	slowTrees time.Duration
	pushAhead int
}

func (g *gitStub) next(prefix string) string {
	g.n++
	return fmt.Sprintf("%s%d", prefix, g.n)
}

func (g *gitStub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	var in struct {
		SHA     string   `json:"sha"`
		Parents []string `json:"parents"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&in)
	}
	path := r.URL.Path
	switch {
	case r.Method == http.MethodGet && strings.Contains(path, "/git/ref/heads/"):
		g.mu.Lock()
		fmt.Fprintf(w, `{"object":{"sha":%q}}`, g.head)
		g.mu.Unlock()
	case r.Method == http.MethodGet && strings.Contains(path, "/git/commits/"):
		fmt.Fprint(w, `{"tree":{"sha":"tree0"}}`)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/git/blobs"):
		g.mu.Lock()
		fmt.Fprintf(w, `{"sha":%q}`, g.next("blob"))
		g.mu.Unlock()
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/git/trees"):
		time.Sleep(g.slowTrees)
		g.mu.Lock()
		fmt.Fprintf(w, `{"sha":%q}`, g.next("tree"))
		g.mu.Unlock()
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/git/commits"):
		g.mu.Lock()
		sha := g.next("commit")
		g.parents[sha] = in.Parents[0]
		g.mu.Unlock()
		fmt.Fprintf(w, `{"sha":%q}`, sha)
	case r.Method == http.MethodPatch && strings.Contains(path, "/git/refs/heads/"):
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.pushAhead > 0 {
			g.pushAhead--
			external := g.next("external")
			g.parents[external] = g.head
			g.head = external
		}
		if g.parents[in.SHA] != g.head {
			w.WriteHeader(http.StatusUnprocessableEntity)
			fmt.Fprint(w, `{"message":"Update is not a fast forward"}`)
			return
		}
		g.head = in.SHA
		fmt.Fprintf(w, `{"object":{"sha":%q}}`, in.SHA)
	default:
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"message":"Not Found"}`)
	}
}

func stubREST(t *testing.T, h http.Handler) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	rest, err := api.NewRESTClient(api.ClientOptions{
		AuthToken: "test",
		Host:      u.Hostname(),
		Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			r2 := r.Clone(r.Context())
			r2.URL.Scheme, r2.URL.Host = u.Scheme, u.Host
			r2.URL.Path = strings.TrimPrefix(r.URL.Path, "/api/v3")
			return http.DefaultTransport.RoundTrip(r2)
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	return &Client{rest: rest}
}

func TestConcurrentCommitFilesBothLand(t *testing.T) {
	g := &gitStub{head: "base", parents: map[string]string{}, slowTrees: 50 * time.Millisecond}
	c := stubREST(t, g)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range 2 {
		wg.Go(func() {
			_, errs[i] = c.CommitFiles(context.Background(), "o/agenda", "main", fmt.Sprintf("archive %d", i),
				map[string]string{fmt.Sprintf("decisions/D%d.md", i): "x"})
		})
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("archive %d: %v", i, err)
		}
	}
	depth := 0
	for sha := g.head; sha != "base"; sha = g.parents[sha] {
		depth++
	}
	if depth != 2 {
		t.Fatalf("branch is %d commits ahead of base, want both archives", depth)
	}
}

func TestCommitFilesRetriesARefRace(t *testing.T) {
	g := &gitStub{head: "base", parents: map[string]string{}, pushAhead: 1}
	c := stubREST(t, g)
	sha, err := c.CommitFiles(context.Background(), "o/agenda", "main", "archive", map[string]string{"decisions/D1.md": "x"})
	if err != nil {
		t.Fatalf("CommitFiles after another writer moved the branch: %v", err)
	}
	if g.head != sha || !strings.HasPrefix(g.parents[sha], "external") {
		t.Fatalf("head %s (parent %s), want the archive commit on top of the other writer's", g.head, g.parents[sha])
	}
}

func TestNewTalksToGitHubComWhateverGHHostSays(t *testing.T) {
	t.Setenv("GH_HOST", "ghe.example.com")
	hosts := make(chan string, 1)
	saved := http.DefaultTransport
	http.DefaultTransport = roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		hosts <- r.URL.Host
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
			Body: http.NoBody, Request: r}, nil
	})
	defer func() { http.DefaultTransport = saved }()
	c, err := New("token")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = c.DefaultBranch(context.Background(), "o/agenda")
	if host := <-hosts; host != "api.github.com" {
		t.Fatalf("request went to %s, want api.github.com", host)
	}
}
