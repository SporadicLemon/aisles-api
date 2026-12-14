package stores_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SporadicLemon/aisles-api/internal/platform/dbtest"
	"github.com/SporadicLemon/aisles-api/internal/stores"
)

var update = flag.Bool("update", false, "rewrite golden files")

func serve(t *testing.T, svc *stores.Service, path string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	stores.Register(mux, svc, slog.New(slog.DiscardHandler))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
	return rec
}

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden file (run with -update to create it): %v", err)
	}
	if string(got) != string(want) {
		t.Fatalf("body differs from %s\n got: %s\nwant: %s", path, got, want)
	}
}

// fixedStore has a fixed id and round coordinates so the golden files stay stable.
func fixedStore() stores.Store {
	return stores.Store{
		ID: "ed62b6a5-904c-59c6-99df-6e216267bb78", ChainID: "aldi", Format: "supermarket", Name: "Aldi",
		Locality: ptr("Cambridge"), Postcode: ptr("CB1 2AB"), Lat: 52.2, Lng: 0.13,
	}
}

func TestStoresInCellJSON(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	insertStore(t, pool, fixedStore(), true)
	noAddress := stores.Store{ID: "1d2595dd-d0f4-5faa-b1fb-531a4f939b5c", ChainID: "lidl", Format: "supermarket", Name: "Lidl", Lat: 52.21, Lng: 0.14}
	insertStore(t, pool, noAddress, true)

	rec := serve(t, stores.NewService(pool, nil), "/v1/stores?cell=u120f")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Cache-Control"); got != "private, max-age=3600" {
		t.Errorf("Cache-Control = %q", got)
	}
	golden(t, "stores_in_cell.golden.json", rec.Body.Bytes())
}

func TestStoreByIDJSON(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	insertStore(t, pool, fixedStore(), true)

	rec := serve(t, stores.NewService(pool, nil), "/v1/stores/ed62b6a5-904c-59c6-99df-6e216267bb78")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=3600" {
		t.Errorf("Cache-Control = %q", got)
	}
	golden(t, "store_by_id.golden.json", rec.Body.Bytes())
}

func TestStoresErrors(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	svc := stores.NewService(pool, nil)
	tests := []struct {
		path   string
		status int
		code   string
	}{
		{"/v1/stores", http.StatusBadRequest, "invalid_cell"},
		{"/v1/stores?cell=gcpva", http.StatusBadRequest, "invalid_cell"},
		{"/v1/stores/nope", http.StatusBadRequest, "invalid_id"},
		{"/v1/stores/ed62b6a5-904c-59c6-99df-6e216267bb78", http.StatusNotFound, "store_not_found"},
	}
	for _, tt := range tests {
		rec := serve(t, svc, tt.path)
		var body struct {
			Error struct{ Code string } `json:"error"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if rec.Code != tt.status || body.Error.Code != tt.code {
			t.Errorf("%s: %d %q, want %d %q", tt.path, rec.Code, body.Error.Code, tt.status, tt.code)
		}
		if rec.Header().Get("Cache-Control") != "" {
			t.Errorf("%s: errors must not be cached", tt.path)
		}
	}
}

func TestUnexpectedErrorsAreLoggedNotShown(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	svc := stores.NewService(pool, nil)
	pool.Close() // every query now fails with "closed pool"

	var logs bytes.Buffer
	mux := http.NewServeMux()
	stores.Register(mux, svc, slog.New(slog.NewJSONHandler(&logs, nil)))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/stores?cell=u120f", nil))

	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "closed") {
		t.Errorf("response = %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(logs.String(), "closed pool") {
		t.Errorf("cause not logged: %q", logs.String())
	}
	if strings.Contains(logs.String(), "u120f") {
		t.Errorf("log contains the cell: %q", logs.String())
	}
}
