package main

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SporadicLemon/aisles-api/internal/platform/config"
)

func TestRunRefusesBadConfig(t *testing.T) {
	t.Parallel()
	err := run(t.Context(), func(string) string { return "" })
	if err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunFailsWhenDatabaseUnreachable(t *testing.T) {
	t.Parallel()
	env := map[string]string{"DATABASE_URL": "postgres://x:y@127.0.0.1:1/none?sslmode=disable&connect_timeout=1"}
	if err := run(t.Context(), func(k string) string { return env[k] }); err == nil {
		t.Fatal("started without a database")
	}
}

// TestRoutesServePhase2Endpoints builds the handler exactly as run does, so a service left
// out of the wiring shows up as a 404 here. Bad tokens fail before the database is used.
func TestRoutesServePhase2Endpoints(t *testing.T) {
	t.Parallel()
	cfg, err := config.Load(func(k string) string { return map[string]string{"DATABASE_URL": "x"}[k] })
	if err != nil {
		t.Fatal(err)
	}
	h := routes(cfg, nil, slog.New(slog.DiscardHandler))
	for _, r := range []struct{ method, path string }{
		{http.MethodPost, "/v1/trips"},
		{http.MethodDelete, "/v1/devices/me"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), r.method, r.path, strings.NewReader("{}")))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s = %d %s, want 401 (is it wired in main?)", r.method, r.path, rec.Code, rec.Body)
		}
	}
}
