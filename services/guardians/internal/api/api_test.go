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

	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/asks"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/bases"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/checkout"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/checkout/origintest"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/config/configtest"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/proxy"
	"github.com/mouriya-s-lab/meerkat/services/guardians/internal/sessions"
)

func TestOversizedRequestBodiesAreRefused(t *testing.T) {
	h := New(nil, nil, nil, nil, nil, time.Now(), Auth{}).Handler()
	huge := `{"seat":"s","model":"m","repo":"o/r","agenda":"o/a#1","issue":"o/r#1","comment":1,"tier":"simple","question":"` +
		strings.Repeat("x", 2<<20) + `"}`
	for _, path := range []string{"/v1/proxy-reads", "/v1/asks"} {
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

func twoGuardianHandler(t *testing.T) http.Handler {
	t.Helper()
	dir := t.TempDir()
	tiers := config.Tiers{Simple: "m1", Complex: "m1"}
	cfg := &config.Config{
		Runtime: config.Runtime{SessionsDir: dir, MaxConcurrentProxies: 1, MaxConcurrentQueries: 1},
		Guardians: []config.Guardian{
			{ID: "product-opus", Prompt: "/p", Tools: []string{"read"}},
			{ID: "product-gpt", Prompt: "/p", Tools: []string{"read"}},
		},
		Bases: []config.Base{
			{ID: config.BaseID("product-opus", "o/code", "m1"), Guardian: "product-opus", Repo: "o/code", Model: "m1"},
			{ID: config.BaseID("product-gpt", "o/code", "m1"), Guardian: "product-gpt", Repo: "o/code", Model: "m1"},
		},
		Routes: []config.Route{
			{Repo: "o/code", Guardian: "product-opus", Tiers: tiers},
			{Repo: "o/code", Guardian: "product-gpt", Tiers: tiers},
		},
		Goals: config.Goals{
			Base:  config.Goal{Tools: []string{"meerkat_base_ready"}},
			Query: config.Goal{Tools: []string{"meerkat_reply"}},
		},
		Repos: config.Repos{Code: []config.CodeRepo{{Repo: "o/code", Cwd: "/w"}}},
	}
	reg := sessions.NewRegistry(cfg.LaunchLink, sessions.Runners{OMP: sessions.OMPRunner(cfg.Runtime.OMP)})
	ctx := context.Background()
	bm := bases.New(ctx, cfg, reg, checkout.New(filepath.Join(dir, "checkouts")))
	ar, err := asks.New(ctx, cfg, reg, bm, nil)
	if err != nil {
		t.Fatal(err)
	}
	return New(cfg, reg, bm, proxy.New(cfg, reg, bm), ar, time.Now(), Auth{}).Handler()
}

func TestGuardianFieldSelectsTheGuardianOfARequest(t *testing.T) {
	h := twoGuardianHandler(t)
	proxyBody := func(extra string) string {
		return `{"seat":"s","model":"m1","repo":"o/code","question":"q","agenda":"o/a#1"` + extra + `}`
	}
	askBody := func(extra string) string {
		return `{"issue":"o/code#1","comment":5,"question":"Q?","tier":"simple"` + extra + `}`
	}
	notReady := func(guardian string) string {
		return "base " + config.BaseID(guardian, "o/code", "m1") + " is not ready"
	}
	cases := []struct {
		name    string
		path    string
		body    string
		status  int
		code    string
		message string
	}{
		{"proxy read naming the second guardian", "/v1/proxy-reads", proxyBody(`,"guardian":"product-gpt"`), http.StatusConflict, "base_not_ready", notReady("product-gpt")},
		{"proxy read naming no guardian", "/v1/proxy-reads", proxyBody(""), http.StatusConflict, "base_not_ready", notReady("product-opus")},
		{"proxy read with an empty guardian", "/v1/proxy-reads", proxyBody(`,"guardian":""`), http.StatusConflict, "base_not_ready", notReady("product-opus")},
		{"proxy read naming a guardian that does not route the repo", "/v1/proxy-reads", proxyBody(`,"guardian":"ghost"`), http.StatusNotFound, "no_guardian", "routing.yaml does not route o/code to guardian ghost"},
		{"proxy read with an unknown field", "/v1/proxy-reads", proxyBody(`,"guardian":"product-gpt","colour":"red"`), http.StatusConflict, "base_not_ready", notReady("product-gpt")},
		{"proxy read with a non-string guardian", "/v1/proxy-reads", proxyBody(`,"guardian":7`), http.StatusBadRequest, "invalid_request", ""},
		{"ask naming the second guardian", "/v1/asks", askBody(`,"guardian":"product-gpt"`), http.StatusConflict, "base_not_ready", notReady("product-gpt")},
		{"ask naming no guardian", "/v1/asks", askBody(""), http.StatusConflict, "base_not_ready", notReady("product-opus")},
		{"ask naming a guardian that does not route the repo", "/v1/asks", askBody(`,"guardian":"ghost"`), http.StatusNotFound, "unknown_repo", "routing.yaml does not route o/code to guardian ghost"},
		{"ask with an unknown field", "/v1/asks", askBody(`,"guardian":"product-gpt","colour":"red"`), http.StatusConflict, "base_not_ready", notReady("product-gpt")},
		{"ask with a non-string guardian", "/v1/asks", askBody(`,"guardian":["product-gpt"]`), http.StatusBadRequest, "invalid_request", ""},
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

func TestGetBasesReturnsFreshnessDeltaReloadAndConfigCheckValidatesIncremental(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg := configtest.Example(t, exe)
	base := cfg.Bases[0]
	gitBase := origintest.Redirect(t)
	o := origintest.New(t, gitBase, base.Repo)
	c1 := o.Commit(t, base.Branch, "README.md", "v1")
	origintest.New(t, gitBase, cfg.Bases[1].Repo).Commit(t, cfg.Bases[1].Branch, "README.md", "v1")
	reg := sessions.NewRegistry(cfg.LaunchLink, sessions.Runners{OMP: sessions.OMPRunner(cfg.Runtime.OMP)})
	ctx := context.Background()
	co := checkout.New(cfg.Runtime.CheckoutsDir)
	bm := bases.New(ctx, cfg, reg, co)
	if _, _, rel, err := co.SyncStable(ctx, base.Repo, base.Branch); err != nil {
		t.Fatal(err)
	} else {
		rel()
	}
	baseDir := bm.Dir(base.ID)
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		t.Fatal(err)
	}
	g, _ := cfg.Guardian(base.Guardian)
	promptBytes, err := os.ReadFile(g.Prompt)
	if err != nil {
		t.Fatal(err)
	}
	settingsBytes, err := os.ReadFile(filepath.Join(cfg.Runtime.OMP.AgentDir, "config.yml"))
	if err != nil {
		t.Fatal(err)
	}
	baseJSONL := `{"type":"session","version":3,"id":"b1","timestamp":"2026-11-07T10:00:00Z","cwd":"/c"}` + "\n" +
		`{"type":"custom","customType":"meerkat-meta","data":{"kind":"base","base":"` + base.ID + `","model":"` + base.Model + `","fingerprint":{"model":"` + base.Model + `","promptSha256":"` + sha256Hex(promptBytes) + `","tools":"` + g.ToolsArg() + `","runtimeSettingsSha256":"` + sha256Hex(settingsBytes) + `","commit":"` + c1 + `"}},"id":"m","timestamp":"2026-11-07T10:00:01Z"}` + "\n" +
		`{"type":"message","id":"r","timestamp":"2026-11-07T10:00:02Z","message":{"role":"toolResult","toolName":"read","isError":false,"content":[{"type":"text","text":"` + strings.Repeat("a", 500) + `"}]}}` + "\n" +
		`{"type":"message","id":"g","timestamp":"2026-11-07T10:00:03Z","message":{"role":"toolResult","toolName":"meerkat_base_ready","isError":false}}` + "\n"
	if err := os.WriteFile(filepath.Join(baseDir, "b1.jsonl"), []byte(baseJSONL), 0o644); err != nil {
		t.Fatal(err)
	}
	o.Commit(t, base.Branch, "README.md", "v2")
	co = checkout.New(cfg.Runtime.CheckoutsDir)
	bm = bases.New(ctx, cfg, reg, co)
	ar, err := asks.New(ctx, cfg, reg, bm, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := New(cfg, reg, bm, proxy.New(cfg, reg, bm), ar, time.Now(), Auth{}).Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/bases", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/bases status = %d %s", rec.Code, rec.Body)
	}
	var views []bases.View
	if err := json.Unmarshal(rec.Body.Bytes(), &views); err != nil || len(views) == 0 {
		t.Fatalf("GET /v1/bases = %s, err=%v", rec.Body, err)
	}
	v := views[0]
	if v.ID != base.ID || v.Freshness != bases.FreshnessIncremental || v.Stale || v.Delta == nil || v.Delta.Synced || v.Reload == nil || v.Reload.BaseReadBytes != 500 {
		t.Fatalf("GET /v1/bases view = %+v, delta=%+v, reload=%+v", v, v.Delta, v.Reload)
	}

	files := map[string]string{}
	for _, mf := range cfg.Manifest.Files {
		b, err := os.ReadFile(filepath.Join(cfg.Root, mf.Path))
		if err != nil {
			t.Fatal(err)
		}
		files[mf.Path] = string(b)
	}
	files["guardians/runtime.yaml"] += "\nincremental:\n  rewarmPolicy: bad\n"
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
