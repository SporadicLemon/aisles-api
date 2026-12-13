package stores_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/mmcloughlin/geohash"

	"github.com/SporadicLemon/aisles-api/internal/platform/dbtest"
	"github.com/SporadicLemon/aisles-api/internal/stores"
)

func ids(ss []stores.Store) []string {
	out := make([]string, 0, len(ss))
	for _, s := range ss {
		out = append(out, s.ID)
	}
	return out
}

func TestInCellReturnsNearestFirstAndOnlyActive(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	lat, lng := centre(cambridge)
	near := aldi("near", lat+0.001, lng)
	further := aldi("further", lat+0.01, lng+0.01)
	inactive := aldi("inactive", lat, lng)
	farAway := aldi("far", lat+1, lng)
	insertStore(t, pool, further, true)
	insertStore(t, pool, near, true)
	insertStore(t, pool, inactive, false)
	insertStore(t, pool, farAway, true)

	got, err := stores.NewService(pool, nil).InCell(t.Context(), cambridge)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{near.ID, further.ID}; fmt.Sprint(ids(got)) != fmt.Sprint(want) {
		t.Fatalf("ids = %v, want %v", ids(got), want)
	}
	if got[0].ChainName != "Aldi" || *got[0].Locality != "Cambridge" {
		t.Errorf("first store = %+v", got[0])
	}
}

func TestInCellIncludesNeighbourCells(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	box := geohash.BoundingBox(cambridge)
	lat, _ := centre(cambridge)
	east := aldi("east", lat, box.MaxLng+0.001)
	insertStore(t, pool, east, true)

	got, err := stores.NewService(pool, nil).InCell(t.Context(), cambridge)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != east.ID {
		t.Fatalf("ids = %v, want [%s]", ids(got), east.ID)
	}
}

func TestInCellOverTheSeaIsEmpty(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	lat, lng := centre(cambridge)
	insertStore(t, pool, aldi("cambridge", lat, lng), true)

	got, err := stores.NewService(pool, nil).InCell(t.Context(), "g9jrf")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("got %#v, want an empty, non-nil slice", got)
	}
}

func TestInCellRejectsBadCells(t *testing.T) {
	t.Parallel()
	svc := stores.NewService(nil, nil) // validation happens before any query
	for _, cell := range []string{"", "gcpv", "gcpvjj", "gcpva", "GCPVJ"} {
		if _, err := svc.InCell(t.Context(), cell); !errors.Is(err, stores.ErrInvalidCell) {
			t.Errorf("InCell(%q) error = %v, want ErrInvalidCell", cell, err)
		}
	}
}

func TestInCellCapsAt200(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	lat, lng := centre(cambridge)
	for i := range 205 {
		insertStore(t, pool, aldi(fmt.Sprint(i), lat+float64(i)*0.00001, lng), true)
	}
	got, err := stores.NewService(pool, nil).InCell(t.Context(), cambridge)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 200 {
		t.Fatalf("len = %d, want 200", len(got))
	}
}

func TestGetUnknownIsNotFound(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	if _, err := stores.NewService(pool, nil).Get(t.Context(), testID("missing")); !errors.Is(err, stores.ErrNotFound) {
		t.Fatalf("error = %v, want ErrNotFound", err)
	}
}

func TestGetRejectsBadIDs(t *testing.T) {
	t.Parallel()
	svc := stores.NewService(nil, nil)
	for _, id := range []string{"", "st_", "st_ABCDEFGHIJKL", "st_abcdefghijk1", "xx_abcdefghijkl", "st_abcdefghijklm"} {
		if _, err := svc.Get(t.Context(), id); !errors.Is(err, stores.ErrInvalidID) {
			t.Errorf("Get(%q) error = %v, want ErrInvalidID", id, err)
		}
	}
}
