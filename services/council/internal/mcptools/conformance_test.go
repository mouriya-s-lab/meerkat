package mcptools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/mouriya-s-lab/meerkat/services/council/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/github"
	"github.com/mouriya-s-lab/meerkat/services/council/internal/markers"
)

func readTestdata(t *testing.T, rel string, v any) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatalf("%s: %v", rel, err)
	}
}

func contextFromTestdata(t *testing.T, rel string, kind config.SessionKind) Context {
	t.Helper()
	var c Context
	readTestdata(t, rel, &c)
	c.Kind = kind
	return c
}

var allKinds = []config.SessionKind{config.KindDraft, config.KindVote, config.KindRevise, config.KindArbitrate}

func completionToolOf(kind config.SessionKind) string {
	switch kind {
	case config.KindDraft, config.KindRevise:
		return "meerkat_draft"
	case config.KindVote:
		return "meerkat_vote"
	case config.KindArbitrate:
		return "meerkat_ruling"
	}
	return ""
}

type goldenEntry struct {
	Name    string             `json:"name"`
	Kind    config.SessionKind `json:"kind"`
	Context string             `json:"context"`
	Golden  string             `json:"golden"`
}

func TestConformanceToolListGoldens(t *testing.T) {
	var manifest []goldenEntry
	readTestdata(t, "golden.json", &manifest)
	kinds := map[config.SessionKind]bool{}
	names := map[string]bool{}
	files := map[string]bool{}
	for _, e := range manifest {
		kinds[e.Kind] = true
		names[e.Name] = true
		files[e.Golden] = true
	}
	if len(kinds) != len(allKinds) || len(names) != len(manifest) || len(files) != len(manifest) {
		t.Fatalf("manifest must cover every kind with unique names and golden files: %d entries, %d kinds, %d names, %d files",
			len(manifest), len(kinds), len(names), len(files))
	}
	for _, e := range manifest {
		t.Run(e.Name, func(t *testing.T) {
			ts := newToolset(t, contextFromTestdata(t, e.Context, e.Kind), Deps{QAURL: "http://qa.invalid"})
			var got bytes.Buffer
			enc := json.NewEncoder(&got)
			enc.SetEscapeHTML(false)
			enc.SetIndent("", "  ")
			if err := enc.Encode(ts.Tools); err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(filepath.Join("testdata", filepath.FromSlash(e.Golden)))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got.Bytes(), want) {
				t.Fatalf("tool list differs from %s\ngot:\n%s\nwant:\n%s", e.Golden, got.Bytes(), want)
			}
		})
	}
}

type restUser struct {
	Login string `json:"login"`
}

type restThread struct {
	Issue struct {
		Number int       `json:"number"`
		Title  string    `json:"title"`
		State  string    `json:"state"`
		Body   *string   `json:"body"`
		User   *restUser `json:"user"`
	} `json:"issue"`
	Comments []struct {
		ID        int64     `json:"id"`
		Body      *string   `json:"body"`
		CreatedAt string    `json:"created_at"`
		User      *restUser `json:"user"`
	} `json:"comments"`
}

func (u *restUser) login() *string {
	if u == nil {
		return nil
	}
	return &u.Login
}

type restReader struct {
	thread *restThread
	mu     sync.Mutex
	reads  []string
}

func (r *restReader) ReadThread(_ context.Context, repo string, number int) (github.Thread, error) {
	r.mu.Lock()
	r.reads = append(r.reads, repo+"#"+strconv.Itoa(number))
	r.mu.Unlock()
	if r.thread == nil || r.thread.Issue.Number != number {
		return github.Thread{}, fmt.Errorf("no issue %s#%d in the fixture", repo, number)
	}
	is := r.thread.Issue
	t := github.Thread{Title: is.Title, State: is.State, Author: is.User.login(), Body: is.Body}
	for _, c := range r.thread.Comments {
		t.Comments = append(t.Comments, github.ThreadComment{ID: c.ID, Author: c.User.login(), CreatedAt: c.CreatedAt, Body: c.Body})
	}
	return t, nil
}

type caseExpect struct {
	OK    *string `json:"ok"`
	Error *string `json:"error"`
}

type qaFixture struct {
	Request json.RawMessage `json:"request"`
	Status  int             `json:"status"`
	Body    string          `json:"body"`
}

type toolCase struct {
	Name    string             `json:"name"`
	Kind    config.SessionKind `json:"kind"`
	Context string             `json:"context"`
	Tool    string             `json:"tool"`
	Params  json.RawMessage    `json:"params"`
	Expect  caseExpect         `json:"expect"`
	QA      *qaFixture         `json:"qa"`
	Issue   *restThread        `json:"issue"`
}

type recordedRequest struct {
	method, path, ctype string
	body                []byte
}

func TestConformanceToolCases(t *testing.T) {
	var cases []toolCase
	readTestdata(t, "cases.json", &cases)
	names := map[string]bool{}
	accepted := map[string]bool{}
	refused := map[string]bool{}
	for _, c := range cases {
		names[c.Name] = true
		if (c.Expect.OK == nil) == (c.Expect.Error == nil) {
			t.Fatalf("%s: expect must hold exactly one of ok and error", c.Name)
		}
		if c.Expect.OK != nil {
			accepted[string(c.Kind)+"/"+c.Tool] = true
		} else {
			refused[string(c.Kind)+"/"+c.Tool] = true
		}
	}
	if len(names) != len(cases) {
		t.Fatalf("case names are not unique: %d cases, %d names", len(cases), len(names))
	}
	for _, kind := range allKinds {
		key := string(kind) + "/" + completionToolOf(kind)
		if !accepted[key] || !refused[key] {
			t.Errorf("%s needs an accepted and a refused case", key)
		}
	}
	for _, tool := range []string{"meerkat_read_issue", "meerkat_lookup_repo"} {
		var ok, refusedOne bool
		for _, c := range cases {
			if c.Tool == tool {
				ok = ok || c.Expect.OK != nil
				refusedOne = refusedOne || c.Expect.Error != nil
			}
		}
		if !ok || !refusedOne {
			t.Errorf("%s needs an accepted and a refused case", tool)
		}
	}

	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			var mu sync.Mutex
			var requests []recordedRequest
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				mu.Lock()
				requests = append(requests, recordedRequest{r.Method, r.URL.Path, r.Header.Get("Content-Type"), body})
				mu.Unlock()
				if c.QA == nil {
					w.WriteHeader(http.StatusTeapot)
					return
				}
				w.WriteHeader(c.QA.Status)
				io.WriteString(w, c.QA.Body)
			}))
			defer srv.Close()
			reader := &restReader{thread: c.Issue}
			ts := newToolset(t, contextFromTestdata(t, c.Context, c.Kind), Deps{Issues: reader, QAURL: srv.URL + "/", HTTP: srv.Client()})

			got, err := ts.Handle(context.Background(), c.Tool, c.Params)
			switch {
			case c.Expect.OK != nil:
				if err != nil || got != *c.Expect.OK {
					t.Fatalf("got %q, %v; want ok %q", got, err, *c.Expect.OK)
				}
			default:
				if err == nil || err.Error() != *c.Expect.Error {
					t.Fatalf("got %q, %v; want error %q", got, err, *c.Expect.Error)
				}
			}

			mu.Lock()
			defer mu.Unlock()
			if c.QA == nil {
				if len(requests) != 0 {
					t.Fatalf("qa called without a fixture: %+v", requests)
				}
			} else {
				assertLookupRequest(t, requests, c.QA.Request)
			}
			switch {
			case c.Issue == nil:
				if len(reader.reads) != 0 {
					t.Fatalf("issue read without a fixture: %v", reader.reads)
				}
			case c.Expect.OK != nil:
				var ctx Context
				readTestdata(t, c.Context, &ctx)
				want := ctx.AgendaRepo + "#" + strconv.Itoa(c.Issue.Issue.Number)
				if !slices.Equal(reader.reads, []string{want}) {
					t.Fatalf("issue reads = %v, want [%s]", reader.reads, want)
				}
			default:
				if len(reader.reads) != 0 {
					t.Fatalf("a refused call read the issue: %v", reader.reads)
				}
			}
		})
	}
}

func assertLookupRequest(t *testing.T, requests []recordedRequest, fixture json.RawMessage) {
	t.Helper()
	if len(requests) != 1 {
		t.Fatalf("qa requests = %d, want 1", len(requests))
	}
	r := requests[0]
	if r.method != http.MethodPost || r.path != "/v1/lookups" || r.ctype != "application/json" {
		t.Fatalf("request = %s %s %s", r.method, r.path, r.ctype)
	}
	var want bytes.Buffer
	if err := json.Compact(&want, fixture); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(r.body, want.Bytes()) {
		t.Fatalf("request body = %s, want %s", r.body, want.Bytes())
	}
	dec := json.NewDecoder(bytes.NewReader(r.body))
	if _, err := dec.Token(); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, k.(string))
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			t.Fatal(err)
		}
	}
	validWithoutAgent := slices.Equal(keys, []string{"seat", "model", "repo", "question", "agenda"})
	validWithAgent := slices.Equal(keys, []string{"seat", "model", "repo", "question", "agenda", "agent"})
	if !validWithoutAgent && !validWithAgent {
		t.Fatalf("request keys = %v", keys)
	}
}

func TestConformanceDeliverValidation(t *testing.T) {
	var data struct {
		EmptyDeliverFields []struct {
			Name   string   `json:"name"`
			Repo   string   `json:"repo"`
			Title  string   `json:"title"`
			Body   string   `json:"body"`
			Expect []string `json:"expect"`
		} `json:"emptyDeliverFields"`
		CheckDeliver []struct {
			Name    string           `json:"name"`
			Repos   []string         `json:"repos"`
			ID      string           `json:"id"`
			Deliver *markers.Deliver `json:"deliver"`
			Expect  struct {
				OK    bool   `json:"ok"`
				Error string `json:"error"`
			} `json:"expect"`
		} `json:"checkDeliver"`
		IsCodeRepo []struct {
			Name   string   `json:"name"`
			Repos  []string `json:"repos"`
			Repo   string   `json:"repo"`
			Expect bool     `json:"expect"`
		} `json:"isCodeRepo"`
	}
	readTestdata(t, "deliver.json", &data)
	if len(data.EmptyDeliverFields) == 0 || len(data.CheckDeliver) == 0 || len(data.IsCodeRepo) == 0 {
		t.Fatal("deliver.json lacks cases")
	}
	for _, c := range data.EmptyDeliverFields {
		t.Run("emptyDeliverFields: "+c.Name, func(t *testing.T) {
			if got := emptyDeliverFields(c.Repo, c.Title, c.Body); !slices.Equal(got, c.Expect) {
				t.Fatalf("got %v, want %v", got, c.Expect)
			}
		})
	}
	for _, c := range data.CheckDeliver {
		t.Run("checkDeliver: "+c.Name, func(t *testing.T) {
			err := checkDeliver(c.Repos, c.ID, c.Deliver)
			switch {
			case c.Expect.OK && err != nil:
				t.Fatalf("err = %v, want none", err)
			case !c.Expect.OK && (err == nil || err.Error() != c.Expect.Error):
				t.Fatalf("err = %v, want %q", err, c.Expect.Error)
			}
		})
	}
	for _, c := range data.IsCodeRepo {
		t.Run("isCodeRepo: "+c.Name, func(t *testing.T) {
			if got := isCodeRepo(c.Repos, c.Repo); got != c.Expect {
				t.Fatalf("got %v, want %v", got, c.Expect)
			}
		})
	}
}
