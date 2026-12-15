// Package stores serves the store directory: stores near a geohash cell, by id, and search.
package stores

import (
	"context"
	"errors"
)

// Attribution must accompany every response that contains store data (design §8, ODbL).
const Attribution = "© OpenStreetMap contributors, ODbL 1.0"

var (
	ErrInvalidCell  = errors.New("cell must be a 5-character geohash")
	ErrInvalidID    = errors.New("invalid store id")
	ErrInvalidQuery = errors.New("invalid search query")
	ErrNotFound     = errors.New("store not found")
)

// Store is one shop, as sent to clients. Field order is the JSON order.
type Store struct {
	ID        string  `json:"id"`
	ChainID   string  `json:"chain"`
	ChainName string  `json:"chain_name"`
	Format    string  `json:"format"`
	Name      string  `json:"name"`
	Locality  *string `json:"locality"`
	Postcode  *string `json:"postcode"`
	Lat       float64 `json:"lat"`
	Lng       float64 `json:"lng"`
}

// PostcodeLookup turns a UK postcode into a location. It is implemented by the postcodes
// package.
type PostcodeLookup interface {
	Lookup(ctx context.Context, postcode string) (lat, lng float64, err error)
}
