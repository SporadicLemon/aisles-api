package layouts_test

import (
	"encoding/json"
	"flag"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SporadicLemon/aisles-api/internal/layouts"
)

var update = flag.Bool("update", false, "rewrite golden files")

func get(t *testing.T, svc *layouts.Service, path, ifNoneMatch string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	layouts.Register(mux, svc, slog.New(slog.DiscardHandler))
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
	if ifNoneMatch != "" {
		r.Header.Set("If-None-Match", ifNoneMatch)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, r)
	return rec
}

func TestLayoutJSON(t *testing.T) {
	t.Parallel()
	_, svc := setup(t)
	rec := get(t, svc, "/v1/layouts/"+storeID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=86400" {
		t.Errorf("Cache-Control = %q", got)
	}
	path := filepath.Join("testdata", "layout.golden.json")
	if *update {
		if err := os.WriteFile(path, rec.Body.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden file (run with -update to create it): %v", err)
	}
	if rec.Body.String() != string(want) {
		t.Fatalf("body differs\n got: %s\nwant: %s", rec.Body, want)
	}
}

func TestETagAnd304(t *testing.T) {
	t.Parallel()
	_, svc := setup(t)
	first := get(t, svc, "/v1/layouts/"+storeID, "")
	etag := first.Header().Get("ETag")
	if !strings.HasPrefix(etag, `"national:gb:1:`) {
		t.Fatalf("ETag = %q", etag)
	}
	for _, inm := range []string{etag, `"other", ` + etag, "W/" + etag, "*"} {
		rec := get(t, svc, "/v1/layouts/"+storeID, inm)
		if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
			t.Errorf("If-None-Match %s: %d with %d bytes, want 304 and no body", inm, rec.Code, rec.Body.Len())
		}
		if rec.Header().Get("ETag") != etag {
			t.Errorf("If-None-Match %s: 304 without the ETag", inm)
		}
	}
	if rec := get(t, svc, "/v1/layouts/"+storeID, `"national:gb:1"`); rec.Code != http.StatusOK {
		t.Errorf("stale ETag: status %d, want 200", rec.Code)
	}
}

func TestLayoutErrors(t *testing.T) {
	t.Parallel()
	_, svc := setup(t)
	for path, want := range map[string]struct {
		status int
		code   string
	}{
		"/v1/layouts/92fa90f4-f1eb-5ca4-9066-20a9cb8bd006": {http.StatusNotFound, "store_not_found"},
		"/v1/layouts/nope": {http.StatusBadRequest, "invalid_id"},
	} {
		rec := get(t, svc, path, "")
		var body struct {
			Error struct{ Code string } `json:"error"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if rec.Code != want.status || body.Error.Code != want.code {
			t.Errorf("%s: %d %q, want %d %q", path, rec.Code, body.Error.Code, want.status, want.code)
		}
	}
}
