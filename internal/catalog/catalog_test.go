package catalog

import (
	"slices"
	"strings"
	"testing"
)

func TestCategoriesAreTheSharedList(t *testing.T) {
	t.Parallel()

	want := []string{
		"produce", "bakery", "meat_fish", "deli", "chilled_dairy", "ready_meals", "free_from",
		"cupboard", "world_foods", "breakfast", "snacks", "drinks", "alcohol", "frozen",
		"household", "health_beauty", "baby", "pet",
	}
	got := make([]string, 0, len(Categories))
	for i, c := range Categories {
		got = append(got, c.ID)
		if c.DefaultRank != i {
			t.Errorf("%s: DefaultRank = %d, want %d", c.ID, c.DefaultRank, i)
		}
		if c.Name == "" {
			t.Errorf("%s has no name", c.ID)
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("category ids = %v, want %v", got, want)
	}
}

func TestChainsAreTheSharedList(t *testing.T) {
	t.Parallel()

	want := []string{"tesco", "sainsburys", "asda", "morrisons", "aldi", "lidl", "co_op", "waitrose", "m_and_s", "iceland"}
	got := make([]string, 0, len(Chains))
	for _, c := range Chains {
		got = append(got, c.ID)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("chain ids = %v, want %v", got, want)
	}
	if name, ok := ChainName("m_and_s"); !ok || name != "M&S" {
		t.Fatalf(`ChainName("m_and_s") = %q, %v`, name, ok)
	}
	if _, ok := ChainName("walmart"); ok {
		t.Fatal(`ChainName("walmart") should not be found`)
	}
}

func TestClassifyBrand(t *testing.T) {
	t.Parallel()

	tests := []struct {
		wikidata, brand, shop string
		chain, format         string
		ok                    bool
	}{
		{"Q487494", "Tesco", "supermarket", "tesco", "superstore", true},
		{"Q25172225", "Tesco Extra", "supermarket", "tesco", "extra", true},
		{"Q98456772", "Tesco Express", "convenience", "tesco", "express", true},
		{"Q152096", "Sainsbury's", "supermarket", "sainsburys", "supermarket", true},
		{"Q13218434", "Sainsbury's Local", "convenience", "sainsburys", "local", true},
		{"Q297410", "Asda", "supermarket", "asda", "supermarket", true},
		{"Q114826023", "Asda Express", "convenience", "asda", "express", true},
		{"Q105221621", "Asda On The Move", "convenience", "asda", "on_the_move", true},
		{"Q922344", "Morrisons", "supermarket", "morrisons", "supermarket", true},
		{"Q99752411", "Morrisons Daily", "convenience", "morrisons", "daily", true},
		{"Q41171672", "Aldi", "supermarket", "aldi", "supermarket", true},
		{"Q151954", "Lidl", "supermarket", "lidl", "supermarket", true},
		{"Q3277439", "Co-op Food", "supermarket", "co_op", "supermarket", true},
		{"Q3277439", "Co-op Food", "convenience", "co_op", "convenience", true},
		{"Q107589681", "Co-op Daily", "convenience", "co_op", "daily", true},
		{"Q771734", "Waitrose", "supermarket", "waitrose", "supermarket", true},
		{"Q771734", "Little Waitrose", "supermarket", "waitrose", "little", true},
		{"Q771734", "Waitrose", "convenience", "waitrose", "little", true},
		{"Q714491", "Marks & Spencer", "supermarket", "m_and_s", "foodhall", true},
		{"Q714491", "M&S Simply Food", "supermarket", "m_and_s", "simply_food", true},
		{"Q714491", "Marks & Spencer", "convenience", "m_and_s", "simply_food", true},
		{"Q721810", "Iceland", "frozen_food", "iceland", "frozen", true},
		{"Q87263899", "The Food Warehouse", "supermarket", "iceland", "food_warehouse", true},
		{"Q771734", "LITTLE WAITROSE", "supermarket", "waitrose", "little", true},
		{"Q714491", "M&S SIMPLY FOOD", "", "m_and_s", "simply_food", true},
		{"Q3277439", "Co-op", "", "co_op", "supermarket", true},
		{" Q151954 ", "Lidl", "supermarket", "lidl", "supermarket", true},
		{"Q771734", "Waitrose Waitrose Littlehampton", "supermarket", "waitrose", "supermarket", true},
		{"Q771734", "Waitrose Little Waitrose Clifton", "supermarket", "waitrose", "little", true},
		{"Q999", "Spar", "convenience", "", "", false},
		{"", "Tesco", "supermarket", "", "", false},
	}
	for _, tt := range tests {
		chain, format, ok := ClassifyBrand(tt.wikidata, tt.brand, tt.shop)
		if chain != tt.chain || format != tt.format || ok != tt.ok {
			t.Errorf("ClassifyBrand(%q, %q, %q) = %q, %q, %v; want %q, %q, %v",
				tt.wikidata, tt.brand, tt.shop, chain, format, ok, tt.chain, tt.format, tt.ok)
		}
	}
}

func TestWikidataIDs(t *testing.T) {
	t.Parallel()

	ids := WikidataIDs()
	if len(ids) != 18 {
		t.Fatalf("got %d ids, want 18", len(ids))
	}
	if !slices.IsSorted(ids) {
		t.Fatalf("ids not sorted: %v", ids)
	}
	if len(slices.Compact(slices.Clone(ids))) != len(ids) {
		t.Fatalf("duplicate ids: %v", ids)
	}
	for _, id := range ids {
		if !strings.HasPrefix(id, "Q") {
			t.Errorf("%q does not start with Q", id)
		}
		if _, _, ok := ClassifyBrand(id, "", "supermarket"); !ok {
			t.Errorf("%s is listed but not classified", id)
		}
	}
}
