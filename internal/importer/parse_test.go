package importer_test

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/SporadicLemon/aisles-api/internal/catalog"
	"github.com/SporadicLemon/aisles-api/internal/importer"
)

// testdata/overpass_sample.json is cut from real Overpass responses (Cambridge and
// London, 2026-12-13), keeping only the tags the importer reads. Hand edits, for cases
// the live data didn't contain:
//   - node/21591552 (Aldi): postcode lower-cased to "cb1 2ab";
//   - node/21591553 (Iceland): postcode cut to "CB4", which isn't a full postcode;
//   - node/900000001: a Spar, a brand we don't import;
//   - way/900000002: a Lidl with no centre.

func sample(t *testing.T) []importer.Element {
	t.Helper()
	f, err := os.Open("testdata/overpass_sample.json")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	els, err := importer.Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	return els
}

func TestQueryHasAllBrands(t *testing.T) {
	t.Parallel()
	q := importer.Query(catalog.WikidataIDs())
	for _, id := range catalog.WikidataIDs() {
		if !strings.Contains(q, id) {
			t.Errorf("query lacks %s", id)
		}
	}
	for _, want := range []string{`[out:json]`, `"ISO3166-1"="GB"`, `frozen_food`, `out tags center;`} {
		if !strings.Contains(q, want) {
			t.Errorf("query lacks %q:\n%s", want, q)
		}
	}
}

func TestParseNodesWaysRelations(t *testing.T) {
	t.Parallel()
	els := sample(t)
	if len(els) != 12 {
		t.Fatalf("len = %d, want 12", len(els))
	}
	byRef := map[string]importer.Element{}
	for _, e := range els {
		byRef[e.Ref] = e
	}
	tests := []struct {
		ref      string
		lat, lng float64
	}{
		{"node/21591550", 52.2202656, 0.1114779},    // lat/lon
		{"way/3753306", 52.1867979, 0.1880028},      // center
		{"relation/6438104", 51.461915, -0.0849808}, // center
		{"way/900000002", 0, 0},                     // no center
	}
	for _, tt := range tests {
		e, ok := byRef[tt.ref]
		if !ok || e.Lat != tt.lat || e.Lng != tt.lng {
			t.Errorf("%s = %+v (found %v), want %v, %v", tt.ref, e, ok, tt.lat, tt.lng)
		}
	}
	if byRef["node/21591550"].Tags["brand:wikidata"] != "Q3277439" {
		t.Errorf("tags = %v", byRef["node/21591550"].Tags)
	}
}

func TestParseRejectsBrokenJSON(t *testing.T) {
	t.Parallel()
	if _, err := importer.Parse(strings.NewReader(`{"elements":[`)); err == nil {
		t.Fatal("no error")
	}
}

func ptr(s string) *string { return &s }

func TestClassifySample(t *testing.T) {
	t.Parallel()
	want := []importer.Candidate{
		{Ref: "node/21591550", ChainID: "co_op", Format: "supermarket", Name: "Co-op Food", Locality: ptr("Cambridge"), Postcode: ptr("CB4 3HL"), Lat: 52.2202656, Lng: 0.1114779},
		{Ref: "node/428843044", ChainID: "co_op", Format: "convenience", Name: "Co-op Food", Locality: ptr("Fulbourn"), Lat: 52.1835405, Lng: 0.2214885},
		{Ref: "node/1108365208", ChainID: "waitrose", Format: "little", Name: "Little Waitrose", Locality: ptr("Cambridge"), Postcode: ptr("CB1 1EW"), Lat: 52.2065848, Lng: 0.1297662},
		{Ref: "node/4574586683", ChainID: "m_and_s", Format: "simply_food", Name: "M&S Simply Food", Locality: ptr("Cambridge"), Postcode: ptr("CB1 2JW"), Lat: 52.1944602, Lng: 0.1375222},
		// brand "Marks & Spencer", shop=supermarket: only the name says Simply Food.
		{Ref: "node/7163063533", ChainID: "m_and_s", Format: "simply_food", Name: "M&S Simply Food", Lat: 52.1748892, Lng: 0.140087},
		{Ref: "node/21591552", ChainID: "aldi", Format: "supermarket", Name: "Aldi", Locality: ptr("Cambridge"), Postcode: ptr("CB1 2AB"), Lat: 52.2194457, Lng: 0.1107075},
		{Ref: "node/21591553", ChainID: "iceland", Format: "frozen", Name: "Iceland", Locality: ptr("Cambridge"), Lat: 52.2197678, Lng: 0.110804},
		{Ref: "way/3753306", ChainID: "tesco", Format: "superstore", Name: "Tesco", Locality: ptr("Cambridge"), Postcode: ptr("CB1 9BF"), Lat: 52.1867979, Lng: 0.1880028},
		{Ref: "way/184443408", ChainID: "waitrose", Format: "supermarket", Name: "Waitrose", Locality: ptr("Cambridge"), Postcode: ptr("CB2 9FT"), Lat: 52.1715638, Lng: 0.1109677},
		{Ref: "relation/6438104", ChainID: "sainsburys", Format: "supermarket", Name: "Sainsbury's", Locality: ptr("London"), Postcode: ptr("SE22 8BB"), Lat: 51.461915, Lng: -0.0849808},
	}
	got := importer.Classify(sample(t))
	if !reflect.DeepEqual(got, want) {
		for i := range max(len(got), len(want)) {
			var g, w importer.Candidate
			if i < len(got) {
				g = got[i]
			}
			if i < len(want) {
				w = want[i]
			}
			if !reflect.DeepEqual(g, w) {
				t.Errorf("[%d]\n got %+v\nwant %+v", i, g, w)
			}
		}
	}
}

func TestClassifyNameFallsBackToBrandThenChain(t *testing.T) {
	t.Parallel()
	els := []importer.Element{
		{Ref: "node/1", Lat: 52, Lng: 0, Tags: map[string]string{"brand:wikidata": "Q151954", "brand": "Lidl GB"}},
		{Ref: "node/2", Lat: 52, Lng: 0, Tags: map[string]string{"brand:wikidata": "Q151954", "addr:town": "Ely"}},
	}
	got := importer.Classify(els)
	if len(got) != 2 || got[0].Name != "Lidl GB" || got[1].Name != "Lidl" || *got[1].Locality != "Ely" {
		t.Fatalf("got %+v", got)
	}
}

func TestStoreIDIsAUUIDv5OfTheOSMRef(t *testing.T) {
	t.Parallel()
	// Expected value computed independently: Python uuid.uuid5(StoreNamespace, "node/21591550").
	if got := importer.StoreID("node/21591550"); got != "02d0f19a-c457-5e2f-8898-fa211090865a" {
		t.Fatalf("StoreID = %q", got)
	}
	if importer.StoreID("way/21591550") == importer.StoreID("node/21591550") {
		t.Fatal("different refs share an id")
	}
}

func TestParseRejectsOverpassRuntimeErrors(t *testing.T) {
	t.Parallel()
	body := `{"remark":"runtime error: Query timed out in \"query\" at line 3 after 181 seconds.","elements":[{"type":"node","id":1,"lat":52,"lon":0,"tags":{}}]}`
	if _, err := importer.Parse(strings.NewReader(body)); err == nil {
		t.Fatal("a timed-out (partial) response was accepted")
	}
}
