package trips

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"

	"github.com/SporadicLemon/aisles-api/internal/devices"
	"github.com/SporadicLemon/aisles-api/internal/platform/httpjson"
	"github.com/SporadicLemon/aisles-api/internal/platform/observability"
	"github.com/SporadicLemon/aisles-api/internal/stores"
)

// Register adds POST /v1/trips, for devices with a token from d. The body is never logged.
func Register(mux *http.ServeMux, s *Service, d *devices.Service, l *slog.Logger) {
	mux.Handle("POST /v1/trips", devices.Authenticate(d, l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var t Trip
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&t); err != nil {
			if tooLarge(err) {
				httpjson.Error(w, http.StatusRequestEntityTooLarge, "invalid_trip", "The trip is too large.")
				return
			}
			httpjson.Error(w, http.StatusBadRequest, "invalid_trip", "The body must be one trip as JSON, with only store_id, client_version and steps.")
			return
		}
		if _, err := dec.Token(); !errors.Is(err, io.EOF) {
			httpjson.Error(w, http.StatusBadRequest, "invalid_trip", "The body must be one trip as JSON.")
			return
		}
		hash, _ := devices.HashFrom(r.Context())
		err := s.Record(r.Context(), hash, t)
		var invalid *InvalidError
		switch {
		case err == nil:
			httpjson.Write(w, http.StatusAccepted, map[string]string{"status": "accepted"})
		case errors.As(err, &invalid):
			httpjson.Error(w, http.StatusBadRequest, "invalid_trip", invalid.Reason)
		case errors.Is(err, stores.ErrNotFound):
			httpjson.Error(w, http.StatusNotFound, "store_not_found", "No store has that id.")
		case errors.Is(err, ErrAlreadyRecorded):
			httpjson.Error(w, http.StatusConflict, "trip_already_recorded", "This device already sent a trip for this store today.")
		case errors.Is(err, devices.ErrInvalidToken):
			w.Header().Set("WWW-Authenticate", `Bearer realm="aisles"`)
			httpjson.Error(w, http.StatusUnauthorized, "invalid_token", "Register this device again: the token is missing, unknown or expired.")
		case errors.Is(err, ErrDailyLimit):
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(s.UntilNextDay().Seconds()))))
			httpjson.Error(w, http.StatusTooManyRequests, "rate_limited", "This device has sent enough trips for today.")
		default:
			l.ErrorContext(r.Context(), "trip upload failed", slog.String("error", err.Error()))
			observability.CaptureError(r.Context(), err)
			httpjson.Error(w, http.StatusInternalServerError, "internal_error", "Something went wrong.")
		}
	})))
}

func tooLarge(err error) bool {
	var mbe *http.MaxBytesError
	return errors.As(err, &mbe)
}
