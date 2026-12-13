package postcodes_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SporadicLemon/aisles-api/internal/postcodes"
)

func server(t *testing.T, h http.HandlerFunc) *postcodes.Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return postcodes.New(srv.URL, nil)
}

func TestLookupFound(t *testing.T) {
	t.Parallel()
	var gotPath, gotQuery string
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery = r.URL.EscapedPath(), r.URL.RawQuery
		_, _ = w.Write([]byte(`{"status":200,"result":{"postcode":"CB1 2AB","latitude":52.2001,"longitude":0.1302}}`))
	})
	lat, lng, err := c.Lookup(t.Context(), "CB1 2AB")
	if err != nil {
		t.Fatal(err)
	}
	if lat != 52.2001 || lng != 0.1302 {
		t.Errorf("got %v, %v", lat, lng)
	}
	if gotPath != "/postcodes/CB1%202AB" || gotQuery != "" {
		t.Errorf("request = %q ? %q", gotPath, gotQuery)
	}
}

func TestLookupNotFound(t *testing.T) {
	t.Parallel()
	c := server(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"status":404,"error":"Postcode not found"}`))
	})
	if _, _, err := c.Lookup(t.Context(), "ZZ9 9ZZ"); !errors.Is(err, postcodes.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestLookupWithoutCoordinatesIsNotFound(t *testing.T) {
	t.Parallel()
	c := server(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":200,"result":{"postcode":"GY1 1AA","latitude":null,"longitude":null}}`))
	})
	if _, _, err := c.Lookup(t.Context(), "GY1 1AA"); !errors.Is(err, postcodes.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestLookupServerErrorIsUnavailable(t *testing.T) {
	t.Parallel()
	for _, h := range []http.HandlerFunc{
		func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) },
		func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`not json`)) },
	} {
		if _, _, err := server(t, h).Lookup(t.Context(), "CB1 2AB"); !errors.Is(err, postcodes.ErrUnavailable) {
			t.Errorf("err = %v, want ErrUnavailable", err)
		}
	}
}

func TestLookupTimesOut(t *testing.T) {
	t.Parallel()
	c := server(t, func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(4 * time.Second):
		case <-r.Context().Done():
		}
	})
	start := time.Now()
	_, _, err := c.Lookup(t.Context(), "CB1 2AB")
	if !errors.Is(err, postcodes.ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
	if d := time.Since(start); d > 3500*time.Millisecond {
		t.Fatalf("took %v", d)
	}
}

func TestNormalise(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in   string
		want string
		ok   bool
	}{
		{"cb12ab", "CB1 2AB", true},
		{" SW1A 1AA ", "SW1A 1AA", true},
		{"m11ae", "M1 1AE", true},
		{"EC1A  1BB", "", false},
		{"tesco", "", false},
		{"CB1", "", false},
		{"", "", false},
	}
	for _, tt := range tests {
		got, ok := postcodes.Normalise(tt.in)
		if got != tt.want || ok != tt.ok {
			t.Errorf("Normalise(%q) = %q, %v; want %q, %v", tt.in, got, ok, tt.want, tt.ok)
		}
	}
}

func TestLookupErrorsDoNotContainThePostcode(t *testing.T) {
	t.Parallel()
	c := postcodes.New("http://127.0.0.1:1", nil) // nothing listens on port 1
	_, _, err := c.Lookup(t.Context(), "CB1 2AB")
	if !errors.Is(err, postcodes.ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
	if msg := err.Error(); strings.Contains(msg, "CB1") || strings.Contains(msg, "2AB") {
		t.Fatalf("error contains the postcode: %q", msg)
	}
}
