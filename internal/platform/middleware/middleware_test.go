package middleware_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SporadicLemon/aisles-api/internal/platform/middleware"
)

var ok = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })

func TestChainRunsFirstListedOutermost(t *testing.T) {
	t.Parallel()
	var order []string
	mw := func(name string) middleware.Middleware {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				order = append(order, name)
				next.ServeHTTP(w, r)
			})
		}
	}
	h := middleware.Chain(ok, mw("a"), mw("b"))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
	if strings.Join(order, ",") != "a,b" {
		t.Fatalf("order = %v", order)
	}
}

func TestClientIPCountsFromTheRight(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		xff  string
		hops int
		want string
	}{
		{"last entry", "1.1.1.1, 2.2.2.2", 1, "2.2.2.2"},
		{"second from right", "1.1.1.1, 2.2.2.2", 2, "1.1.1.1"},
		{"spoofed left entries ignored", "6.6.6.6, 1.1.1.1, 2.2.2.2", 1, "2.2.2.2"},
		{"no header", "", 1, "9.9.9.9"},
		{"garbage", "nope", 1, "9.9.9.9"},
		{"zero hops", "1.1.1.1", 0, "9.9.9.9"},
		{"fewer entries than hops", "1.1.1.1", 2, "9.9.9.9"},
		{"ipv6", "2001:db8::1", 1, "2001:db8::1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
			r.RemoteAddr = "9.9.9.9:1234"
			if tt.xff != "" {
				r.Header.Set("X-Forwarded-For", tt.xff)
			}
			if got := middleware.ClientIP(r, tt.hops); got != tt.want {
				t.Errorf("ClientIP = %q, want %q", got, tt.want)
			}
		})
	}
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func TestIPLimiterAllowsBurstThenRefuses(t *testing.T) {
	t.Parallel()
	c := &clock{t: time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)}
	l := middleware.NewIPLimiter(1, 2, c.now)
	for i, want := range []bool{true, true, false} {
		if got := l.Allow("1.1.1.1"); got != want {
			t.Fatalf("request %d: Allow = %v, want %v", i+1, got, want)
		}
	}
	if !l.Allow("2.2.2.2") {
		t.Fatal("another IP was refused")
	}
	c.t = c.t.Add(time.Second)
	if !l.Allow("1.1.1.1") {
		t.Fatal("refused after a second had passed")
	}
}

func TestIPLimiterForgetsIdleIPs(t *testing.T) {
	t.Parallel()
	c := &clock{t: time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)}
	l := middleware.NewIPLimiter(1, 1, c.now)
	l.Allow("1.1.1.1")
	if l.Len() != 1 {
		t.Fatalf("Len = %d, want 1", l.Len())
	}
	c.t = c.t.Add(11 * time.Minute)
	l.Allow("2.2.2.2")
	if l.Len() != 1 {
		t.Fatalf("Len after 11 idle minutes = %d, want 1", l.Len())
	}
}

// A slow limiter (device registration: 3, then one per 20 minutes) must not hand an IP a
// fresh burst just because it waited out the idle timeout.
func TestIPLimiterKeepsAnIdleIPUntilItHasRefilled(t *testing.T) {
	t.Parallel()
	c := &clock{t: time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)}
	l := middleware.NewIPLimiter(1.0/1200, 3, c.now)
	for range 3 {
		l.Allow("1.1.1.1")
	}
	c.t = c.t.Add(11 * time.Minute)
	l.Allow("2.2.2.2") // sweeps
	if l.Allow("1.1.1.1") {
		t.Fatal("allowed after 11 minutes: the empty bucket was forgotten")
	}
	c.t = c.t.Add(time.Hour + time.Minute)
	l.Allow("2.2.2.2") // sweeps again: 1.1.1.1 is full now, so it may go
	if l.Len() != 1 {
		t.Fatalf("Len = %d, want 1: a refilled idle bucket should be forgotten", l.Len())
	}
}

func TestIPLimiterRetryAfterIsOneTokensRefill(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		rps  float64
		want time.Duration
	}{{1.0 / 1200, 1200 * time.Second}, {10, time.Second}, {0.4, 3 * time.Second}} {
		if got := middleware.NewIPLimiter(tc.rps, 1, time.Now).RetryAfter(); got != tc.want {
			t.Errorf("rps %v: RetryAfter = %v, want %v", tc.rps, got, tc.want)
		}
	}
}

func TestRateLimitResponds429(t *testing.T) {
	t.Parallel()
	l := middleware.NewIPLimiter(1, 1, time.Now)
	h := middleware.RateLimit(l, 1, slog.New(slog.DiscardHandler))(ok)
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	r.RemoteAddr = "9.9.9.9:1"
	h.ServeHTTP(httptest.NewRecorder(), r)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d", rec.Code)
	}
	if rec.Header().Get("Retry-After") != "1" {
		t.Errorf("Retry-After = %q", rec.Header().Get("Retry-After"))
	}
	var body struct {
		Error struct{ Code string } `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Error.Code != "rate_limited" {
		t.Errorf("body = %s (%v)", rec.Body, err)
	}
}

func TestLoggingOmitsStoreQueries(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	h := middleware.Logging(slog.New(slog.NewJSONHandler(&buf, nil)))(ok)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/stores?cell=gcpvj", nil))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/stores/search?q=CB1+2AB", nil))
	if strings.Contains(buf.String(), "gcpvj") || strings.Contains(buf.String(), "CB1") {
		t.Fatalf("log contains a location: %s", buf.String())
	}
	if !strings.Contains(buf.String(), `"status":200`) {
		t.Fatalf("log has no status: %s", buf.String())
	}
}

func TestRecoverTurnsPanicsInto500(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	h := middleware.Recover(slog.New(slog.NewJSONHandler(&buf, nil)))(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), `"internal_error"`) {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "boom") {
		t.Error("panic value leaked to the client")
	}
	if !strings.Contains(buf.String(), "boom") {
		t.Error("panic not logged")
	}
}

func TestSecurityHeadersSet(t *testing.T) {
	t.Parallel()
	rec := httptest.NewRecorder()
	middleware.SecurityHeaders()(ok).ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
	want := map[string]string{
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "default-src 'none'",
		"Referrer-Policy":         "no-referrer",
	}
	for k, v := range want {
		if got := rec.Header().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
}

func TestLimitBodyRejectsLargeBodies(t *testing.T) {
	t.Parallel()
	var readErr error
	h := middleware.LimitBody(64 << 10)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, readErr = io.ReadAll(r.Body)
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader(strings.Repeat("a", 65<<10))))
	if readErr == nil {
		t.Fatal("reading a 65 KB body with a 64 KB limit did not fail")
	}
}

func TestRequestIDEchoesValidAndReplacesInvalid(t *testing.T) {
	t.Parallel()
	var seen string
	h := middleware.RequestID()(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen = middleware.RequestIDFrom(r.Context())
	}))

	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	r.Header.Set("X-Request-Id", "abc-123")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Header().Get("X-Request-Id") != "abc-123" || seen != "abc-123" {
		t.Errorf("valid id: header %q, context %q", rec.Header().Get("X-Request-Id"), seen)
	}

	for _, bad := range []string{"has space", "<script>", strings.Repeat("a", 65)} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		r.Header.Set("X-Request-Id", bad)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		got := rec.Header().Get("X-Request-Id")
		if got == bad || got == "" || got != seen {
			t.Errorf("invalid id %q: header %q, context %q", bad, got, seen)
		}
	}
}

func TestRateLimitGroupsIPv6ByPrefix(t *testing.T) {
	t.Parallel()
	l := middleware.NewIPLimiter(1, 1, time.Now)
	h := middleware.RateLimit(l, 0, slog.New(slog.DiscardHandler))(ok)
	codes := make([]int, 0, 2)
	for _, addr := range []string{"[2001:db8:1:2::1]:1", "[2001:db8:1:2:ffff::9]:1"} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		r.RemoteAddr = addr
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		codes = append(codes, rec.Code)
	}
	if codes[1] != http.StatusTooManyRequests {
		t.Fatalf("second address in the same /64 got %d, want 429", codes[1])
	}
	if l.Len() != 1 {
		t.Fatalf("Len = %d, want 1 bucket for one /64", l.Len())
	}
}

func TestRecoverAfterWriteDoesNotAppendError(t *testing.T) {
	t.Parallel()
	h := middleware.Recover(slog.New(slog.DiscardHandler))(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("partial"))
		panic("boom")
	}))
	rec := httptest.NewRecorder()
	defer func() {
		// net/http drops the connection on ErrAbortHandler, so the client sees a broken
		// response rather than a 200 with an error stuck on the end.
		if v := recover(); v != http.ErrAbortHandler { //nolint:errorlint // sentinel compared as net/http does
			t.Errorf("panic = %v, want http.ErrAbortHandler", v)
		}
		if strings.Contains(rec.Body.String(), "internal_error") {
			t.Errorf("error appended to a response already started: %q", rec.Body.String())
		}
	}()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
}

func TestLoggingNeverLogsQueryStrings(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	h := middleware.Logging(slog.New(slog.NewJSONHandler(&buf, nil)))(ok)
	for _, target := range []string{"//v1/stores?cell=u120f", "/v1//stores/search?q=SW1A1AA", "/elsewhere?postcode=EC1A1BB"} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil))
	}
	for _, secret := range []string{"u120f", "SW1A", "EC1A"} {
		if strings.Contains(buf.String(), secret) {
			t.Errorf("log contains %s: %s", secret, buf.String())
		}
	}
}

func TestRateLimitLogsItsKeyOnlyAtDebug(t *testing.T) {
	t.Parallel()
	for level, wantIP := range map[slog.Level]bool{slog.LevelDebug: true, slog.LevelInfo: false} {
		var buf bytes.Buffer
		log := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: level}))
		h := middleware.RateLimit(middleware.NewIPLimiter(10, 10, time.Now), 1, log)(ok)
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/stores/ed62b6a5-904c-59c6-99df-6e216267bb78", nil)
		r.Header.Set("X-Forwarded-For", "1.1.1.1, 203.0.113.7")
		h.ServeHTTP(httptest.NewRecorder(), r)
		if got := strings.Contains(buf.String(), "203.0.113.7"); got != wantIP {
			t.Errorf("level %v: key logged = %v, want %v (%s)", level, got, wantIP, buf.String())
		}
	}
}
