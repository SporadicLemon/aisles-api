package devices

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/SporadicLemon/aisles-api/internal/platform/httpjson"
	"github.com/SporadicLemon/aisles-api/internal/platform/middleware"
	"github.com/SporadicLemon/aisles-api/internal/platform/observability"
)

// issueRetryAfter matches the issue limiter main sets up: one token per IP every 20 minutes.
const issueRetryAfter = "1200"

type issued struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Register adds POST /v1/devices and DELETE /v1/devices/me. issue limits how often one IP
// (IPv6 by /64) may register.
func Register(mux *http.ServeMux, s *Service, issue *middleware.IPLimiter, trustedHops int, l *slog.Logger) {
	mux.HandleFunc("POST /v1/devices", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !issue.Allow(middleware.ClientKey(r, trustedHops)) {
			w.Header().Set("Retry-After", issueRetryAfter)
			httpjson.Error(w, http.StatusTooManyRequests, "rate_limited", "Too many devices registered from here. Try again later.")
			return
		}
		token, expiresAt, err := s.Issue(r.Context())
		if err != nil {
			l.ErrorContext(r.Context(), "device issue failed", slog.String("error", err.Error()))
			observability.CaptureError(r.Context(), err)
			httpjson.Error(w, http.StatusInternalServerError, "internal_error", "Something went wrong.")
			return
		}
		httpjson.Write(w, http.StatusCreated, issued{Token: token, ExpiresAt: expiresAt})
	})
	mux.Handle("DELETE /v1/devices/me", Authenticate(s, l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hash, _ := HashFrom(r.Context())
		if err := s.Delete(r.Context(), hash); err != nil {
			l.ErrorContext(r.Context(), "device delete failed", slog.String("error", err.Error()))
			observability.CaptureError(r.Context(), err)
			httpjson.Error(w, http.StatusInternalServerError, "internal_error", "Something went wrong.")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})))
}
