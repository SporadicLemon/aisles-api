package stores

import (
	"errors"
	"net/http"

	"github.com/SporadicLemon/aisles-api/internal/platform/httpjson"
)

// Register adds the store routes to mux.
func Register(mux *http.ServeMux, s *Service) {
	mux.HandleFunc("GET /v1/stores", s.handleInCell)
	mux.HandleFunc("GET /v1/stores/{id}", s.handleGet)
}

type storesResponse struct {
	Stores      []Store `json:"stores"`
	Attribution string  `json:"attribution"`
}

type storeResponse struct {
	Store       Store  `json:"store"`
	Attribution string `json:"attribution"`
}

func (s *Service) handleInCell(w http.ResponseWriter, r *http.Request) {
	found, err := s.InCell(r.Context(), r.URL.Query().Get("cell"))
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=3600")
	httpjson.Write(w, http.StatusOK, storesResponse{Stores: found, Attribution: Attribution})
}

func (s *Service) handleGet(w http.ResponseWriter, r *http.Request) {
	store, err := s.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=3600")
	httpjson.Write(w, http.StatusOK, storeResponse{Store: store, Attribution: Attribution})
}

// writeError maps service errors to the API's error responses. Anything unexpected is a
// 500 that hides the cause from the client; the caller's logs and Recover see the rest.
func writeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrInvalidCell):
		httpjson.Error(w, http.StatusBadRequest, "invalid_cell", "cell must be a 5-character geohash.")
	case errors.Is(err, ErrInvalidID):
		httpjson.Error(w, http.StatusBadRequest, "invalid_id", "That isn't a store id.")
	case errors.Is(err, ErrInvalidQuery):
		httpjson.Error(w, http.StatusBadRequest, "invalid_query", "Search for 2 to 64 characters.")
	case errors.Is(err, ErrNotFound):
		httpjson.Error(w, http.StatusNotFound, "store_not_found", "No store has that id.")
	default:
		httpjson.Error(w, http.StatusInternalServerError, "internal_error", "Something went wrong.")
	}
}
