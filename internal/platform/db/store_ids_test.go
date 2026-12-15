package db_test

import (
	"os"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/SporadicLemon/aisles-api/internal/importer"
	"github.com/SporadicLemon/aisles-api/internal/platform/dbtest"
)

// TestMigrationRewritesStoreIDsAsUUIDv5 rolls a database back to before migration 3, adds a
// store with an old "st_" id and a store-scoped layout for it, and migrates up again. Both
// must end up with the id the importer now gives that OpenStreetMap ref.
func TestMigrationRewritesStoreIDsAsUUIDv5(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	ctx := t.Context()

	conn := stdlib.OpenDB(*pool.Config().ConnConfig)
	t.Cleanup(func() { _ = conn.Close() })
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 2); err != nil {
		t.Fatalf("down to 2: %v", err)
	}

	if _, err := pool.Exec(ctx, `INSERT INTO store (id, chain_id, format, name, location, osm_ref, seen_at)
		VALUES ('st_aaaaaaaaaaaa', 'aldi', 'supermarket', 'Aldi',
		        ST_SetSRID(ST_MakePoint(0.12, 52.2), 4326)::geography, 'node/21591550', now())`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO layout (scope, scope_id, ordering)
		VALUES ('store', 'st_aaaaaaaaaaaa', '{produce}'), ('chain', 'aldi', '{produce}')`); err != nil {
		t.Fatal(err)
	}

	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("up: %v", err)
	}

	want := importer.StoreID("node/21591550")
	var storeID, layoutID, chainLayoutID string
	if err := pool.QueryRow(ctx, "SELECT id FROM store").Scan(&storeID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT scope_id FROM layout WHERE scope = 'store'").Scan(&layoutID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT scope_id FROM layout WHERE scope = 'chain' AND scope_id = 'aldi' AND ordering = '{produce}'").Scan(&chainLayoutID); err != nil {
		t.Fatal(err)
	}
	if storeID != want || layoutID != want || chainLayoutID != "aldi" {
		t.Fatalf("store id %q, store layout %q, chain layout %q; want %q, %q, aldi", storeID, layoutID, chainLayoutID, want, want)
	}
}

// TestSeedKeepsAHandAddedChainLayout: a chain layout already in the database when the seed
// migration runs is left alone, and going down removes only the seed's own rows.
func TestSeedKeepsAHandAddedChainLayout(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	ctx := t.Context()
	conn := stdlib.OpenDB(*pool.Config().ConnConfig)
	t.Cleanup(func() { _ = conn.Close() })
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 3); err != nil {
		t.Fatalf("down to 3: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO layout (scope, scope_id, ordering) VALUES ('chain', 'aldi', '{produce}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(ctx, 4); err != nil {
		t.Fatalf("up: %v", err)
	}
	var aldi []string
	var lidl int
	if err := pool.QueryRow(ctx, "SELECT ordering FROM layout WHERE scope = 'chain' AND scope_id = 'aldi'").Scan(&aldi); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM layout WHERE scope = 'chain' AND scope_id = 'lidl'").Scan(&lidl); err != nil {
		t.Fatal(err)
	}
	if len(aldi) != 1 || aldi[0] != "produce" || lidl != 1 {
		t.Fatalf("aldi = %v, lidl rows = %d; want the hand-added aldi and the lidl seed", aldi, lidl)
	}
	if _, err := provider.DownTo(ctx, 3); err != nil {
		t.Fatalf("down to 3: %v", err)
	}
	var left []string
	rows, err := pool.Query(ctx, "SELECT scope_id FROM layout WHERE scope = 'chain' ORDER BY scope_id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		left = append(left, id)
	}
	if len(left) != 1 || left[0] != "aldi" {
		t.Fatalf("chain layouts after down = %v, want only the hand-added aldi", left)
	}
}
