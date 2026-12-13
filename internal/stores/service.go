package stores

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mmcloughlin/geohash"

	"github.com/SporadicLemon/aisles-api/internal/platform/db/dbgen"
)

const geohashAlphabet = "0123456789bcdefghjkmnpqrstuvwxyz"

var idPattern = regexp.MustCompile(`^st_[a-z2-7]{12}$`)

// Service reads stores from Postgres.
type Service struct {
	q         *dbgen.Queries
	postcodes PostcodeLookup
}

// NewService returns a Service. pool may be nil in tests that only exercise validation.
func NewService(pool *pgxpool.Pool, pc PostcodeLookup) *Service {
	s := &Service{postcodes: pc}
	if pool != nil {
		s.q = dbgen.New(pool)
	}
	return s
}

// InCell returns up to 200 active stores in the cell and its 8 neighbours, nearest to the
// cell's centre first. It never returns a nil slice.
func (s *Service) InCell(ctx context.Context, cell string) ([]Store, error) {
	if !validCell(cell) {
		return nil, ErrInvalidCell
	}
	b := cellBox(cell)
	lat, lng := geohash.DecodeCenter(cell)
	rows, err := s.q.StoresInBox(ctx, dbgen.StoresInBoxParams{
		MinLng: b.MinLng, MinLat: b.MinLat, MaxLng: b.MaxLng, MaxLat: b.MaxLat,
		Lng: lng, Lat: lat,
	})
	if err != nil {
		return nil, fmt.Errorf("stores in cell: %w", err)
	}
	out := make([]Store, 0, len(rows))
	for _, r := range rows {
		out = append(out, Store{
			ID: r.ID, ChainID: r.ChainID, ChainName: r.ChainName, Format: r.Format, Name: r.Name,
			Locality: text(r.Locality), Postcode: text(r.Postcode), Lat: r.Lat, Lng: r.Lng,
		})
	}
	return out, nil
}

// Get returns one active store.
func (s *Service) Get(ctx context.Context, id string) (Store, error) {
	if !idPattern.MatchString(id) {
		return Store{}, ErrInvalidID
	}
	r, err := s.q.StoreByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Store{}, ErrNotFound
	}
	if err != nil {
		return Store{}, fmt.Errorf("store by id: %w", err)
	}
	return Store{
		ID: r.ID, ChainID: r.ChainID, ChainName: r.ChainName, Format: r.Format, Name: r.Name,
		Locality: text(r.Locality), Postcode: text(r.Postcode), Lat: r.Lat, Lng: r.Lng,
	}, nil
}

func validCell(cell string) bool {
	if len(cell) != 5 {
		return false
	}
	for _, c := range cell {
		if !strings.ContainsRune(geohashAlphabet, c) {
			return false
		}
	}
	return true
}

// cellBox is the box around a cell and its 8 neighbours. Neighbours that wrap past ±180°
// longitude or the poles are left out by clamping, which only matters far from the UK.
func cellBox(cell string) geohash.Box {
	b := geohash.BoundingBox(cell)
	w, h := b.MaxLng-b.MinLng, b.MaxLat-b.MinLat
	return geohash.Box{
		MinLat: math.Max(b.MinLat-h, -90),
		MaxLat: math.Min(b.MaxLat+h, 90),
		MinLng: math.Max(b.MinLng-w, -180),
		MaxLng: math.Min(b.MaxLng+w, 180),
	}
}

func text(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	return &t.String
}
