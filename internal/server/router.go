// Package server wires up the HTTP routes for the API.
package server

import (
	"net/http"

	"github.com/SporadicLemon/aisles-api/internal/platform/httpjson"
)

// NewRouter returns the root HTTP handler.
func NewRouter(version string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpjson.Write(w, http.StatusOK, map[string]string{"status": "ok", "version": version})
	})
	return mux
}
