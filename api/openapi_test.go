package api_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/gorillamux"

	"github.com/SporadicLemon/aisles-api/api"
	"github.com/SporadicLemon/aisles-api/internal/layouts"
	"github.com/SporadicLemon/aisles-api/internal/platform/middleware"
	"github.com/SporadicLemon/aisles-api/internal/server"
	"github.com/SporadicLemon/aisles-api/internal/stores"
)

func load(t *testing.T) (*openapi3.T, routers.Router) {
	t.Helper()
	doc, err := openapi3.NewLoader().LoadFromData(api.Spec)
	if err != nil {
		t.Fatalf("load spec: %v", err)
	}
	if err := doc.Validate(t.Context()); err != nil {
		t.Fatalf("spec is not valid OpenAPI: %v", err)
	}
	doc.Servers = openapi3.Servers{{URL: "http://localhost"}} // match test requests
	router, err := gorillamux.NewRouter(doc)
	if err != nil {
		t.Fatal(err)
	}
	return doc, router
}

// check validates a response for a GET of path against the spec.
func check(t *testing.T, router routers.Router, path string, status int, header http.Header, body []byte) {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://localhost"+path, nil)
	route, params, err := router.FindRoute(req)
	if err != nil {
		t.Fatalf("%s is not in the spec: %v", path, err)
	}
	in := &openapi3filter.RequestValidationInput{Request: req, PathParams: params, Route: route}
	if header == nil {
		header = http.Header{"Content-Type": {"application/json"}}
	}
	out := &openapi3filter.ResponseValidationInput{
		RequestValidationInput: in,
		Status:                 status,
		Header:                 header,
		Options:                &openapi3filter.Options{IncludeResponseStatus: true},
	}
	out.SetBodyBytes(body)
	if err := openapi3filter.ValidateResponse(context.Background(), out); err != nil {
		t.Errorf("GET %s %d does not match the spec: %v\nbody: %s", path, status, err, body)
	}
}

func TestGoldenFilesMatchTheSpec(t *testing.T) {
	t.Parallel()
	_, router := load(t)
	for path, file := range map[string]string{
		"/v1/stores?cell=u120f":                            "../internal/stores/testdata/stores_in_cell.golden.json",
		"/v1/stores/search?q=aldi":                         "../internal/stores/testdata/search.golden.json",
		"/v1/stores/ed62b6a5-904c-59c6-99df-6e216267bb78":  "../internal/stores/testdata/store_by_id.golden.json",
		"/v1/layouts/ed62b6a5-904c-59c6-99df-6e216267bb78": "../internal/layouts/testdata/layout.golden.json",
	} {
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		check(t, router, path, http.StatusOK, nil, body)
	}
}

// TestEveryDocumentedPathIsARoute calls the real router for each path in the spec with
// input that fails validation, so no database is needed. A path the router doesn't know
// would give not_found; every reply must also match the spec.
func TestEveryDocumentedPathIsARoute(t *testing.T) {
	t.Parallel()
	doc, router := load(t)
	storeService := stores.NewService(nil, nil)
	h := server.NewRouter(server.Deps{
		Version: "test",
		Logger:  slog.New(slog.DiscardHandler),
		Stores:  storeService,
		Layouts: layouts.NewService(nil, storeService),
		Limiter: middleware.NewIPLimiter(1000, 1000, time.Now),
	})
	requests := map[string]string{
		"/healthz":              "/healthz",
		"/readyz":               "/readyz", // no pool: 503
		"/v1/stores":            "/v1/stores?cell=bad",
		"/v1/stores/search":     "/v1/stores/search?q=a",
		"/v1/stores/{id}":       "/v1/stores/nope",
		"/v1/layouts/{storeId}": "/v1/layouts/nope",
	}
	for p := range doc.Paths.Map() {
		path, ok := requests[p]
		if !ok {
			t.Errorf("spec path %s has no request in this test", p)
			continue
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
		body, _ := io.ReadAll(rec.Body)
		if rec.Code == http.StatusNotFound && bytes.Contains(body, []byte(`"not_found"`)) {
			t.Errorf("spec path %s is not a route", p)
			continue
		}
		check(t, router, path, rec.Code, rec.Header(), body)
	}
	if len(doc.Paths.Map()) != len(requests) {
		t.Errorf("spec has %d paths, test knows %d", len(doc.Paths.Map()), len(requests))
	}
}

func TestErrorCodesAreDocumented(t *testing.T) {
	t.Parallel()
	for _, code := range []string{
		"invalid_cell", "invalid_id", "invalid_query", "store_not_found", "postcode_not_found",
		"lookup_unavailable", "rate_limited", "not_found", "method_not_allowed", "not_ready", "internal_error",
	} {
		if !strings.Contains(string(api.Spec), code) {
			t.Errorf("error code %s is not in the spec", code)
		}
	}
}
