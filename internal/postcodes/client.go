// Package postcodes turns UK postcodes into locations using postcodes.io.
package postcodes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var (
	ErrNotFound    = errors.New("postcode not found")
	ErrUnavailable = errors.New("postcode lookup unavailable")
)

var shape = regexp.MustCompile(`^[A-Z]{1,2}[0-9][A-Z0-9]? ?[0-9][A-Z]{2}$`)

// Client calls the postcodes.io API. It sends only the postcode.
type Client struct {
	base string
	hc   *http.Client
}

// New returns a Client for baseURL. A nil hc gets a client with a 3 second timeout.
func New(baseURL string, hc *http.Client) *Client {
	if hc == nil {
		hc = &http.Client{Timeout: 3 * time.Second}
	}
	return &Client{base: strings.TrimRight(baseURL, "/"), hc: hc}
}

type response struct {
	Result *struct {
		Latitude  *float64 `json:"latitude"`
		Longitude *float64 `json:"longitude"`
	} `json:"result"`
}

// Lookup returns the postcode's location. Unknown postcodes, and the few without a
// location (some Crown Dependency and non-geographic ones), give ErrNotFound; any other
// failure gives ErrUnavailable.
func (c *Client) Lookup(ctx context.Context, postcode string) (lat, lng float64, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/postcodes/"+url.PathEscape(postcode), nil)
	if err != nil {
		return 0, 0, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		// *url.Error repeats the URL, which holds the postcode; keep only the cause so a
		// logged error never records where someone is.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return 0, 0, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return 0, 0, ErrNotFound
	default:
		return 0, 0, fmt.Errorf("%w: status %d", ErrUnavailable, resp.StatusCode)
	}
	var body response
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body); err != nil {
		return 0, 0, fmt.Errorf("%w: decode: %w", ErrUnavailable, err)
	}
	if body.Result == nil || body.Result.Latitude == nil || body.Result.Longitude == nil {
		return 0, 0, ErrNotFound
	}
	return *body.Result.Latitude, *body.Result.Longitude, nil
}

// Normalise upper-cases and trims s and, if it has the shape of a full UK postcode,
// returns it with one space before the last three characters.
func Normalise(s string) (string, bool) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if !shape.MatchString(s) {
		return "", false
	}
	s = strings.ReplaceAll(s, " ", "")
	return s[:len(s)-3] + " " + s[len(s)-3:], true
}
