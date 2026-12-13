package stores

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/SporadicLemon/aisles-api/internal/platform/httpjson"
	"github.com/SporadicLemon/aisles-api/internal/platform/observability"
	"github.com/SporadicLemon/aisles-api/internal/postcodes"
)

// Register adds the store routes to mux. Unexpected errors are logged to l.
func Register(mux *http.ServeMux, s *Service, l *slog.Logger) {
	h := handler{svc: s, log: l}
	mux.HandleFunc("GET /v1/stores", h.inCell)
	mux.HandleFunc("GET /v1/stores/search", h.search)
	mux.HandleFunc("GET /v1/stores/{id}", h.get)
}

type handler struct {
	svc *Service
	log *slog.Logger
}

type storesResponse struct {
	Stores      []Store `json:"stores"`
	Attribution string  `json:"attribution"`
}

type storeResponse struct {
	Store       Store  `json:"store"`
	Attribution string `json:"attribution"`
}

func (h handler) inCell(w http.ResponseWriter, r *http.Request) {
	found, err := h.svc.InCell(r.Context(), r.URL.Query().Get("cell"))
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	// The URL holds a (coarse) location, so only the phone may cache it.
	w.Header().Set("Cache-Control", "private, max-age=3600")
	httpjson.Write(w, http.StatusOK, storesResponse{Stores: found, Attribution: Attribution})
}

func (h handler) search(w http.ResponseWriter, r *http.Request) {
	found, err := h.svc.Search(r.Context(), r.URL.Query().Get("q"))
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	// The URL can hold a postcode, so only the phone may cache it, never a shared cache.
	w.Header().Set("Cache-Control", "private, max-age=3600")
	httpjson.Write(w, http.StatusOK, storesResponse{Stores: found, Attribution: Attribution})
}

func (h handler) get(w http.ResponseWriter, r *http.Request) {
	store, err := h.svc.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=3600")
	httpjson.Write(w, http.StatusOK, storeResponse{Store: store, Attribution: Attribution})
}

// writeError maps service errors to the API's error responses. Anything unexpected is
// logged with its cause (but never the query string, which holds a location) and sent as
// a 500 that hides the cause from the client.
func (h handler) writeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrInvalidCell):
		httpjson.Error(w, http.StatusBadRequest, "invalid_cell", "cell must be a 5-character geohash.")
	case errors.Is(err, ErrInvalidID):
		httpjson.Error(w, http.StatusBadRequest, "invalid_id", "That isn't a store id.")
	case errors.Is(err, ErrInvalidQuery):
		httpjson.Error(w, http.StatusBadRequest, "invalid_query", "Search for 2 to 60 characters.")
	case errors.Is(err, postcodes.ErrNotFound):
		httpjson.Error(w, http.StatusNotFound, "postcode_not_found", "We couldn't find that postcode.")
	case errors.Is(err, postcodes.ErrUnavailable):
		h.log.WarnContext(r.Context(), "postcode lookup failed", slog.String("error", err.Error()))
		httpjson.Error(w, http.StatusServiceUnavailable, "lookup_unavailable", "Postcode search is unavailable. Try a town or store name.")
	case errors.Is(err, ErrNotFound):
		httpjson.Error(w, http.StatusNotFound, "store_not_found", "No store has that id.")
	default:
		h.log.ErrorContext(r.Context(), "store request failed",
			slog.String("path", r.URL.Path), slog.String("error", err.Error()))
		observability.CaptureError(r.Context(), err)
		httpjson.Error(w, http.StatusInternalServerError, "internal_error", "Something went wrong.")
	}
}
