package server_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SporadicLemon/aisles-api/internal/layouts"
	"github.com/SporadicLemon/aisles-api/internal/platform/dbtest"
	"github.com/SporadicLemon/aisles-api/internal/platform/middleware"
	"github.com/SporadicLemon/aisles-api/internal/server"
	"github.com/SporadicLemon/aisles-api/internal/stores"
)

func deps() server.Deps {
	return server.Deps{
		Version: "test",
		Logger:  slog.New(slog.DiscardHandler),
		Limiter: middleware.NewIPLimiter(100, 100, time.Now),
	}
}

func do(t *testing.T, h http.Handler, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), method, path, nil))
	return rec
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error struct{ Code string } `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body %q is not JSON: %v", rec.Body, err)
	}
	return body.Error.Code
}

func TestHealthz(t *testing.T) {
	t.Parallel()
	rec := do(t, server.NewRouter(deps()), http.MethodGet, "/healthz")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("got %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	var body map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil || body["status"] != "ok" || body["version"] != "test" {
		t.Fatalf("body = %v, %v", body, err)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("X-Request-Id") == "" {
		t.Error("middleware not applied")
	}
}

func TestReadyzWithoutPoolIs503(t *testing.T) {
	t.Parallel()
	rec := do(t, server.NewRouter(deps()), http.MethodGet, "/readyz")
	if rec.Code != http.StatusServiceUnavailable || errorCode(t, rec) != "not_ready" {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
}

func TestReadyzWithDBIs200(t *testing.T) {
	t.Parallel()
	d := deps()
	d.Pool = dbtest.New(t)
	rec := do(t, server.NewRouter(d), http.MethodGet, "/readyz")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok"`) {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
}

func TestUnknownRouteIsJSON404(t *testing.T) {
	t.Parallel()
	rec := do(t, server.NewRouter(deps()), http.MethodGet, "/nope")
	if rec.Code != http.StatusNotFound || errorCode(t, rec) != "not_found" || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("got %d %q %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body)
	}
}

func TestWrongMethodIsJSON405(t *testing.T) {
	t.Parallel()
	rec := do(t, server.NewRouter(deps()), http.MethodPost, "/healthz")
	if rec.Code != http.StatusMethodNotAllowed || errorCode(t, rec) != "method_not_allowed" {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Allow") == "" {
		t.Error("405 without Allow")
	}
}

func TestRateLimitAppliesToV1NotHealth(t *testing.T) {
	t.Parallel()
	d := deps()
	d.Limiter = middleware.NewIPLimiter(1, 1, time.Now)
	h := server.NewRouter(d)
	for range 3 {
		if rec := do(t, h, http.MethodGet, "/healthz"); rec.Code != http.StatusOK {
			t.Fatalf("/healthz rate limited: %d", rec.Code)
		}
	}
	do(t, h, http.MethodGet, "/v1/nope")
	if rec := do(t, h, http.MethodGet, "/v1/nope"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second /v1 request: %d, want 429", rec.Code)
	}
}

type fakePostcodes struct{}

func (fakePostcodes) Lookup(context.Context, string) (float64, float64, error) {
	return 52.2, 0.13, nil
}

func TestEndToEnd(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	_, err := pool.Exec(t.Context(), `INSERT INTO store (id, chain_id, format, name, locality, postcode, location, osm_ref, seen_at)
		VALUES ('ed62b6a5-904c-59c6-99df-6e216267bb78', 'aldi', 'supermarket', 'Aldi', 'Cambridge', 'CB1 2AB',
		        ST_SetSRID(ST_MakePoint(0.13, 52.2), 4326)::geography, 'node/1', now())`)
	if err != nil {
		t.Fatal(err)
	}
	d := deps()
	d.Pool = pool
	d.Stores = stores.NewService(pool, fakePostcodes{})
	d.Layouts = layouts.NewService(pool, d.Stores)
	srv := httptest.NewServer(server.NewRouter(d))
	t.Cleanup(srv.Close)

	for _, path := range []string{
		"/v1/stores?cell=u120f",
		"/v1/stores/ed62b6a5-904c-59c6-99df-6e216267bb78",
		"/v1/stores/search?q=CB1+2AB",
		"/v1/stores/search?q=aldi",
		"/v1/layouts/ed62b6a5-904c-59c6-99df-6e216267bb78",
	} {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+path, nil)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(b), `"ed62b6a5-904c-59c6-99df-6e216267bb78"`) {
			t.Errorf("%s: %d %s", path, resp.StatusCode, b)
		}
		if strings.HasPrefix(path, "/v1/stores") && !strings.Contains(string(b), `"chain":"aldi"`) {
			t.Errorf("%s: no chain in %s", path, b)
		}
	}
}

func TestReadyzIsRateLimited(t *testing.T) {
	t.Parallel()
	// /readyz pings the database, so an unlimited loop could keep Neon awake and starve the pool.
	d := deps()
	d.Limiter = middleware.NewIPLimiter(1, 1, time.Now)
	h := server.NewRouter(d)
	do(t, h, http.MethodGet, "/readyz")
	if rec := do(t, h, http.MethodGet, "/readyz"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second /readyz: %d, want 429", rec.Code)
	}
}
