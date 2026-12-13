package httpjson_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SporadicLemon/aisles-api/internal/platform/httpjson"
)

func TestErrorShape(t *testing.T) {
	t.Parallel()
	rec := httptest.NewRecorder()
	httpjson.Error(rec, http.StatusBadRequest, "x", "Y.")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q", got)
	}
	if got, want := rec.Body.String(), `{"error":{"code":"x","message":"Y."}}`+"\n"; got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
}
