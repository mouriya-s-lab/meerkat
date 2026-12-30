package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mouriya-s-lab/meerkat/packages/omprpc/fakeomp"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/checkout"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/checkout/origintest"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config/configtest"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/github"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/lookups"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/prewarms"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/questions"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/sessions"
)

func TestMain(m *testing.M) {
	if os.Getenv("FAKE_OMP_PLAN") != "" {
		os.Exit(fakeomp.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

func TestHealthReportsQAComponent(t *testing.T) {
	h := New(nil, nil, nil, nil, nil, time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC), Auth{}).Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	var got struct {
		Component string `json:"component"`
		Version   string `json:"version"`
		StartedAt string `json:"startedAt"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Component != "qa" || got.Version == "" || got.StartedAt == "" {
		t.Fatalf("health = %+v", got)
	}
}

func TestRemovedLegacyRoutesReturnNotFound(t *testing.T) {
	h := twoAgentHandler(t)
	cases := []struct {
		method string
		seg    string
		body   string
	}{
		{http.MethodGet, "bases", ""},
		{http.MethodPost, "bases/p1/rewarm", ""},
		{http.MethodPost, "proxy-reads", `{"seat":"s","model":"m1","repo":"o/code","question":"q","agenda":"o/a#1"}`},
		{http.MethodPost, "asks", `{"issue":"o/code#1","comment":5,"question":"Q?","tier":"simple"}`},
	}
	for _, c := range cases {
		t.Run(c.method+" "+c.seg, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(c.method, "/v1/"+c.seg, strings.NewReader(c.body)))
			if rec.Code != http.StatusNotFound {
				t.Fatalf("legacy route %s /v1/%s returned %d %s, want 404", c.method, c.seg, rec.Code, rec.Body)
			}
		})
	}
}

func TestOversizedRequestBodiesAreRefused(t *testing.T) {
	h := New(nil, nil, nil, nil, nil, time.Now(), Auth{}).Handler()
	huge := `{"seat":"s","model":"m","repo":"o/r","agenda":"o/a#1","issue":"o/r#1","comment":1,"tier":"simple","question":"` +
		strings.Repeat("x", 2<<20) + `"}`
	for _, path := range []string{"/v1/lookups", "/v1/questions"} {
		t.Run(path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			func() {
				defer func() {
					if p := recover(); p != nil {
						t.Fatalf("a 2 MiB body reached the handler: %v", p)
					}
				}()
				h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(huge)))
			}()
			if rec.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("status = %d %s, want 413", rec.Code, rec.Body)
			}
		})
	}
}

func twoAgentHandler(t *testing.T) http.Handler {
	t.Helper()
	dir := t.TempDir()
	tiers := config.Tiers{Simple: "m1", Complex: "m1"}
	cfg := &config.Config{
		Runtime: config.Runtime{SessionsDir: dir, MaxConcurrentLookups: 1, MaxConcurrentQuestions: 1},
		Agents: []config.Agent{
			{ID: "product-opus", Prompt: "/p", Tools: []string{"read"}},
			{ID: "product-gpt", Prompt: "/p", Tools: []string{"read"}},
		},
		Prewarms: []config.Prewarm{
			{ID: config.PrewarmID("product-opus", "o/code", "m1"), Agent: "product-opus", Repo: "o/code", Model: "m1"},
			{ID: config.PrewarmID("product-gpt", "o/code", "m1"), Agent: "product-gpt", Repo: "o/code", Model: "m1"},
		},
		Routes: []config.Route{
			{Repo: "o/code", Agent: "product-opus", Tiers: tiers},
			{Repo: "o/code", Agent: "product-gpt", Tiers: tiers},
		},
		Goals: config.Goals{
			Prewarm:  config.Goal{CompletionTools: []string{"meerkat_prewarm_ready"}},
			Question: config.Goal{CompletionTools: []string{"meerkat_reply"}},
		},
		Repos: config.Repos{Code: []config.CodeRepo{{Repo: "o/code", Cwd: "/w"}}},
	}
	reg := sessions.NewRegistry(cfg.LaunchLink, sessions.Runners{OMP: sessions.OMPRunner(cfg.Runtime.OMP)})
	ctx := context.Background()
	pm := prewarms.New(ctx, cfg, reg, checkout.New(filepath.Join(dir, "checkouts")))
	qr, err := questions.New(ctx, cfg, reg, pm, nil)
	if err != nil {
		t.Fatal(err)
	}
	return New(cfg, reg, pm, lookups.New(cfg, reg, pm), qr, time.Now(), Auth{}).Handler()
}

func TestAgentFieldSelectsTheAgentOfARequest(t *testing.T) {
	h := twoAgentHandler(t)
	lookupBody := func(extra string) string {
		return `{"seat":"s","model":"m1","repo":"o/code","question":"q","agenda":"o/a#1"` + extra + `}`
	}
	questionBody := func(extra string) string {
		return `{"issue":"o/code#1","comment":5,"question":"Q?","tier":"simple"` + extra + `}`
	}
	notReady := func(agent string) string {
		return "prewarm " + config.PrewarmID(agent, "o/code", "m1") + " is not ready"
	}
	cases := []struct {
		name    string
		path    string
		body    string
		status  int
		code    string
		message string
	}{
		{"lookup naming the second agent", "/v1/lookups", lookupBody(`,"agent":"product-gpt"`), http.StatusConflict, "prewarm_not_ready", notReady("product-gpt")},
		{"lookup naming no agent", "/v1/lookups", lookupBody(""), http.StatusConflict, "prewarm_not_ready", notReady("product-opus")},
		{"lookup with an empty agent", "/v1/lookups", lookupBody(`,"agent":""`), http.StatusConflict, "prewarm_not_ready", notReady("product-opus")},
		{"lookup naming an agent that does not route the repo", "/v1/lookups", lookupBody(`,"agent":"ghost"`), http.StatusNotFound, "no_agent", "routing.yaml does not route o/code to agent ghost"},
		{"lookup with an unknown field", "/v1/lookups", lookupBody(`,"agent":"product-gpt","colour":"red"`), http.StatusConflict, "prewarm_not_ready", notReady("product-gpt")},
		{"lookup with a non-string agent", "/v1/lookups", lookupBody(`,"agent":7`), http.StatusBadRequest, "invalid_request", ""},
		{"question naming the second agent", "/v1/questions", questionBody(`,"agent":"product-gpt"`), http.StatusConflict, "prewarm_not_ready", notReady("product-gpt")},
		{"question naming no agent", "/v1/questions", questionBody(""), http.StatusConflict, "prewarm_not_ready", notReady("product-opus")},
		{"question naming an agent that does not route the repo", "/v1/questions", questionBody(`,"agent":"ghost"`), http.StatusNotFound, "unknown_repo", "routing.yaml does not route o/code to agent ghost"},
		{"question with an unknown field", "/v1/questions", questionBody(`,"agent":"product-gpt","colour":"red"`), http.StatusConflict, "prewarm_not_ready", notReady("product-gpt")},
		{"question with a non-string agent", "/v1/questions", questionBody(`,"agent":["product-gpt"]`), http.StatusBadRequest, "invalid_request", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, c.path, strings.NewReader(c.body)))
			var got struct {
				Error   string `json:"error"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("body %q: %v", rec.Body, err)
			}
			if rec.Code != c.status || got.Error != c.code || (c.message != "" && got.Message != c.message) {
				t.Fatalf("status %d error %q message %q; want %d %q %q", rec.Code, got.Error, got.Message, c.status, c.code, c.message)
			}
		})
	}
}

type stubIssueReader struct{}

func (stubIssueReader) Issue(context.Context, string, int) (github.Issue, error) {
	return github.Issue{Number: 1, Title: "T", Body: "B"}, nil
}
func (stubIssueReader) OpenIssues(context.Context, string) ([]github.Issue, error) { return nil, nil }
func (stubIssueReader) Comments(context.Context, string, int) ([]github.Comment, error) {
	return nil, nil
}

func TestLookupQuestionAndRewarmSuccessAndFailureVariants(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_OMP_PLAN", "complete")
	cfg := configtest.Example(t, exe)
	prewarm := cfg.Prewarms[0]
	gitBase := origintest.Redirect(t)
	origintest.New(t, gitBase, prewarm.Repo).Commit(t, prewarm.Branch, "README.md", "v1")
	origintest.New(t, gitBase, cfg.Prewarms[1].Repo).Commit(t, cfg.Prewarms[1].Branch, "README.md", "v1")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reg := sessions.NewRegistry(cfg.LaunchLink, sessions.Runners{OMP: sessions.OMPRunner(cfg.Runtime.OMP)})
	pm := prewarms.New(ctx, cfg, reg, checkout.New(cfg.Runtime.CheckoutsDir))
	defer pm.Wait()
	qr, err := questions.New(ctx, cfg, reg, pm, stubIssueReader{})
	if err != nil {
		t.Fatal(err)
	}
	defer qr.Wait()
	h := New(cfg, reg, pm, lookups.New(cfg, reg, pm), qr, time.Now(), Auth{}).Handler()

	rewarmRec := httptest.NewRecorder()
	h.ServeHTTP(rewarmRec, httptest.NewRequest(http.MethodPost, "/v1/prewarms/"+prewarm.ID+"/rewarm", nil))
	if rewarmRec.Code != http.StatusAccepted {
		t.Fatalf("rewarm status = %d %s", rewarmRec.Code, rewarmRec.Body)
	}
	var rewarmBody map[string]string
	if err := json.Unmarshal(rewarmRec.Body.Bytes(), &rewarmBody); err != nil || rewarmBody["prewarm"] != prewarm.ID {
		t.Fatalf("rewarm body = %s, want prewarm=%s", rewarmRec.Body, prewarm.ID)
	}
	pm.Wait()

	lookupRec := httptest.NewRecorder()
	lookupReq := `{"seat":"Argon","model":"` + prewarm.Model + `","repo":"` + prewarm.Repo + `","question":"where is main?","agenda":"o/a#1"}`
	h.ServeHTTP(lookupRec, httptest.NewRequest(http.MethodPost, "/v1/lookups", strings.NewReader(lookupReq)))
	if lookupRec.Code != http.StatusOK {
		t.Fatalf("lookup status = %d %s", lookupRec.Code, lookupRec.Body)
	}
	var lookupResp struct {
		Agent   string `json:"agent"`
		Session string `json:"session"`
		Facts   string `json:"facts"`
	}
	if err := json.Unmarshal(lookupRec.Body.Bytes(), &lookupResp); err != nil || lookupResp.Agent != prewarm.Agent || lookupResp.Session == "" || lookupResp.Facts == "" {
		t.Fatalf("lookup response = %s", lookupRec.Body)
	}

	qReq := `{"issue":"` + prewarm.Repo + `#1","comment":42,"question":"Q?","tier":"simple"}`
	qRec := httptest.NewRecorder()
	h.ServeHTTP(qRec, httptest.NewRequest(http.MethodPost, "/v1/questions", strings.NewReader(qReq)))
	if qRec.Code != http.StatusAccepted {
		t.Fatalf("question first submit = %d %s, want 202", qRec.Code, qRec.Body)
	}
	var qResp map[string]string
	if err := json.Unmarshal(qRec.Body.Bytes(), &qResp); err != nil || qResp["question"] != "42" {
		t.Fatalf("question response = %s", qRec.Body)
	}
	qr.Wait()

	qRec2 := httptest.NewRecorder()
	h.ServeHTTP(qRec2, httptest.NewRequest(http.MethodPost, "/v1/questions", strings.NewReader(qReq)))
	if qRec2.Code != http.StatusOK {
		t.Fatalf("question duplicate submit = %d %s, want 200", qRec2.Code, qRec2.Body)
	}

	t.Setenv("FAKE_OMP_PLAN", "fatal")
	failRec := httptest.NewRecorder()
	h.ServeHTTP(failRec, httptest.NewRequest(http.MethodPost, "/v1/lookups", strings.NewReader(lookupReq)))
	if failRec.Code != http.StatusBadGateway || !strings.Contains(failRec.Body.String(), `"session_failed"`) {
		t.Fatalf("failed lookup = %d %s, want 502 session_failed", failRec.Code, failRec.Body)
	}
}

func TestRewarmReturnsConflictWhenAlreadyWarming(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_OMP_PLAN", "stall")
	cfg := configtest.Example(t, exe)
	prewarm := cfg.Prewarms[0]
	gitBase := origintest.Redirect(t)
	origintest.New(t, gitBase, prewarm.Repo).Commit(t, prewarm.Branch, "README.md", "v1")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reg := sessions.NewRegistry(cfg.LaunchLink, sessions.Runners{OMP: sessions.OMPRunner(cfg.Runtime.OMP)})
	pm := prewarms.New(ctx, cfg, reg, checkout.New(cfg.Runtime.CheckoutsDir))
	defer func() {
		cancel()
		pm.Wait()
	}()
	h := New(cfg, reg, pm, lookups.New(cfg, reg, pm), nil, time.Now(), Auth{}).Handler()

	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, httptest.NewRequest(http.MethodPost, "/v1/prewarms/"+prewarm.ID+"/rewarm", nil))
	if rec1.Code != http.StatusAccepted {
		t.Fatalf("first rewarm = %d %s", rec1.Code, rec1.Body)
	}
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, httptest.NewRequest(http.MethodPost, "/v1/prewarms/"+prewarm.ID+"/rewarm", nil))
	if rec2.Code != http.StatusConflict || !strings.Contains(rec2.Body.String(), `"warming"`) {
		t.Fatalf("second rewarm = %d %s, want 409 warming", rec2.Code, rec2.Body)
	}
}

func TestGetPrewarmsReturnsFreshnessDeltaForkReadAndConfigCheckValidatesIncremental(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg := configtest.Example(t, exe)
	prewarm := cfg.Prewarms[0]
	gitBase := origintest.Redirect(t)
	o := origintest.New(t, gitBase, prewarm.Repo)
	c1 := o.Commit(t, prewarm.Branch, "README.md", "v1")
	origintest.New(t, gitBase, cfg.Prewarms[1].Repo).Commit(t, cfg.Prewarms[1].Branch, "README.md", "v1")
	reg := sessions.NewRegistry(cfg.LaunchLink, sessions.Runners{OMP: sessions.OMPRunner(cfg.Runtime.OMP)})
	ctx := context.Background()
	co := checkout.New(cfg.Runtime.CheckoutsDir)
	pm := prewarms.New(ctx, cfg, reg, co)
	if _, _, rel, err := co.SyncStable(ctx, prewarm.Repo, prewarm.Branch); err != nil {
		t.Fatal(err)
	} else {
		rel()
	}
	prewarmDir := pm.Dir(prewarm.ID)
	if err := os.MkdirAll(prewarmDir, 0o755); err != nil {
		t.Fatal(err)
	}
	a, _ := cfg.Agent(prewarm.Agent)
	promptBytes, err := os.ReadFile(a.Prompt)
	if err != nil {
		t.Fatal(err)
	}
	settingsBytes, err := os.ReadFile(filepath.Join(cfg.Runtime.OMP.ProfileDir, "config.yml"))
	if err != nil {
		t.Fatal(err)
	}
	prewarmJSONL := `{"type":"session","version":3,"id":"p1","timestamp":"2026-11-07T10:00:00Z","cwd":"/c"}` + "\n" +
		`{"type":"custom","customType":"meerkat-meta","data":{"kind":"prewarm","prewarm":"` + prewarm.ID + `","model":"` + prewarm.Model + `","fingerprint":{"model":"` + prewarm.Model + `","promptSha256":"` + sha256Hex(promptBytes) + `","tools":"` + a.ToolsArg() + `","runtimeSettingsSha256":"` + sha256Hex(settingsBytes) + `","commit":"` + c1 + `"}},"id":"m","timestamp":"2026-11-07T10:00:01Z"}` + "\n" +
		`{"type":"message","id":"r","timestamp":"2026-11-07T10:00:02Z","message":{"role":"toolResult","toolName":"read","isError":false,"content":[{"type":"text","text":"` + strings.Repeat("a", 500) + `"}]}}` + "\n" +
		`{"type":"message","id":"g","timestamp":"2026-11-07T10:00:03Z","message":{"role":"toolResult","toolName":"meerkat_prewarm_ready","isError":false}}` + "\n"
	if err := os.WriteFile(filepath.Join(prewarmDir, "p1.jsonl"), []byte(prewarmJSONL), 0o644); err != nil {
		t.Fatal(err)
	}
	o.Commit(t, prewarm.Branch, "README.md", "v2")
	co = checkout.New(cfg.Runtime.CheckoutsDir)
	pm = prewarms.New(ctx, cfg, reg, co)
	qr, err := questions.New(ctx, cfg, reg, pm, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := New(cfg, reg, pm, lookups.New(cfg, reg, pm), qr, time.Now(), Auth{}).Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/prewarms", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/prewarms status = %d %s", rec.Code, rec.Body)
	}
	var rawViews []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &rawViews); err != nil || len(rawViews) == 0 {
		t.Fatalf("GET /v1/prewarms raw = %s, err=%v", rec.Body, err)
	}
	for _, key := range []string{"id", "agent", "repo", "model", "state", "session", "warmedAt", "error", "freshness", "delta", "forkRead", "stale", "staleReason", "lastWarm", "summaryFallback"} {
		if _, ok := rawViews[0][key]; !ok {
			t.Fatalf("GET /v1/prewarms[0] missing key %q: %s", key, rec.Body)
		}
	}
	var views []prewarms.View
	if err := json.Unmarshal(rec.Body.Bytes(), &views); err != nil || len(views) == 0 {
		t.Fatalf("GET /v1/prewarms = %s, err=%v", rec.Body, err)
	}
	v := views[0]
	if v.ID != prewarm.ID || v.Agent != prewarm.Agent || v.Freshness != prewarms.FreshnessIncremental || v.Stale || v.Delta == nil || v.Delta.PrewarmCommit != c1 || v.Delta.Synced || v.ForkRead == nil || v.ForkRead.PrewarmReadBytes != 500 {
		t.Fatalf("GET /v1/prewarms view = %+v, delta=%+v, forkRead=%+v", v, v.Delta, v.ForkRead)
	}

	files := map[string]string{}
	for _, mf := range cfg.Manifest.Files {
		b, err := os.ReadFile(filepath.Join(cfg.Root, mf.Path))
		if err != nil {
			t.Fatal(err)
		}
		files[mf.Path] = string(b)
	}
	files["qa/runtime.yaml"] += "\nincremental:\n  rewarmPolicy: bad\n"
	checkBody, _ := json.Marshal(map[string]any{"files": files})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/config/check", strings.NewReader(string(checkBody))))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "incremental.rewarmPolicy") {
		t.Fatalf("POST /v1/config/check = %d %s", rec.Code, rec.Body)
	}
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
