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

// attempts is how many times Fetch tries a busy server before giving up.
const attempts = 3

// Overpass fetches query results from an Overpass API server.
type Overpass struct {
	url     string
	hc      *http.Client
	backoff time.Duration
}

// NewOverpass returns a client for the interpreter at url. A nil hc gets a client with a
// timeout a little over the query's own 180 s limit.
func NewOverpass(url string, hc *http.Client) *Overpass {
	if hc == nil {
		hc = &http.Client{Timeout: 200 * time.Second}
	}
	return &Overpass{url: url, hc: hc, backoff: 30 * time.Second}
}

// WithBackoff sets the wait before the first retry; it doubles after that. Tests use it to
// avoid waiting.
func (o *Overpass) WithBackoff(d time.Duration) *Overpass {
	o.backoff = d
	return o
}

// Fetch runs query and returns the response body, which the caller closes. The public
// servers often answer 429, 502, 503 or 504 under load, or time out, so those are retried
// up to 3 attempts in all, waiting 30 s and then 60 s.
func (o *Overpass) Fetch(ctx context.Context, query string) (io.ReadCloser, error) {
	wait := o.backoff
	var lastErr error
	for attempt := 1; ; attempt++ {
		body, retry, err := o.fetchOnce(ctx, query)
		if err == nil {
			return body, nil
		}
		lastErr = err
		if !retry || attempt == attempts {
			return nil, lastErr
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("overpass: %w (after: %w)", ctx.Err(), lastErr)
		case <-time.After(wait):
		}
		wait *= 2
	}
}

func (o *Overpass) fetchOnce(ctx context.Context, query string) (body io.ReadCloser, retry bool, err error) {
	form := url.Values{"data": {query}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.url, strings.NewReader(form))
	if err != nil {
		return nil, false, fmt.Errorf("overpass request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", userAgent)
	resp, err := o.hc.Do(req)
	if err != nil {
		return nil, ctx.Err() == nil, fmt.Errorf("overpass: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		busy := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		return nil, busy, fmt.Errorf("overpass: status %d", resp.StatusCode)
	}
	return struct {
		io.Reader
		io.Closer
	}{io.LimitReader(resp.Body, maxResponse), resp.Body}, false, nil
}
