// Package server wires up the HTTP routes and middleware for the API.
package server

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SporadicLemon/aisles-api/internal/devices"
	"github.com/SporadicLemon/aisles-api/internal/layouts"
	"github.com/SporadicLemon/aisles-api/internal/platform/httpjson"
	"github.com/SporadicLemon/aisles-api/internal/platform/middleware"
	"github.com/SporadicLemon/aisles-api/internal/platform/observability"
	"github.com/SporadicLemon/aisles-api/internal/stores"
	"github.com/SporadicLemon/aisles-api/internal/trips"
)

// maxBody is the largest request body accepted. A trip is well under 2 KB.
const maxBody = 64 << 10

// Deps is everything the router needs. Nil services leave their routes out.
type Deps struct {
	Version string
	Logger  *slog.Logger
	Pool    *pgxpool.Pool // nil: /readyz reports 503
	Stores  *stores.Service
	Layouts *layouts.Service
	Devices *devices.Service
	Trips   *trips.Service // needs Devices
	// DeviceIssueLimiter limits POST /v1/devices per IP on top of Limiter. Required with Devices.
	DeviceIssueLimiter *middleware.IPLimiter
	Limiter            *middleware.IPLimiter
	TrustedProxyHops   int
	CORSAllowOrigin    string // empty: no CORS headers
}

// NewRouter returns the root HTTP handler.
func NewRouter(d Deps) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpjson.Write(w, http.StatusOK, map[string]string{"status": "ok", "version": d.Version})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if d.Pool == nil {
			httpjson.Error(w, http.StatusServiceUnavailable, "not_ready", "No database.")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := d.Pool.Ping(ctx); err != nil {
			d.Logger.WarnContext(r.Context(), "readiness check failed", slog.String("error", err.Error()))
			httpjson.Error(w, http.StatusServiceUnavailable, "not_ready", "The database is unreachable.")
			return
		}
		httpjson.Write(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	if d.Stores != nil {
		stores.Register(mux, d.Stores, d.Logger)
	}
	if d.Layouts != nil {
		layouts.Register(mux, d.Layouts, d.Logger)
	}
	if d.Devices != nil {
		devices.Register(mux, d.Devices, d.DeviceIssueLimiter, d.TrustedProxyHops, d.Logger)
		if d.Trips != nil {
			trips.Register(mux, d.Trips, d.Devices, d.Logger)
		}
	}

	return middleware.Chain(jsonErrors(mux),
		middleware.RequestID(),
		middleware.Logging(d.Logger),
		middleware.Recover(d.Logger),
		// Inside Recover: Sentry records the panic and re-panics, then Recover writes the
		// JSON 500. A no-op unless observability.Init ran with a DSN.
		observability.Middleware(),
		middleware.SecurityHeaders(),
		middleware.CORS(d.CORSAllowOrigin),
		middleware.LimitBody(maxBody),
		exceptLiveness(middleware.RateLimit(d.Limiter, d.TrustedProxyHops, d.Logger)),
	)
}

// exceptLiveness skips mw for /healthz, which does no work, so probes are never rate
// limited. /readyz is limited like everything else because it pings the database.
func exceptLiveness(mw middleware.Middleware) middleware.Middleware {
	return func(next http.Handler) http.Handler {
		limited := mw(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/healthz" {
				next.ServeHTTP(w, r)
				return
			}
			limited.ServeHTTP(w, r)
		})
	}
}

// jsonErrors turns ServeMux's plain-text 404 and 405 replies into the API's JSON errors.
// Handlers' own JSON 404s pass through untouched.
func jsonErrors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(&plainErrorWriter{ResponseWriter: w}, r)
	})
}

type plainErrorWriter struct {
	http.ResponseWriter
	swallow bool
}

func (p *plainErrorWriter) WriteHeader(code int) {
	if (code == http.StatusNotFound || code == http.StatusMethodNotAllowed) &&
		!strings.HasPrefix(p.Header().Get("Content-Type"), "application/json") {
		p.swallow = true
		if code == http.StatusNotFound {
			httpjson.Error(p.ResponseWriter, code, "not_found", "There's nothing here.")
		} else {
			httpjson.Error(p.ResponseWriter, code, "method_not_allowed", "That method isn't allowed here.")
		}
		return
	}
	p.ResponseWriter.WriteHeader(code)
}

func (p *plainErrorWriter) Write(b []byte) (int, error) {
	if p.swallow {
		return len(b), nil
	}
	return p.ResponseWriter.Write(b) //nolint:wrapcheck // pass the writer's error through unchanged
}

func (p *plainErrorWriter) Unwrap() http.ResponseWriter { return p.ResponseWriter }
