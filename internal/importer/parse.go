// Package importer loads UK supermarket locations from OpenStreetMap into the store table.
package importer

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/SporadicLemon/aisles-api/internal/catalog"
	"github.com/SporadicLemon/aisles-api/internal/postcodes"
)

// Element is one OpenStreetMap object from Overpass. Ref is "node/1", "way/2" or
// "relation/3". Lat and Lng are 0 when Overpass gave no position.
type Element struct {
	Ref      string
	Lat, Lng float64
	Tags     map[string]string
}

// Candidate is a store ready to be written.
type Candidate struct {
	Ref, ChainID, Format, Name string
	Locality, Postcode         *string
	Lat, Lng                   float64
}

// Query is the Overpass QL for every UK store of the given brands (design §8).
func Query(wikidataIDs []string) string {
	return `[out:json][timeout:180];
area["ISO3166-1"="GB"][admin_level=2]->.gb;
nwr["shop"~"^(supermarket|convenience|frozen_food)$"]["brand:wikidata"~"^(` + strings.Join(wikidataIDs, "|") + `)$"](area.gb);
out tags center;
`
}

type rawPoint struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

type rawElement struct {
	Type   string            `json:"type"`
	ID     int64             `json:"id"`
	Lat    float64           `json:"lat"`
	Lon    float64           `json:"lon"`
	Center *rawPoint         `json:"center"`
	Tags   map[string]string `json:"tags"`
}

// Parse reads an Overpass JSON response. Nodes carry lat/lon; ways and relations carry a
// center. A response whose remark reports an error (Overpass answers 200 with partial
// results when a query times out) is rejected.
func Parse(r io.Reader) ([]Element, error) {
	var doc struct {
		Remark   string       `json:"remark"`
		Elements []rawElement `json:"elements"`
	}
	if err := json.NewDecoder(r).Decode(&doc); err != nil {
		return nil, fmt.Errorf("decode overpass response: %w", err)
	}
	if strings.Contains(strings.ToLower(doc.Remark), "error") {
		return nil, fmt.Errorf("overpass reported: %w", errors.New(doc.Remark))
	}
	out := make([]Element, 0, len(doc.Elements))
	for _, e := range doc.Elements {
		el := Element{Ref: e.Type + "/" + strconv.FormatInt(e.ID, 10), Lat: e.Lat, Lng: e.Lon, Tags: e.Tags}
		if e.Center != nil {
			el.Lat, el.Lng = e.Center.Lat, e.Center.Lon
		}
		out = append(out, el)
	}
	return out, nil
}

// Classify keeps elements of known brands that have a position. The brand and name tags
// are classified together, because some stores say their format only in the name
// ("brand=Marks & Spencer", "name=M&S Simply Food").
func Classify(els []Element) []Candidate {
	out := make([]Candidate, 0, len(els))
	for _, e := range els {
		if e.Lat == 0 && e.Lng == 0 || e.Lat < -90 || e.Lat > 90 || e.Lng < -180 || e.Lng > 180 {
			continue
		}
		t := e.Tags
		chainID, format, ok := catalog.ClassifyBrand(t["brand:wikidata"], t["brand"]+" "+t["name"], t["shop"])
		if !ok {
			continue
		}
		chainName, _ := catalog.ChainName(chainID)
		c := Candidate{
			Ref: e.Ref, ChainID: chainID, Format: format,
			Name: firstOf(t, "name", "brand"), Lat: e.Lat, Lng: e.Lng,
		}
		if c.Name == "" {
			c.Name = chainName
		}
		if l := firstOf(t, "addr:city", "addr:town", "addr:suburb", "addr:place"); l != "" {
			c.Locality = &l
		}
		if pc, ok := postcodes.Normalise(t["addr:postcode"]); ok {
			c.Postcode = &pc
		}
		out = append(out, c)
	}
	return out
}

func firstOf(tags map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(tags[k]); v != "" {
			return v
		}
	}
	return ""
}

// StoreNamespace is the UUID namespace for store ids. Never change it: every store's id
// is derived from it, in every environment and in every client that has saved one.
var StoreNamespace = uuid.MustParse("40571a9d-8775-4c93-9190-a6653cee2800")

// StoreID is the store's public id: the UUIDv5 of its OpenStreetMap ref in StoreNamespace,
// so it stays the same across imports and environments. Migration 00003 computes the same
// value in SQL.
func StoreID(ref string) string {
	return uuid.NewSHA1(StoreNamespace, []byte(ref)).String()
}
