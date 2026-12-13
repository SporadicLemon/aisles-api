package stores_test

import (
	"crypto/sha256"
	"encoding/base32"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mmcloughlin/geohash"

	"github.com/SporadicLemon/aisles-api/internal/stores"
)

// testID makes a valid store id from any seed.
func testID(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	return "st_" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:]))[:12]
}

func ptr(s string) *string { return &s }

// insertStore adds a store row. ChainName is ignored: it comes from the chain table.
func insertStore(t *testing.T, pool *pgxpool.Pool, s stores.Store, active bool) {
	t.Helper()
	_, err := pool.Exec(t.Context(), `INSERT INTO store (id, chain_id, format, name, locality, postcode, location, osm_ref, active, seen_at)
		VALUES ($1, $2, $3, $4, $5, $6, ST_SetSRID(ST_MakePoint($7, $8), 4326)::geography, $9, $10, now())`,
		s.ID, s.ChainID, s.Format, s.Name, s.Locality, s.Postcode, s.Lng, s.Lat, "node/"+s.ID, active)
	if err != nil {
		t.Fatalf("insert store %s: %v", s.ID, err)
	}
}

// aldi returns an Aldi store at lat, lng with an id made from seed.
func aldi(seed string, lat, lng float64) stores.Store {
	return stores.Store{
		ID: testID(seed), ChainID: "aldi", Format: "supermarket", Name: "Aldi",
		Locality: ptr("Cambridge"), Postcode: ptr("CB1 2AB"), Lat: lat, Lng: lng,
	}
}

// cambridge is the geohash cell u120f and its centre.
const cambridge = "u120f"

func centre(cell string) (lat, lng float64) { return geohash.DecodeCenter(cell) }
