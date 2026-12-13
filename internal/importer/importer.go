package importer

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SporadicLemon/aisles-api/internal/catalog"
	"github.com/SporadicLemon/aisles-api/internal/platform/db/dbgen"
)

// minShare is the share of currently active stores an import must contain before stores
// missing from it are deactivated. Fewer means the response was probably incomplete.
const minShare = 0.8

// Result reports what an import did.
type Result struct {
	Fetched     int  `json:"fetched"`
	Kept        int  `json:"kept"`
	Upserted    int  `json:"upserted"`
	Deactivated int  `json:"deactivated"`
	Skipped     bool `json:"skipped_deactivation"`
}

type fetcher interface {
	Fetch(ctx context.Context, query string) (io.ReadCloser, error)
}

// Run fetches every UK store from f and writes them in one transaction: it upserts each by
// OpenStreetMap ref, then deactivates stores this import didn't see, unless the import
// holds under 80% of the stores active before it (Skipped is then true). Nothing is
// written if fetching or parsing fails.
func Run(ctx context.Context, pool *pgxpool.Pool, f fetcher, now func() time.Time) (Result, error) {
	body, err := f.Fetch(ctx, Query(catalog.WikidataIDs()))
	if err != nil {
		return Result{}, fmt.Errorf("fetch stores: %w", err)
	}
	els, err := Parse(body)
	_ = body.Close()
	if err != nil {
		return Result{}, err
	}
	candidates := Classify(els)
	res := Result{Fetched: len(els), Kept: len(candidates)}
	at := pgtype.Timestamptz{Time: now(), Valid: true}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return res, fmt.Errorf("begin import: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // a no-op after Commit
	q := dbgen.New(tx)
	if err := q.LockImport(ctx); err != nil {
		return res, fmt.Errorf("lock import: %w", err)
	}
	before, err := q.CountActiveStores(ctx)
	if err != nil {
		return res, fmt.Errorf("count active stores: %w", err)
	}

	params := make([]dbgen.UpsertStoreParams, 0, len(candidates))
	for _, c := range candidates {
		params = append(params, dbgen.UpsertStoreParams{
			ID: StoreID(c.Ref), ChainID: c.ChainID, Format: c.Format, Name: c.Name,
			Locality: optText(c.Locality), Postcode: optText(c.Postcode),
			Lng: c.Lng, Lat: c.Lat, OsmRef: c.Ref, Now: at,
		})
	}
	var upsertErr error
	q.UpsertStore(ctx, params).Exec(func(_ int, err error) {
		if err == nil {
			res.Upserted++
		} else if upsertErr == nil {
			upsertErr = err
		}
	})
	if upsertErr != nil {
		return res, fmt.Errorf("upsert stores: %w", upsertErr)
	}

	if float64(res.Kept) >= minShare*float64(before) {
		n, err := q.DeactivateUnseen(ctx, at)
		if err != nil {
			return res, fmt.Errorf("deactivate unseen stores: %w", err)
		}
		res.Deactivated = int(n)
	} else {
		res.Skipped = true
	}
	if err := tx.Commit(ctx); err != nil {
		return res, fmt.Errorf("commit import: %w", err)
	}
	return res, nil
}

func optText(s *string) pgtype.Text {
	if s == nil {
		return pgtype.Text{}
	}
	return pgtype.Text{String: *s, Valid: true}
}
