package layouts_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SporadicLemon/aisles-api/internal/catalog"
	"github.com/SporadicLemon/aisles-api/internal/layouts"
	"github.com/SporadicLemon/aisles-api/internal/platform/dbtest"
	"github.com/SporadicLemon/aisles-api/internal/stores"
)

const storeID = "ed62b6a5-904c-59c6-99df-6e216267bb78"

// setup returns a database with one Aldi supermarket and a layouts service over it.
func setup(t *testing.T) (*pgxpool.Pool, *layouts.Service) {
	t.Helper()
	pool := dbtest.New(t)
	_, err := pool.Exec(t.Context(), `INSERT INTO store (id, chain_id, format, name, location, osm_ref, seen_at)
		VALUES ($1, 'aldi', 'supermarket', 'Aldi', ST_SetSRID(ST_MakePoint(0.13, 52.2), 4326)::geography, 'node/1', now())`, storeID)
	if err != nil {
		t.Fatal(err)
	}
	return pool, layouts.NewService(pool, stores.NewService(pool, nil))
}

func addLayout(t *testing.T, pool *pgxpool.Pool, scope, scopeID string, ordering []string, version int) {
	t.Helper()
	_, err := pool.Exec(t.Context(), `INSERT INTO layout (scope, scope_id, ordering, confidence, sample_size, version)
		VALUES ($1, $2, $3, 0.75, 12, $4)`, scope, scopeID, ordering, version)
	if err != nil {
		t.Fatal(err)
	}
}

func categoryIDs() []string {
	out := make([]string, 0, len(catalog.Categories))
	for _, c := range catalog.Categories {
		out = append(out, c.ID)
	}
	return out
}

func TestFallsBackToNational(t *testing.T) {
	t.Parallel()
	_, svc := setup(t)
	l, err := svc.ForStore(t.Context(), storeID)
	if err != nil {
		t.Fatal(err)
	}
	if l.StoreID != storeID || l.Scope != "national" || l.ScopeID != "gb" || l.Confidence != nil || l.Version != 1 {
		t.Errorf("layout = %+v", l)
	}
	if !slices.Equal(l.Ordering, categoryIDs()) {
		t.Errorf("ordering = %v", l.Ordering)
	}
}

func TestMostSpecificLayoutWins(t *testing.T) {
	t.Parallel()
	pool, svc := setup(t)
	reversed := slices.Clone(categoryIDs())
	slices.Reverse(reversed)
	addLayout(t, pool, "chain", "aldi", categoryIDs(), 1)
	addLayout(t, pool, "chain_format", "aldi/supermarket", reversed, 3)
	addLayout(t, pool, "chain", "lidl", categoryIDs(), 1) // another chain's layout is ignored

	l, err := svc.ForStore(t.Context(), storeID)
	if err != nil {
		t.Fatal(err)
	}
	if l.Scope != "chain_format" || l.ScopeID != "aldi/supermarket" || !slices.Equal(l.Ordering, reversed) {
		t.Fatalf("layout = %+v, want chain_format", l)
	}
	if l.Confidence == nil || *l.Confidence != 0.75 || l.SampleSize != 12 || l.Version != 3 {
		t.Errorf("layout details = %+v", l)
	}

	addLayout(t, pool, "store", storeID, categoryIDs(), 1)
	if l, err = svc.ForStore(t.Context(), storeID); err != nil || l.Scope != "store" {
		t.Fatalf("layout = %+v, %v; want store", l, err)
	}
}

func TestUnknownStoreIs404(t *testing.T) {
	t.Parallel()
	_, svc := setup(t)
	if _, err := svc.ForStore(t.Context(), "92fa90f4-f1eb-5ca4-9066-20a9cb8bd006"); !errors.Is(err, stores.ErrNotFound) {
		t.Fatalf("err = %v, want stores.ErrNotFound", err)
	}
}

func TestETagChangesWithContent(t *testing.T) {
	t.Parallel()
	base := layouts.Layout{Scope: "chain_format", ScopeID: "aldi/supermarket", Ordering: []string{"produce", "bakery"}, Version: 7}
	etag := base.ETag()
	if !strings.HasPrefix(etag, `"chain_format:aldi/supermarket:7:`) || !strings.HasSuffix(etag, `"`) {
		t.Fatalf("ETag = %s", etag)
	}
	if base.ETag() != etag {
		t.Fatal("ETag is not stable")
	}
	reordered := base
	reordered.Ordering = []string{"bakery", "produce"}
	conf := float32(0.5)
	moreConfident := base
	moreConfident.Confidence = &conf
	// A recompute that forgets to bump version must still change the ETag.
	for name, l := range map[string]layouts.Layout{"ordering": reordered, "confidence": moreConfident} {
		if l.ETag() == etag {
			t.Errorf("changing %s kept the ETag %s", name, etag)
		}
	}
}
