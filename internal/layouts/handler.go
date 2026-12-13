package layouts

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/SporadicLemon/aisles-api/internal/platform/httpjson"
	"github.com/SporadicLemon/aisles-api/internal/platform/observability"
	"github.com/SporadicLemon/aisles-api/internal/stores"
)

// Register adds GET /v1/layouts/{storeId} to mux. Unexpected errors are logged to l.
func Register(mux *http.ServeMux, s *Service, l *slog.Logger) {
	mux.HandleFunc("GET /v1/layouts/{storeId}", func(w http.ResponseWriter, r *http.Request) {
		layout, err := s.ForStore(r.Context(), r.PathValue("storeId"))
		switch {
		case errors.Is(err, stores.ErrInvalidID):
			httpjson.Error(w, http.StatusBadRequest, "invalid_id", "That isn't a store id.")
			return
		case errors.Is(err, stores.ErrNotFound):
			httpjson.Error(w, http.StatusNotFound, "store_not_found", "No store has that id.")
			return
		case err != nil:
			l.ErrorContext(r.Context(), "layout request failed",
				slog.String("path", r.URL.Path), slog.String("error", err.Error()))
			observability.CaptureError(r.Context(), err)
			httpjson.Error(w, http.StatusInternalServerError, "internal_error", "Something went wrong.")
			return
		}

		etag := layout.ETag()
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", "public, max-age=86400")
		if matches(r.Header.Values("If-None-Match"), etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		httpjson.Write(w, http.StatusOK, layout)
	})
}

// matches reports whether an If-None-Match header lists etag. GET uses weak comparison
// (RFC 9110 §13.1.2), so a W/ prefix is ignored, and * matches anything.
func matches(headers []string, etag string) bool {
	for _, h := range headers {
		for tag := range strings.SplitSeq(h, ",") {
			tag = strings.TrimPrefix(strings.TrimSpace(tag), "W/")
			if tag == "*" || tag == etag {
				return true
			}
		}
	}
	return false
}
