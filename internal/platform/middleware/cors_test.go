package middleware_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SporadicLemon/aisles-api/internal/platform/middleware"
)

func TestCORSOffByDefault(t *testing.T) {
	t.Parallel()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	r.Header.Set("Origin", "http://localhost:8081")
	rec := httptest.NewRecorder()
	middleware.CORS("")(ok).ServeHTTP(rec, r)
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("CORS header sent with no allowed origin configured")
	}
}

func TestCORSAllowsOnlyTheConfiguredOrigin(t *testing.T) {
	t.Parallel()
	h := middleware.CORS("http://localhost:8081")(ok)
	for origin, want := range map[string]string{
		"http://localhost:8081": "http://localhost:8081",
		"https://evil.example":  "",
	} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		r.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != want {
			t.Errorf("origin %s: allowed %q, want %q", origin, got, want)
		}
		if rec.Header().Get("Vary") != "Origin" {
			t.Errorf("origin %s: no Vary: Origin", origin)
		}
	}
}

func TestCORSPreflight(t *testing.T) {
	t.Parallel()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodOptions, "/v1/layouts/x", nil)
	r.Header.Set("Origin", "http://localhost:8081")
	r.Header.Set("Access-Control-Request-Method", "GET")
	rec := httptest.NewRecorder()
	called := false
	middleware.CORS("http://localhost:8081")(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true })).ServeHTTP(rec, r)
	if rec.Code != http.StatusNoContent || called {
		t.Fatalf("preflight: %d, handler called %v", rec.Code, called)
	}
	if rec.Header().Get("Access-Control-Allow-Methods") != "GET, HEAD" ||
		rec.Header().Get("Access-Control-Allow-Headers") != "If-None-Match" ||
		rec.Header().Get("Access-Control-Expose-Headers") != "ETag, Retry-After, X-Request-Id" {
		t.Fatalf("preflight headers: %v", rec.Header())
	}
}
