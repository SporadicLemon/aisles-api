package importer

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const userAgent = "aisles-api (+https://github.com/SporadicLemon/aisles-api)"

// maxResponse bounds the Overpass download; the full UK result is about 10 MB.
const maxResponse = 64 << 20

// Overpass fetches query results from an Overpass API server.
type Overpass struct {
	url string
	hc  *http.Client
}

// NewOverpass returns a client for the interpreter at url. A nil hc gets a client with a
// timeout a little over the query's own 180 s limit.
func NewOverpass(url string, hc *http.Client) *Overpass {
	if hc == nil {
		hc = &http.Client{Timeout: 200 * time.Second}
	}
	return &Overpass{url: url, hc: hc}
}

// Fetch runs query and returns the response body, which the caller closes.
func (o *Overpass) Fetch(ctx context.Context, query string) (io.ReadCloser, error) {
	form := url.Values{"data": {query}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.url, strings.NewReader(form))
	if err != nil {
		return nil, fmt.Errorf("overpass request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", userAgent)
	resp, err := o.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("overpass: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("overpass: status %d", resp.StatusCode)
	}
	return struct {
		io.Reader
		io.Closer
	}{io.LimitReader(resp.Body, maxResponse), resp.Body}, nil
}
