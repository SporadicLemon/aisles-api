// Package layouts serves the walking order of categories for a store.
package layouts

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SporadicLemon/aisles-api/internal/platform/db/dbgen"
	"github.com/SporadicLemon/aisles-api/internal/stores"
)

// errNoLayout means even the national layout is missing, which the seed migration prevents.
var errNoLayout = errors.New("no layout found, not even the national default")

// storeGetter is the part of stores.Service this package needs.
type storeGetter interface {
	Get(ctx context.Context, id string) (stores.Store, error)
}

// Layout is the order of category ids for a store, and where it came from. Field order is
// the JSON order.
type Layout struct {
	StoreID    string   `json:"store_id"`
	Scope      string   `json:"scope"`
	ScopeID    string   `json:"scope_id"`
	Ordering   []string `json:"ordering"`
	Confidence *float32 `json:"confidence"`
	SampleSize int      `json:"sample_size"`
	Version    int      `json:"version"`
}

// ETag identifies this version of the layout. It is strong and quoted.
func (l Layout) ETag() string {
	return `"` + l.Scope + ":" + l.ScopeID + ":" + strconv.Itoa(l.Version) + `"`
}

// Service picks the best layout for a store.
type Service struct {
	q      *dbgen.Queries
	stores storeGetter
}

// NewService returns a Service.
func NewService(pool *pgxpool.Pool, s storeGetter) *Service {
	return &Service{q: dbgen.New(pool), stores: s}
}

// ForStore returns the most specific layout for the store: its own, then its chain and
// format, then its chain, then the national default. Unknown or invalid store ids give the
// stores package's errors.
func (s *Service) ForStore(ctx context.Context, storeID string) (Layout, error) {
	store, err := s.stores.Get(ctx, storeID)
	if err != nil {
		return Layout{}, fmt.Errorf("layout store: %w", err)
	}
	r, err := s.q.BestLayout(ctx, dbgen.BestLayoutParams{
		StoreID:     store.ID,
		ChainFormat: store.ChainID + "/" + store.Format,
		ChainID:     store.ChainID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Layout{}, errNoLayout
	}
	if err != nil {
		return Layout{}, fmt.Errorf("best layout: %w", err)
	}
	l := Layout{
		StoreID: store.ID, Scope: r.Scope, ScopeID: r.ScopeID, Ordering: r.Ordering,
		SampleSize: int(r.SampleSize), Version: int(r.Version),
	}
	if r.Confidence.Valid {
		c := r.Confidence.Float32
		l.Confidence = &c
	}
	return l, nil
}
