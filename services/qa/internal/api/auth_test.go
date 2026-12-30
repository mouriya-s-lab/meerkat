package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mouriya-s-lab/meerkat/packages/authbridge"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/checkout"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/lookups"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/prewarms"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/questions"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/sessions"
)

func authedHandler(t *testing.T, token string) (http.Handler, string) {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{
		Runtime:  config.Runtime{SessionsDir: filepath.Join(dir, "sessions"), MaxConcurrentWarmups: 1, MaxConcurrentLookups: 1, MaxConcurrentQuestions: 1},
		Agents:   []config.Agent{{ID: "a", Prompt: "/p", Tools: []string{"read"}}},
		Prewarms: []config.Prewarm{{ID: config.PrewarmID("a", "o/code", "m1"), Agent: "a", Repo: "o/code", Model: "m1"}},
		Goals:    config.Goals{Prewarm: config.Goal{CompletionTools: []string{"meerkat_prewarm_ready"}}},
	}
	reg := sessions.NewRegistry(cfg.LaunchLink, sessions.Runners{})
	ctx := context.Background()
	pm := prewarms.New(ctx, cfg, reg, checkout.New(filepath.Join(dir, "checkouts")))
	qr, err := questions.New(ctx, cfg, reg, pm, nil)
	if err != nil {
		t.Fatal(err)
	}
	authDir := filepath.Join(dir, "auth")
	bridge, err := authbridge.New(authbridge.Config{AuthDir: authDir, Agy: &authbridge.AgyConfig{DataDir: filepath.Join(dir, "gemini")}, OperatorToken: token})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(bridge.Close)
	return New(cfg, reg, pm, lookups.New(cfg, reg, pm), qr, time.Now(), Auth{Bridge: bridge, OperatorToken: token}).Handler(), authDir
}

func send(h http.Handler, method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestOperatorTokenGatesRewarmAndAuthMutations(t *testing.T) {
	h, _ := authedHandler(t, "s3cret")
	for _, c := range []struct{ method, path string }{
		{http.MethodPost, "/v1/prewarms/ghost/rewarm"},
		{http.MethodPost, "/v1/auth/flows"},
		{http.MethodDelete, "/v1/auth/flows/f1"},
		{http.MethodPost, "/v1/auth/agy/logout"},
	} {
		for _, token := range []string{"", "wrong"} {
			if rec := send(h, c.method, c.path, token); rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Fatalf("%s %s with token %q = %d %s, want 401 with a Bearer challenge", c.method, c.path, token, rec.Code, rec.Body)
			}
		}
	}
	if rec := send(h, http.MethodPost, "/v1/prewarms/ghost/rewarm", "s3cret"); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "unknown_prewarm") {
		t.Fatalf("rewarm of an unknown prewarm with the token = %d %s, want 404 unknown_prewarm", rec.Code, rec.Body)
	}
	if rec := send(h, http.MethodDelete, "/v1/auth/flows/f1", "s3cret"); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "unknown_flow") {
		t.Fatalf("DELETE of an unknown flow with the token = %d %s, want 404 unknown_flow", rec.Code, rec.Body)
	}
	if rec := send(h, http.MethodGet, "/v1/prewarms", ""); rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/prewarms without a token = %d %s, want 200", rec.Code, rec.Body)
	}
}

func TestAuthStatusCarriesTheStoreIDAndPreflightAllowsDelete(t *testing.T) {
	h, authDir := authedHandler(t, "")
	rec := send(h, http.MethodGet, "/v1/auth/status", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	var status struct {
		StoreID string          `json:"storeId"`
		OMP     json.RawMessage `json:"omp"`
		Agy     json.RawMessage `json:"agy"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	stored, err := os.ReadFile(filepath.Join(authDir, "store-id"))
	if err != nil {
		t.Fatal(err)
	}
	if status.StoreID == "" || status.StoreID != strings.TrimSpace(string(stored)) || string(status.OMP) != "null" || string(status.Agy) == "null" {
		t.Fatalf("status = %s, store-id file %q", rec.Body, stored)
	}
	pre := send(h, http.MethodOptions, "/v1/auth/flows/f1", "")
	if pre.Code != http.StatusNoContent || !strings.Contains(pre.Header().Get("Access-Control-Allow-Methods"), "DELETE") ||
		!strings.Contains(pre.Header().Get("Access-Control-Allow-Headers"), "Authorization") || pre.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("preflight = %d %v", pre.Code, pre.Header())
	}
}
