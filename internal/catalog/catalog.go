// Package catalog holds the fixed lists Aisles shares with its clients: the section
// categories a walking order is made of, the UK chains, and how OpenStreetMap brand tags map
// onto those chains. The ids must match the app's ShopCategory and UkChain.
package catalog

import (
	"slices"
	"strings"
)

// Category is one area of a supermarket that shopping-list sections map to.
type Category struct {
	ID          string
	Name        string
	DefaultRank int
}

// Chain is a UK supermarket chain.
type Chain struct {
	ID   string
	Name string
}

// Categories in the typical UK walking order; DefaultRank is the index.
var Categories = []Category{
	{"produce", "Fruit & veg", 0},
	{"bakery", "Bakery", 1},
	{"meat_fish", "Meat & fish", 2},
	{"deli", "Deli", 3},
	{"chilled_dairy", "Milk, cheese & yoghurt", 4},
	{"ready_meals", "Ready meals", 5},
	{"free_from", "Free from", 6},
	{"cupboard", "Food cupboard", 7},
	{"world_foods", "World foods", 8},
	{"breakfast", "Breakfast", 9},
	{"snacks", "Snacks & sweets", 10},
	{"drinks", "Soft drinks", 11},
	{"alcohol", "Beer, wine & spirits", 12},
	{"frozen", "Frozen", 13},
	{"household", "Household", 14},
	{"health_beauty", "Health & beauty", 15},
	{"baby", "Baby", 16},
	{"pet", "Pet", 17},
}

// Chains Aisles knows about.
var Chains = []Chain{
	{"tesco", "Tesco"},
	{"sainsburys", "Sainsbury's"},
	{"asda", "Asda"},
	{"morrisons", "Morrisons"},
	{"aldi", "Aldi"},
	{"lidl", "Lidl"},
	{"co_op", "Co-op"},
	{"waitrose", "Waitrose"},
	{"m_and_s", "M&S"},
	{"iceland", "Iceland"},
}

// ChainName returns the display name of the chain with the given id.
func ChainName(id string) (string, bool) {
	for _, c := range Chains {
		if c.ID == id {
			return c.Name, true
		}
	}
	return "", false
}

// Formats worked out from the OSM tags rather than fixed by the brand id.
const (
	formatFromShop      = "<shop>"
	formatWaitrose      = "<waitrose>"
	formatMarksSpencers = "<m_and_s>"
)

type brand struct {
	chain  string
	format string
}

// brands maps OSM brand:wikidata ids to a chain and format (design §8, checked 2026-12-13).
var brands = map[string]brand{
	"Q487494":    {"tesco", "superstore"},
	"Q25172225":  {"tesco", "extra"},
	"Q98456772":  {"tesco", "express"},
	"Q152096":    {"sainsburys", "supermarket"},
	"Q13218434":  {"sainsburys", "local"},
	"Q297410":    {"asda", "supermarket"},
	"Q114826023": {"asda", "express"},
	"Q105221621": {"asda", "on_the_move"},
	"Q922344":    {"morrisons", "supermarket"},
	"Q99752411":  {"morrisons", "daily"},
	"Q41171672":  {"aldi", "supermarket"},
	"Q151954":    {"lidl", "supermarket"},
	"Q3277439":   {"co_op", formatFromShop},
	"Q107589681": {"co_op", "daily"},
	"Q771734":    {"waitrose", formatWaitrose},
	"Q714491":    {"m_and_s", formatMarksSpencers},
	"Q721810":    {"iceland", "frozen"},
	"Q87263899":  {"iceland", "food_warehouse"},
}

// WikidataIDs returns every brand id the importer asks OpenStreetMap for, sorted.
func WikidataIDs() []string {
	ids := make([]string, 0, len(brands))
	for id := range brands {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// ClassifyBrand maps an OSM element's brand:wikidata, brand and shop tags to a chain and
// format. ok is false for brands Aisles doesn't cover.
func ClassifyBrand(wikidata, brandTag, shop string) (chainID, format string, ok bool) {
	b, ok := brands[strings.TrimSpace(wikidata)]
	if !ok {
		return "", "", false
	}
	lowerBrand := strings.ToLower(brandTag)
	switch b.format {
	case formatFromShop:
		// The importer only asks for supermarket, convenience and frozen_food shops, so
		// anything that isn't convenience is treated as a supermarket.
		if shop == "convenience" {
			return b.chain, "convenience", true
		}
		return b.chain, "supermarket", true
	case formatWaitrose:
		if strings.Contains(lowerBrand, "little waitrose") || shop == "convenience" {
			return b.chain, "little", true
		}
		return b.chain, "supermarket", true
	case formatMarksSpencers:
		if strings.Contains(lowerBrand, "simply food") || shop == "convenience" {
			return b.chain, "simply_food", true
		}
		return b.chain, "foodhall", true
	default:
		return b.chain, b.format, true
	}
}
