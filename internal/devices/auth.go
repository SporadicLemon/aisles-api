package devices

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/SporadicLemon/aisles-api/internal/platform/httpjson"
	"github.com/SporadicLemon/aisles-api/internal/platform/observability"
)

type ctxKey struct{}

// Authenticate lets a request through only with a live token in
// "Authorization: Bearer <token>", and puts the device's hash in its context. Anything else
// gets 401 invalid_token. The token is never logged.
func Authenticate(s *Service, l *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			unauthorised(w)
			return
		}
		hash, err := s.Lookup(r.Context(), token)
		switch {
		case errors.Is(err, ErrInvalidToken):
			unauthorised(w)
			return
		case err != nil:
			l.ErrorContext(r.Context(), "device lookup failed", slog.String("error", err.Error()))
			observability.CaptureError(r.Context(), err)
			httpjson.Error(w, http.StatusInternalServerError, "internal_error", "Something went wrong.")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, hash)))
	})
}

// HashFrom returns the authenticated device's hash.
func HashFrom(ctx context.Context) ([]byte, bool) {
	h, ok := ctx.Value(ctxKey{}).([]byte)
	return h, ok
}

func unauthorised(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="aisles"`)
	httpjson.Error(w, http.StatusUnauthorized, "invalid_token", "Register this device again: the token is missing, unknown or expired.")
}
