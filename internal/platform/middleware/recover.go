package middleware

import (
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"

	"github.com/SporadicLemon/aisles-api/internal/platform/httpjson"
)

// Recover turns a panic into a 500 internal_error and logs it with the stack. The panic
// value is never sent to the client.
func Recover(l *slog.Logger) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tw := &startedWriter{ResponseWriter: w}
			defer func() {
				if v := recover(); v != nil {
					handlePanic(l, tw, r, v)
				}
			}()
			next.ServeHTTP(tw, r)
		})
	}
}

// startedWriter remembers whether the response has begun.
type startedWriter struct {
	http.ResponseWriter
	started bool
}

func (s *startedWriter) WriteHeader(code int) {
	if code >= http.StatusOK {
		s.started = true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *startedWriter) Write(b []byte) (int, error) {
	s.started = true
	return s.ResponseWriter.Write(b) //nolint:wrapcheck // pass the writer's error through unchanged
}

func (s *startedWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func handlePanic(l *slog.Logger, w *startedWriter, r *http.Request, v any) {
	if v == http.ErrAbortHandler { //nolint:errorlint // net/http compares this sentinel the same way
		panic(v)
	}
	l.ErrorContext(r.Context(), "panic",
		slog.String("panic", fmt.Sprint(v)),
		slog.String("stack", string(debug.Stack())),
		slog.String("request_id", RequestIDFrom(r.Context())))
	if w.started {
		// The client already has a status and part of a body; adding an error body would
		// corrupt it. Abort so the server drops the connection instead.
		panic(http.ErrAbortHandler)
	}
	httpjson.Error(w, http.StatusInternalServerError, "internal_error", "Something went wrong.")
}
