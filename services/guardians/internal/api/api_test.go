package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestOversizedRequestBodiesAreRefused(t *testing.T) {
	h := New(nil, nil, nil, nil, nil, time.Now()).Handler()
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
