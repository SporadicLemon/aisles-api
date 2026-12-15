package db_test

import (
	"slices"
	"testing"

	"github.com/SporadicLemon/aisles-api/internal/catalog"
	"github.com/SporadicLemon/aisles-api/internal/platform/db"
	"github.com/SporadicLemon/aisles-api/internal/platform/dbtest"
)

func TestMigrationsSeedTheCatalog(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	ctx := t.Context()

	query := func(sql string) []string {
		t.Helper()
		rows, err := pool.Query(ctx, sql)
		if err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			out = append(out, s)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}

	categoryIDs := make([]string, 0, len(catalog.Categories))
	chainIDs := make([]string, 0, len(catalog.Chains))
	for _, c := range catalog.Categories {
		categoryIDs = append(categoryIDs, c.ID)
	}
	for _, c := range catalog.Chains {
		chainIDs = append(chainIDs, c.ID)
	}

	if got := query("SELECT id FROM category ORDER BY default_rank"); !slices.Equal(got, categoryIDs) {
		t.Errorf("categories = %v, want %v", got, categoryIDs)
	}
	if got := query("SELECT id FROM chain ORDER BY id"); !slices.Equal(got, slices.Sorted(slices.Values(chainIDs))) {
		t.Errorf("chains = %v, want %v", got, chainIDs)
	}
	if got := query("SELECT unnest(ordering) FROM layout WHERE scope = 'national' AND scope_id = 'gb'"); !slices.Equal(got, categoryIDs) {
		t.Errorf("national layout = %v, want %v", got, categoryIDs)
	}
	if got := query("SELECT extname FROM pg_extension WHERE extname IN ('postgis', 'pg_trgm') ORDER BY extname"); !slices.Equal(got, []string{"pg_trgm", "postgis"}) {
		t.Errorf("extensions = %v", got)
	}
	for _, c := range catalog.Chains {
		var name string
		if err := pool.QueryRow(ctx, "SELECT name FROM chain WHERE id = $1", c.ID).Scan(&name); err != nil || name != c.Name {
			t.Errorf("chain %s name = %q, %v; want %q", c.ID, name, err, c.Name)
		}
	}
}

func TestMigrateIsIdempotent(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	if err := db.Migrate(t.Context(), pool.Config().ConnString()); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
}

func TestStoreSearchTextIsGenerated(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	ctx := t.Context()
	_, err := pool.Exec(ctx, `INSERT INTO store (id, chain_id, format, name, locality, postcode, location, osm_ref, seen_at)
		VALUES ('ed62b6a5-904c-59c6-99df-6e216267bb78', 'aldi', 'supermarket', 'Aldi', 'Cambridge', 'CB1 2AB',
		        ST_SetSRID(ST_MakePoint(0.12, 52.2), 4326)::geography, 'node/1', now())`)
	if err != nil {
		t.Fatal(err)
	}
	var text string
	if err := pool.QueryRow(ctx, "SELECT search_text FROM store").Scan(&text); err != nil {
		t.Fatal(err)
	}
	if text != "aldi cambridge cb1 2ab" {
		t.Fatalf("search_text = %q", text)
	}
}

func TestOpenSizesThePoolForCloudRun(t *testing.T) {
	t.Parallel()
	// Design §10: up to 3 instances × 10 connections, within Neon's limits.
	if got := dbtest.New(t).Config().MaxConns; got != 10 {
		t.Fatalf("MaxConns = %d, want 10", got)
	}
}

func TestSeedOrdersAreCompletePermutations(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	want := make([]string, 0, len(catalog.Categories))
	for _, c := range catalog.Categories {
		want = append(want, c.ID)
	}
	slices.Sort(want)

	rows, err := pool.Query(t.Context(), `SELECT scope, scope_id, ordering FROM layout_seed ORDER BY scope, scope_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var scope, scopeID string
		var ordering []string
		if err := rows.Scan(&scope, &scopeID, &ordering); err != nil {
			t.Fatal(err)
		}
		seen[scope+"/"+scopeID] = true
		if got := slices.Sorted(slices.Values(ordering)); !slices.Equal(got, want) {
			t.Errorf("%s/%s ordering is not the 18 categories once each: %v", scope, scopeID, ordering)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"national/gb", "chain/aldi", "chain/lidl"} {
		if !seen[k] {
			t.Errorf("no seed for %s", k)
		}
	}
}
