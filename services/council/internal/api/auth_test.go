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
	"github.com/mouriya-s-lab/meerkat/services/council/internal/config"
)

func authedServer(t *testing.T, d Daemon, token string) (http.Handler, string) {
	t.Helper()
	dir := t.TempDir()
	bridge, err := authbridge.New(authbridge.Config{AuthDir: dir, Agy: &authbridge.AgyConfig{DataDir: t.TempDir()}, OperatorToken: token})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(bridge.Close)
	var goals config.Goals
	var loaded config.Loaded
	return New(d, nil, goals, loaded, "o/agenda", "", time.Now(), Auth{Bridge: bridge, OperatorToken: token}).Handler(), dir
}

func send(h http.Handler, method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil).WithContext(context.Background())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestOperatorTokenGatesQueueAndAuthMutations(t *testing.T) {
	gh := &fakeGitHub{}
	d, _ := newDaemon(t, gh)
	running(t, d)
	h, _ := authedServer(t, d, "s3cret")
	for _, c := range []struct{ method, path string }{
		{http.MethodPost, "/v1/queue/rebuild"},
		{http.MethodPost, "/v1/queue/1/retry"},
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
	expect(t, send(h, http.MethodPost, "/v1/queue/rebuild", "s3cret"), http.StatusAccepted, map[string]string{"rebuild": "accepted"})
	if rec := send(h, http.MethodDelete, "/v1/auth/flows/f1", "s3cret"); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "unknown_flow") {
		t.Fatalf("DELETE of an unknown flow with the token = %d %s, want 404 unknown_flow", rec.Code, rec.Body)
	}
	if rec := send(h, http.MethodGet, "/v1/auth/status", ""); rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/auth/status without a token = %d %s, want 200", rec.Code, rec.Body)
	}
}

func TestAuthStatusCarriesTheStoreIDAndPreflightAllowsDelete(t *testing.T) {
	d, _ := newDaemon(t, &fakeGitHub{})
	h, dir := authedServer(t, d, "")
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
	stored, err := os.ReadFile(filepath.Join(dir, "store-id"))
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
