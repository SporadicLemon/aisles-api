package devices_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SporadicLemon/aisles-api/internal/devices"
	"github.com/SporadicLemon/aisles-api/internal/platform/dbtest"
	"github.com/SporadicLemon/aisles-api/internal/platform/middleware"
)

var start = time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newService(t *testing.T) (*pgxpool.Pool, *devices.Service, *clock) {
	t.Helper()
	pool := dbtest.New(t)
	c := &clock{t: start}
	return pool, devices.NewService(pool, c.now, nil), c
}

// mux registers the device routes with a generous issue limiter unless one is given.
func mux(s *devices.Service, issue *middleware.IPLimiter, log *slog.Logger) http.Handler {
	if issue == nil {
		issue = middleware.NewIPLimiter(100, 100, time.Now)
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	m := http.NewServeMux()
	devices.Register(m, s, issue, 1, log)
	return middleware.Logging(log)(m)
}

func call(t *testing.T, h http.Handler, method, path, auth, ip string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, path, nil)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if ip != "" {
		req.Header.Set("X-Forwarded-For", ip)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error struct{ Code string } `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return body.Error.Code
}

func TestIssueReturnsTokenAndStoresOnlyHash(t *testing.T) {
	t.Parallel()
	pool, s, _ := newService(t)
	token, expires, err := s.Issue(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(token) != 43 || !expires.Equal(start.Add(devices.TokenLifetime)) {
		t.Fatalf("token %q (%d chars), expires %v", token, len(token), expires)
	}
	var stored []byte
	if err := pool.QueryRow(t.Context(), "SELECT token_hash FROM device").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(token))
	if !bytes.Equal(stored, sum[:]) {
		t.Fatal("stored hash is not sha256(token)")
	}
	var dump string
	if err := pool.QueryRow(t.Context(), "SELECT string_agg(d::text, ',') FROM device d").Scan(&dump); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(dump, token) {
		t.Fatal("the token itself is stored")
	}
}

func TestLookupRejectsMalformedUnknownAndExpired(t *testing.T) {
	t.Parallel()
	_, s, c := newService(t)
	token, _, err := s.Issue(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	hash, err := s.Lookup(t.Context(), token)
	if err != nil || len(hash) != 32 {
		t.Fatalf("valid token: %v, %d-byte hash", err, len(hash))
	}
	for name, tok := range map[string]string{
		"malformed": "short",
		"bad chars": strings.Repeat("!", 43),
		"unknown":   strings.Repeat("A", 43),
	} {
		if _, err := s.Lookup(t.Context(), tok); !errors.Is(err, devices.ErrInvalidToken) {
			t.Errorf("%s: err = %v, want ErrInvalidToken", name, err)
		}
	}
	c.t = start.Add(91 * 24 * time.Hour)
	if _, err := s.Lookup(t.Context(), token); !errors.Is(err, devices.ErrInvalidToken) {
		t.Errorf("expired: err = %v, want ErrInvalidToken", err)
	}
}

func TestAuthenticateMissingOrBadHeader(t *testing.T) {
	t.Parallel()
	_, s, _ := newService(t)
	h := mux(s, nil, nil)
	for _, auth := range []string{"", "Basic dXNlcjpwYXNz", "Bearer short", "Bearer " + strings.Repeat("A", 43)} {
		rec := call(t, h, http.MethodDelete, "/v1/devices/me", auth, "")
		if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "invalid_token" {
			t.Errorf("auth %q: %d %s", auth, rec.Code, rec.Body)
		}
	}
}

func TestDeleteMeRemovesDevice(t *testing.T) {
	t.Parallel()
	pool, s, _ := newService(t)
	token, _, err := s.Issue(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	h := mux(s, nil, nil)
	if rec := call(t, h, http.MethodDelete, "/v1/devices/me", "Bearer "+token, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	var n int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM device").Scan(&n); err != nil || n != 0 {
		t.Fatalf("devices left = %d, %v", n, err)
	}
	if rec := call(t, h, http.MethodDelete, "/v1/devices/me", "Bearer "+token, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("second delete: %d, want 401", rec.Code)
	}
}

func TestIssueIsRateLimitedPerIP(t *testing.T) {
	t.Parallel()
	_, s, _ := newService(t)
	h := mux(s, middleware.NewIPLimiter(1.0/1200, 3, time.Now), nil)
	for i := range 3 {
		if rec := call(t, h, http.MethodPost, "/v1/devices", "", "203.0.113.7"); rec.Code != http.StatusCreated {
			t.Fatalf("issue %d: %d %s", i+1, rec.Code, rec.Body)
		}
	}
	rec := call(t, h, http.MethodPost, "/v1/devices", "", "203.0.113.7")
	if rec.Code != http.StatusTooManyRequests || errorCode(t, rec) != "rate_limited" || rec.Header().Get("Retry-After") != "1200" {
		t.Fatalf("4th issue: %d %q %s", rec.Code, rec.Header().Get("Retry-After"), rec.Body)
	}
	if rec := call(t, h, http.MethodPost, "/v1/devices", "", "198.51.100.1"); rec.Code != http.StatusCreated {
		t.Fatalf("other IP: %d", rec.Code)
	}
}

func TestIssueRetryAfterFollowsTheLimiter(t *testing.T) {
	t.Parallel()
	_, s, _ := newService(t)
	h := mux(s, middleware.NewIPLimiter(1.0/600, 1, time.Now), nil)
	call(t, h, http.MethodPost, "/v1/devices", "", "203.0.113.9")
	rec := call(t, h, http.MethodPost, "/v1/devices", "", "203.0.113.9")
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "600" {
		t.Fatalf("%d Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
}

func TestDeviceResponseMatchesGolden(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := devices.NewService(pool, func() time.Time { return start }, bytes.NewReader(make([]byte, 32)))
	rec := call(t, mux(s, nil, nil), http.MethodPost, "/v1/devices", "", "")
	if rec.Code != http.StatusCreated || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("issue: %d, Cache-Control %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	want, err := os.ReadFile("testdata/device.golden.json")
	if err != nil {
		t.Fatal(err)
	}
	if got := rec.Body.String(); got != strings.TrimSpace(string(want))+"\n" && got != strings.TrimSpace(string(want)) {
		t.Fatalf("body = %s\nwant %s", got, want)
	}
}

func TestTokensNeverLogged(t *testing.T) {
	t.Parallel()
	_, s, _ := newService(t)
	var buf bytes.Buffer
	h := mux(s, nil, slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	rec := call(t, h, http.MethodPost, "/v1/devices", "", "")
	var issued struct{ Token string }
	if err := json.Unmarshal(rec.Body.Bytes(), &issued); err != nil || issued.Token == "" {
		t.Fatalf("issue: %d %s", rec.Code, rec.Body)
	}
	call(t, h, http.MethodDelete, "/v1/devices/me", "Bearer "+issued.Token, "")
	if strings.Contains(buf.String(), issued.Token) || strings.Contains(buf.String(), "Bearer") {
		t.Fatalf("log contains the token: %s", buf.String())
	}
}
