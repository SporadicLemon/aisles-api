package stores_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SporadicLemon/aisles-api/internal/platform/dbtest"
	"github.com/SporadicLemon/aisles-api/internal/postcodes"
	"github.com/SporadicLemon/aisles-api/internal/stores"
)

type fakePostcodes struct {
	lat, lng float64
	err      error
	asked    []string
}

func (f *fakePostcodes) Lookup(_ context.Context, pc string) (float64, float64, error) {
	f.asked = append(f.asked, pc)
	return f.lat, f.lng, f.err
}

func store(seed, chain, chainName, locality, postcode string, lat, lng float64) stores.Store {
	return stores.Store{
		ID: testID(seed), ChainID: chain, ChainName: chainName, Format: "supermarket", Name: chainName,
		Locality: ptr(locality), Postcode: ptr(postcode), Lat: lat, Lng: lng,
	}
}

func TestSearchByPostcodeReturnsNearest(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	near := store("near", "aldi", "Aldi", "Cambridge", "CB1 2AB", 52.201, 0.13)
	further := store("further", "lidl", "Lidl", "Cambridge", "CB4 1AA", 52.23, 0.13)
	tooFar := store("toofar", "tesco", "Tesco", "Ely", "CB7 4AA", 52.4, 0.26) // about 24 km
	for _, s := range []stores.Store{further, tooFar, near} {
		insertStore(t, pool, s, true)
	}
	pc := &fakePostcodes{lat: 52.2, lng: 0.13}

	got, err := stores.NewService(pool, pc).Search(t.Context(), " cb12ab ")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{near.ID, further.ID}; strings.Join(ids(got), ",") != strings.Join(want, ",") {
		t.Fatalf("ids = %v, want %v", ids(got), want)
	}
	if len(pc.asked) != 1 || pc.asked[0] != "CB1 2AB" {
		t.Errorf("looked up %v, want [CB1 2AB]", pc.asked)
	}
}

func TestSearchByTownFindsBrandAndTown(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	aldiCambridge := store("ac", "aldi", "Aldi", "Cambridge", "CB1 2AB", 52.2, 0.13)
	aldiBedford := store("ab", "aldi", "Aldi", "Bedford", "MK40 1AA", 52.13, -0.46)
	lidlCambridge := store("lc", "lidl", "Lidl", "Cambridge", "CB4 1AA", 52.23, 0.13)
	for _, s := range []stores.Store{aldiBedford, lidlCambridge, aldiCambridge} {
		insertStore(t, pool, s, true)
	}
	svc := stores.NewService(pool, &fakePostcodes{err: errors.New("must not be called")})

	got, err := svc.Search(t.Context(), "aldi cambridge")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 || got[0].ID != aldiCambridge.ID {
		t.Fatalf("ids = %v, want %s first", ids(got), aldiCambridge.ID)
	}

	// A single word must find every store containing it, not only near-identical text.
	got, err = svc.Search(t.Context(), "Aldi")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("search for Aldi = %v, want both Aldi stores", ids(got))
	}

	// A partial postcode is text, not a lookup.
	got, err = svc.Search(t.Context(), "CB1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 || got[0].ID != aldiCambridge.ID {
		t.Fatalf("search for CB1 = %v, want %s first", ids(got), aldiCambridge.ID)
	}
}

func TestSearchRejectsShortAndLongQueries(t *testing.T) {
	t.Parallel()
	svc := stores.NewService(nil, nil)
	for _, q := range []string{"", "a", "  b  ", strings.Repeat("x", 61), "\xff\xfe", "ab\x00", "--", "!!"} {
		if _, err := svc.Search(t.Context(), q); !errors.Is(err, stores.ErrInvalidQuery) {
			t.Errorf("Search(%q) error = %v, want ErrInvalidQuery", q, err)
		}
	}
}

func TestSearchPostcodeErrorsMapToStatus(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	tests := []struct {
		err    error
		status int
		code   string
	}{
		{postcodes.ErrNotFound, http.StatusNotFound, "postcode_not_found"},
		{postcodes.ErrUnavailable, http.StatusServiceUnavailable, "lookup_unavailable"},
	}
	for _, tt := range tests {
		rec := serve(t, stores.NewService(pool, &fakePostcodes{err: tt.err}), "/v1/stores/search?q=CB1+2AB")
		var body struct {
			Error struct{ Code string } `json:"error"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if rec.Code != tt.status || body.Error.Code != tt.code {
			t.Errorf("%v: %d %q, want %d %q", tt.err, rec.Code, body.Error.Code, tt.status, tt.code)
		}
	}
	rec := serve(t, stores.NewService(pool, nil), "/v1/stores/search?q=a")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"invalid_query"`) {
		t.Errorf("short query: %d %s", rec.Code, rec.Body)
	}
}

func TestSearchJSON(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	insertStore(t, pool, fixedStore(), true)
	rec := serve(t, stores.NewService(pool, nil), "/v1/stores/search?q=aldi")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	golden(t, "search.golden.json", rec.Body.Bytes())
}

func TestSearchFailuresNeverLogTheQuery(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	svc := stores.NewService(pool, nil)
	pool.Close()

	var logs bytes.Buffer
	mux := http.NewServeMux()
	stores.Register(mux, svc, slog.New(slog.NewJSONHandler(&logs, nil)))
	for _, q := range []string{"secretword", "CB1+2AB"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/stores/search?q="+q, nil))
		if rec.Code < 500 {
			t.Errorf("q=%s: status %d, want a 5xx", q, rec.Code)
		}
	}
	if s := strings.ToLower(logs.String()); strings.Contains(s, "secretword") || strings.Contains(s, "cb1") {
		t.Fatalf("log contains the query: %s", logs.String())
	}
}

func TestSearchIsNotPubliclyCached(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	rec := serve(t, stores.NewService(pool, &fakePostcodes{lat: 52.2, lng: 0.13}), "/v1/stores/search?q=CB1+2AB")
	if got := rec.Header().Get("Cache-Control"); got != "private, max-age=3600" {
		t.Fatalf("Cache-Control = %q, want private", got)
	}
}
