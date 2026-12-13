package importer_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SporadicLemon/aisles-api/internal/importer"
	"github.com/SporadicLemon/aisles-api/internal/platform/dbtest"
)

type node struct {
	id       int
	lat, lng float64
}

// fakeFetcher serves an Overpass response containing Aldi nodes, or an error.
type fakeFetcher struct {
	nodes []node
	err   error
}

func (f *fakeFetcher) Fetch(context.Context, string) (io.ReadCloser, error) {
	if f.err != nil {
		return nil, f.err
	}
	type el struct {
		Type string            `json:"type"`
		ID   int               `json:"id"`
		Lat  float64           `json:"lat"`
		Lon  float64           `json:"lon"`
		Tags map[string]string `json:"tags"`
	}
	doc := struct {
		Elements []el `json:"elements"`
	}{}
	for _, n := range f.nodes {
		doc.Elements = append(doc.Elements, el{"node", n.id, n.lat, n.lng, map[string]string{
			"brand:wikidata": "Q41171672", "shop": "supermarket", "name": "Aldi",
		}})
	}
	b, _ := json.Marshal(doc)
	return io.NopCloser(strings.NewReader(string(b))), nil
}

func nodes(ids ...int) []node {
	out := make([]node, 0, len(ids))
	for _, id := range ids {
		out = append(out, node{id, 52.2, 0.1 + float64(id)/1000})
	}
	return out
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }
func (c *clock) tick()          { c.t = c.t.Add(7 * 24 * time.Hour) }

func activeRefs(t *testing.T, pool *pgxpool.Pool) map[string]bool {
	t.Helper()
	rows, err := pool.Query(t.Context(), "SELECT osm_ref, active FROM store")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var ref string
		var active bool
		if err := rows.Scan(&ref, &active); err != nil {
			t.Fatal(err)
		}
		out[ref] = active
	}
	return out
}

func countActive(m map[string]bool) int {
	n := 0
	for _, a := range m {
		if a {
			n++
		}
	}
	return n
}

func TestRunUpsertsAndDeactivatesMissing(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	c := &clock{t: time.Date(2026, 12, 13, 3, 0, 0, 0, time.UTC)}
	run := func(ids ...int) importer.Result {
		t.Helper()
		c.tick()
		res, err := importer.Run(t.Context(), pool, &fakeFetcher{nodes: nodes(ids...)}, c.now)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	if res := run(1, 2, 3, 4, 5); res.Fetched != 5 || res.Kept != 5 || res.Upserted != 5 || res.Skipped {
		t.Fatalf("first import = %+v", res)
	}
	if n := countActive(activeRefs(t, pool)); n != 5 {
		t.Fatalf("active = %d, want 5", n)
	}

	if res := run(1, 2); !res.Skipped || res.Deactivated != 0 {
		t.Fatalf("40%% import = %+v, want Skipped", res)
	}
	if n := countActive(activeRefs(t, pool)); n != 5 {
		t.Fatalf("active after skipped import = %d, want 5", n)
	}

	if res := run(1, 2, 3, 4); res.Skipped || res.Deactivated != 1 {
		t.Fatalf("80%% import = %+v, want 1 deactivated", res)
	}
	refs := activeRefs(t, pool)
	if len(refs) != 5 || refs["node/5"] || !refs["node/4"] {
		t.Fatalf("after 80%% import: %v", refs)
	}

	run(1, 2, 3, 4, 5)
	if !activeRefs(t, pool)["node/5"] {
		t.Fatal("node/5 not reactivated")
	}
}

func TestRunMovesStoreKeepingID(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	c := &clock{t: time.Date(2026, 12, 13, 3, 0, 0, 0, time.UTC)}
	for _, lng := range []float64{0.1, 0.2} {
		c.tick()
		if _, err := importer.Run(t.Context(), pool, &fakeFetcher{nodes: []node{{1, 52.2, lng}}}, c.now); err != nil {
			t.Fatal(err)
		}
	}
	var id string
	var lng float64
	var count int
	err := pool.QueryRow(t.Context(), "SELECT id, ST_X(location::geometry), count(*) OVER () FROM store").Scan(&id, &lng, &count)
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 || id != importer.StoreID("node/1") || lng != 0.2 {
		t.Fatalf("store = %s at lng %v (%d rows)", id, lng, count)
	}
}

func TestRunFetchErrorChangesNothing(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	c := &clock{t: time.Date(2026, 12, 13, 3, 0, 0, 0, time.UTC)}
	if _, err := importer.Run(t.Context(), pool, &fakeFetcher{nodes: nodes(1, 2)}, c.now); err != nil {
		t.Fatal(err)
	}
	c.tick()
	boom := errors.New("overpass is down")
	if _, err := importer.Run(t.Context(), pool, &fakeFetcher{err: boom}, c.now); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
	if n := countActive(activeRefs(t, pool)); n != 2 {
		t.Fatalf("active = %d, want 2", n)
	}
}

func TestRunEmptyResponseOnEmptyTableIsHarmless(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	res, err := importer.Run(t.Context(), pool, &fakeFetcher{}, time.Now)
	if err != nil || res.Fetched != 0 || res.Deactivated != 0 {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
}
