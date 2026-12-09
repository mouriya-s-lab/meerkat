package mcptools

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/cli/go-gh/v2/pkg/api"

	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/github"
)

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func decodeStrict(t *testing.T, data []byte, v any) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		t.Fatal(err)
	}
}

func readJSON(t *testing.T, name string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(readTestdata(t, name), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func mergePatch(target, patch any) any {
	changes, ok := patch.(map[string]any)
	if !ok {
		return patch
	}
	out := map[string]any{}
	if t, ok := target.(map[string]any); ok {
		for k, v := range t {
			out[k] = v
		}
	}
	for k, v := range changes {
		if v == nil {
			delete(out, k)
		} else {
			out[k] = mergePatch(out[k], v)
		}
	}
	return out
}

func loadSessionFixture(t *testing.T, ref json.RawMessage) any {
	t.Helper()
	var file string
	if json.Unmarshal(ref, &file) == nil {
		return readJSON(t, file)
	}
	var patched struct {
		From  string `json:"from"`
		Patch any    `json:"patch"`
	}
	decodeStrict(t, ref, &patched)
	return mergePatch(readJSON(t, patched.From), patched.Patch)
}

func sessionOf(fixture any) (Session, error) {
	b, err := json.Marshal(fixture)
	if err != nil {
		return Session{}, err
	}
	var s Session
	return s, json.Unmarshal(b, &s)
}

type cannedREST struct {
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Status int             `json:"status"`
	Body   json.RawMessage `json:"body"`
}

type cannedGraphQL struct {
	Match     string          `json:"match"`
	Variables map[string]any  `json:"variables"`
	Data      json.RawMessage `json:"data"`
	Errors    json.RawMessage `json:"errors"`
}

type conformanceScenario struct {
	Name    string          `json:"name"`
	Session json.RawMessage `json:"session"`
	Tool    string          `json:"tool"`
	Params  json.RawMessage `json:"params"`
	GitHub  struct {
		REST    []cannedREST    `json:"rest"`
		GraphQL []cannedGraphQL `json:"graphql"`
	} `json:"github"`
	Expect struct {
		Text  *string `json:"text"`
		Error *string `json:"error"`
	} `json:"expect"`
	Writes []any `json:"writes"`
}

type scenarioServer struct {
	t  *testing.T
	sc *conformanceScenario

	mu       sync.Mutex
	restUses map[int]int
	gqlUses  map[int]int
	writes   []any
	unserved []string
}

func pick(indices []int, uses map[int]int) int {
	for _, i := range indices {
		if uses[i] == 0 {
			uses[i]++
			return i
		}
	}
	last := indices[len(indices)-1]
	uses[last]++
	return last
}

func splitEndpoint(endpoint string) (string, []string) {
	path, query, _ := strings.Cut(endpoint, "?")
	values, _ := url.ParseQuery(query)
	var params []string
	for k, vs := range values {
		for _, v := range vs {
			params = append(params, k+"="+v)
		}
	}
	slices.Sort(params)
	return path, params
}

func sameEndpoint(a, b string) bool {
	pa, qa := splitEndpoint(a)
	pb, qb := splitEndpoint(b)
	return pa == pb && slices.Equal(qa, qb)
}

func variablesMatch(want, got map[string]any) bool {
	for k, v := range want {
		if !reflect.DeepEqual(got[k], v) {
			return false
		}
	}
	return true
}

func (s *scenarioServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		s.t.Error(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/graphql" {
		s.serveGraphQL(w, body)
		return
	}
	s.serveREST(w, r, body)
}

func (s *scenarioServer) serveREST(w http.ResponseWriter, r *http.Request, body []byte) {
	endpoint := strings.TrimPrefix(r.URL.Path, "/")
	if r.URL.RawQuery != "" {
		endpoint += "?" + r.URL.RawQuery
	}
	if r.Method != http.MethodGet {
		var decoded any
		if len(body) > 0 {
			if err := json.Unmarshal(body, &decoded); err != nil {
				s.t.Errorf("request body of %s %s is not JSON: %v", r.Method, endpoint, err)
			}
		}
		s.writes = append(s.writes, map[string]any{"method": r.Method, "path": endpoint, "body": decoded})
	}
	var matching []int
	for i, e := range s.sc.GitHub.REST {
		if e.Method == r.Method && sameEndpoint(e.Path, endpoint) {
			matching = append(matching, i)
		}
	}
	if len(matching) == 0 {
		s.unserved = append(s.unserved, "no canned "+r.Method+" "+endpoint)
		w.WriteHeader(http.StatusInternalServerError)
		io.WriteString(w, `{"message":"no canned entry"}`)
		return
	}
	entry := s.sc.GitHub.REST[pick(matching, s.restUses)]
	w.WriteHeader(entry.Status)
	w.Write(entry.Body)
}

func (s *scenarioServer) serveGraphQL(w http.ResponseWriter, body []byte) {
	var req struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		s.t.Errorf("GraphQL request is not JSON: %v", err)
	}
	var matching []int
	for i, e := range s.sc.GitHub.GraphQL {
		if strings.Contains(req.Query, e.Match) && variablesMatch(e.Variables, req.Variables) {
			matching = append(matching, i)
		}
	}
	if len(matching) == 0 {
		vars, _ := json.Marshal(req.Variables)
		s.unserved = append(s.unserved, "no canned graphql for "+strings.TrimSpace(req.Query)[:min(60, len(strings.TrimSpace(req.Query)))]+" "+string(vars))
		io.WriteString(w, `{"errors":[{"message":"no canned entry"}]}`)
		return
	}
	entry := s.sc.GitHub.GraphQL[pick(matching, s.gqlUses)]
	if strings.HasPrefix(strings.TrimLeft(req.Query, " \t\r\n"), "mutation") {
		s.writes = append(s.writes, map[string]any{"graphql": entry.Match, "variables": req.Variables})
	}
	response := map[string]json.RawMessage{}
	if len(entry.Data) > 0 {
		response["data"] = entry.Data
	}
	if len(entry.Errors) > 0 {
		response["errors"] = entry.Errors
	}
	if err := json.NewEncoder(w).Encode(response); err != nil {
		s.t.Error(err)
	}
}

func (s *scenarioServer) unused() []string {
	var out []string
	for i, e := range s.sc.GitHub.REST {
		if s.restUses[i] == 0 {
			out = append(out, "rest "+e.Method+" "+e.Path)
		}
	}
	for i, e := range s.sc.GitHub.GraphQL {
		if s.gqlUses[i] == 0 {
			vars, _ := json.Marshal(e.Variables)
			out = append(out, "graphql "+e.Match+" "+string(vars))
		}
	}
	return out
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func clientBehind(t *testing.T, handler http.Handler) *github.Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	c, err := github.NewWithOptions(api.ClientOptions{
		Host:      "github.com",
		AuthToken: "test",
		Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			r2 := r.Clone(r.Context())
			r2.URL.Scheme, r2.URL.Host = u.Scheme, u.Host
			return http.DefaultTransport.RoundTrip(r2)
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func normalize(t *testing.T, v any) any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestConformanceToolListMatchesTheGoldenFile(t *testing.T) {
	golden := string(readTestdata(t, "tools.golden.json"))
	for _, file := range []string{"base", "proxy", "query"} {
		s, err := sessionOf(readJSON(t, "sessions/"+file+".json"))
		if err != nil {
			t.Fatal(err)
		}
		if got := encodeTools(t, New(s, Deps{}).Tools); got != golden {
			t.Errorf("%s session: tool list differs from tools.golden.json:\n%s", file, got)
		}
	}
}

func TestConformanceScenarios(t *testing.T) {
	var scenarios []conformanceScenario
	decodeStrict(t, readTestdata(t, "scenarios.json"), &scenarios)
	if len(scenarios) == 0 {
		t.Fatal("scenarios.json holds no scenario")
	}
	seen := map[string]bool{}
	for _, sc := range scenarios {
		if seen[sc.Name] {
			t.Fatalf("scenario %s is listed twice", sc.Name)
		}
		seen[sc.Name] = true
		if (sc.Expect.Text == nil) == (sc.Expect.Error == nil) {
			t.Fatalf("scenario %s: expect must hold exactly one of text and error", sc.Name)
		}
	}
	for i := range scenarios {
		sc := &scenarios[i]
		t.Run(sc.Name, func(t *testing.T) {
			session, err := sessionOf(loadSessionFixture(t, sc.Session))
			if err != nil {
				t.Fatalf("session fixture is not representable: %v", err)
			}
			srv := &scenarioServer{t: t, sc: sc, restUses: map[int]int{}, gqlUses: map[int]int{}}
			ts := New(session, Deps{GitHub: clientBehind(t, srv)})
			got, callErr := ts.Handle(context.Background(), sc.Tool, sc.Params)

			srv.mu.Lock()
			defer srv.mu.Unlock()
			if len(srv.unserved) > 0 {
				t.Errorf("requests without a canned entry: %q", srv.unserved)
			}
			switch {
			case sc.Expect.Error != nil:
				if callErr == nil || callErr.Error() != *sc.Expect.Error {
					t.Errorf("error = %v (result %q), want error %q", callErr, got, *sc.Expect.Error)
				}
			case callErr != nil:
				t.Errorf("error = %v, want text %q", callErr, *sc.Expect.Text)
			case got != *sc.Expect.Text:
				t.Errorf("text =\n%s\nwant\n%s", got, *sc.Expect.Text)
			}
			wantWrites := normalize(t, sc.Writes)
			gotWrites := normalize(t, srv.writes)
			if len(sc.Writes) == 0 && len(srv.writes) == 0 {
				gotWrites, wantWrites = nil, nil
			}
			if !reflect.DeepEqual(gotWrites, wantWrites) {
				gb, _ := json.MarshalIndent(gotWrites, "", " ")
				wb, _ := json.MarshalIndent(wantWrites, "", " ")
				t.Errorf("writes =\n%s\nwant\n%s", gb, wb)
			}
			if unused := srv.unused(); len(unused) > 0 {
				t.Errorf("canned entries never used: %q", unused)
			}
		})
	}
}
