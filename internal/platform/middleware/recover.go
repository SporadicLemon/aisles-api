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
			defer func() {
				if v := recover(); v != nil {
					handlePanic(l, w, r, v)
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

func handlePanic(l *slog.Logger, w http.ResponseWriter, r *http.Request, v any) {
	if v == http.ErrAbortHandler { //nolint:errorlint // net/http compares this sentinel the same way
		panic(v)
	}
	l.ErrorContext(r.Context(), "panic",
		slog.String("panic", fmt.Sprint(v)),
		slog.String("stack", string(debug.Stack())),
		slog.String("request_id", RequestIDFrom(r.Context())))
	httpjson.Error(w, http.StatusInternalServerError, "internal_error", "Something went wrong.")
}
