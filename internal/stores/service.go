package stores

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mmcloughlin/geohash"

	"github.com/SporadicLemon/aisles-api/internal/platform/db/dbgen"
	"github.com/SporadicLemon/aisles-api/internal/postcodes"
)

const geohashAlphabet = "0123456789bcdefghjkmnpqrstuvwxyz"

// idPattern is a lower-case, hyphenated UUIDv5 (RFC 9562 variant), as importer.StoreID makes.
var idPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-5[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// ValidID reports whether id has the shape of a store id. It doesn't check the store exists.
func ValidID(id string) bool { return idPattern.MatchString(id) }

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
	return fromRows(rows, func(r dbgen.StoresInBoxRow) row { return row(r) }), nil
}

// Search finds up to 20 stores. A full UK postcode is looked up and gives the nearest stores
// within 10 km; anything else is matched against store names, towns and postcodes.
func (s *Service) Search(ctx context.Context, q string) ([]Store, error) {
	q = strings.TrimSpace(q)
	if !validQuery(q) {
		return nil, ErrInvalidQuery
	}
	if pc, ok := postcodes.Normalise(q); ok {
		if s.postcodes == nil {
			return nil, postcodes.ErrUnavailable
		}
		lat, lng, err := s.postcodes.Lookup(ctx, pc)
		if err != nil {
			return nil, fmt.Errorf("look up postcode: %w", err)
		}
		rows, err := s.q.StoresNear(ctx, dbgen.StoresNearParams{Lat: lat, Lng: lng})
		if err != nil {
			return nil, fmt.Errorf("stores near postcode: %w", err)
		}
		return fromRows(rows, func(r dbgen.StoresNearRow) row { return row(r) }), nil
	}
	rows, err := s.q.StoresSearch(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("search stores: %w", err)
	}
	return fromRows(rows, func(r dbgen.StoresSearchRow) row { return row(r) }), nil
}

// row is the shape every store query returns; sqlc makes one identical type per query.
type row dbgen.StoresInBoxRow

func (r row) store() Store {
	return Store{
		ID: r.ID, ChainID: r.ChainID, ChainName: r.ChainName, Format: r.Format, Name: r.Name,
		Locality: text(r.Locality), Postcode: text(r.Postcode), Lat: r.Lat, Lng: r.Lng,
	}
}

func fromRows[T any](rows []T, conv func(T) row) []Store {
	out := make([]Store, 0, len(rows))
	for _, r := range rows {
		out = append(out, conv(r).store())
	}
	return out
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
	return row(r).store(), nil
}

// validQuery accepts 2 to 60 characters of valid UTF-8 with at least one letter or digit
// and no NUL. Anything else would only reach Postgres to fail or to scan the whole index.
func validQuery(q string) bool {
	if n := utf8.RuneCountInString(q); n < 2 || n > 60 || !utf8.ValidString(q) || strings.ContainsRune(q, 0) {
		return false
	}
	return strings.IndexFunc(q, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) >= 0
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
