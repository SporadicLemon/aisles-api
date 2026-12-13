package importer_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SporadicLemon/aisles-api/internal/importer"
)

func TestFetchRetriesBusyServer(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("User-Agent") == "" {
			t.Errorf("request %s with User-Agent %q", r.Method, r.Header.Get("User-Agent"))
		}
		switch calls.Add(1) {
		case 1:
			w.WriteHeader(http.StatusBadGateway)
		case 2:
			w.WriteHeader(http.StatusTooManyRequests)
		default:
			_, _ = w.Write([]byte(`{"elements":[]}`))
		}
	}))
	t.Cleanup(srv.Close)

	o := importer.NewOverpass(srv.URL, nil).WithBackoff(time.Millisecond)
	body, err := o.Fetch(t.Context(), "query")
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	if b, _ := io.ReadAll(body); string(b) != `{"elements":[]}` || calls.Load() != 3 {
		t.Fatalf("body %q after %d calls", b, calls.Load())
	}
}

func TestFetchGivesUpAfterThreeAttemptsAndNeverRetries400(t *testing.T) {
	t.Parallel()
	for status, want := range map[int]int32{http.StatusGatewayTimeout: 3, http.StatusBadRequest: 1} {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			w.WriteHeader(status)
		}))
		_, err := importer.NewOverpass(srv.URL, nil).WithBackoff(time.Millisecond).Fetch(t.Context(), "query")
		srv.Close()
		if err == nil || calls.Load() != want {
			t.Errorf("status %d: err %v after %d calls, want %d calls", status, err, calls.Load(), want)
		}
	}
}
