package trips_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SporadicLemon/aisles-api/internal/devices"
	"github.com/SporadicLemon/aisles-api/internal/platform/dbtest"
	"github.com/SporadicLemon/aisles-api/internal/platform/middleware"
	"github.com/SporadicLemon/aisles-api/internal/trips"
)

const (
	aldiID     = "ed62b6a5-904c-59c6-99df-6e216267bb78"
	closedID   = "1d2595dd-d0f4-5faa-b1fb-531a4f939b5c"
	unknownID  = "92fa90f4-f1eb-5ca4-9066-20a9cb8bd006"
	validSteps = `[{"category":"produce","seconds":0},{"category":"bakery","seconds":95},{"category":"chilled_dairy","seconds":240},{"category":"frozen","seconds":600}]`
)

// 10:00 in London on a winter day.
var start = time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

type env struct {
	pool  *pgxpool.Pool
	clock *clock
	h     http.Handler
	token string
	log   *bytes.Buffer
}

func setup(t *testing.T) *env {
	t.Helper()
	pool := dbtest.New(t)
	_, err := pool.Exec(t.Context(), `INSERT INTO store (id, chain_id, format, name, location, osm_ref, seen_at, active) VALUES
		($1, 'aldi', 'supermarket', 'Aldi', ST_SetSRID(ST_MakePoint(0.13, 52.2), 4326)::geography, 'node/1', now(), true),
		($2, 'lidl', 'supermarket', 'Lidl', ST_SetSRID(ST_MakePoint(0.14, 52.21), 4326)::geography, 'node/2', now(), false)`,
		aldiID, closedID)
	if err != nil {
		t.Fatal(err)
	}
	c := &clock{t: start}
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	devs := devices.NewService(pool, c.now, nil)
	mux := http.NewServeMux()
	devices.Register(mux, devs, middleware.NewIPLimiter(100, 100, time.Now), 1, log)
	trips.Register(mux, trips.NewService(pool, c.now), devs, log)
	token, _, err := devs.Issue(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return &env{pool: pool, clock: c, h: middleware.Logging(log)(middleware.LimitBody(64 << 10)(mux)), token: token, log: &buf}
}

func (e *env) post(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/trips", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+e.token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func (e *env) count(t *testing.T, table string) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func trip(store, steps string) string {
	return fmt.Sprintf(`{"store_id":%q,"client_version":"sortie-android/2.3.0","steps":%s}`, store, steps)
}

func code(rec *httptest.ResponseRecorder) string {
	var body struct {
		Error struct{ Code string } `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return body.Error.Code
}

func steps(n int) string {
	cats := []string{
		"produce", "bakery", "meat_fish", "deli", "chilled_dairy", "ready_meals", "free_from", "cupboard", "world_foods",
		"breakfast", "snacks", "drinks", "alcohol", "frozen", "household", "health_beauty", "baby", "pet", "produce",
	}
	parts := make([]string, n)
	for i := range n {
		parts[i] = fmt.Sprintf(`{"category":%q,"seconds":%d}`, cats[i], i*30)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func TestTripRequestExampleIsAccepted(t *testing.T) {
	t.Parallel()
	e := setup(t)
	body, err := os.ReadFile("testdata/trip_request.json")
	if err != nil {
		t.Fatal(err)
	}
	if rec := e.post(t, string(body)); rec.Code != http.StatusAccepted {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestTripValidation(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		body   string
		status int
		code   string
	}{
		"valid":                {trip(aldiID, validSteps), http.StatusAccepted, ""},
		"bad store id":         {trip("st_abcdefghijkl", validSteps), http.StatusBadRequest, "invalid_trip"},
		"unknown store":        {trip(unknownID, validSteps), http.StatusNotFound, "store_not_found"},
		"inactive store":       {trip(closedID, validSteps), http.StatusNotFound, "store_not_found"},
		"one step":             {trip(aldiID, steps(1)), http.StatusBadRequest, "invalid_trip"},
		"eighteen steps":       {trip(aldiID, steps(18)), http.StatusAccepted, ""},
		"nineteen steps":       {trip(aldiID, steps(19)), http.StatusBadRequest, "invalid_trip"},
		"unknown category":     {trip(aldiID, `[{"category":"produce","seconds":0},{"category":"made_up","seconds":9}]`), http.StatusBadRequest, "invalid_trip"},
		"duplicate category":   {trip(aldiID, `[{"category":"produce","seconds":0},{"category":"produce","seconds":9}]`), http.StatusBadRequest, "invalid_trip"},
		"first not zero":       {trip(aldiID, `[{"category":"produce","seconds":5},{"category":"bakery","seconds":9}]`), http.StatusBadRequest, "invalid_trip"},
		"seconds go backwards": {trip(aldiID, `[{"category":"produce","seconds":0},{"category":"bakery","seconds":90},{"category":"deli","seconds":30}]`), http.StatusBadRequest, "invalid_trip"},
		"over two hours":       {trip(aldiID, `[{"category":"produce","seconds":0},{"category":"bakery","seconds":7201}]`), http.StatusBadRequest, "invalid_trip"},
		"negative seconds":     {trip(aldiID, `[{"category":"produce","seconds":0},{"category":"bakery","seconds":-1}]`), http.StatusBadRequest, "invalid_trip"},
		"no client version":    {`{"store_id":"` + aldiID + `","steps":` + validSteps + `}`, http.StatusBadRequest, "invalid_trip"},
		"long client version":  {`{"store_id":"` + aldiID + `","client_version":"` + strings.Repeat("x", 41) + `","steps":` + validSteps + `}`, http.StatusBadRequest, "invalid_trip"},
		"control in version":   {`{"store_id":"` + aldiID + `","client_version":"a\nb","steps":` + validSteps + `}`, http.StatusBadRequest, "invalid_trip"},
		"unknown field":        {`{"store_id":"` + aldiID + `","client_version":"x","at":"2026-12-15T09:00:00Z","steps":` + validSteps + `}`, http.StatusBadRequest, "invalid_trip"},
		"item names smuggled":  {trip(aldiID, `[{"category":"produce","seconds":0,"item":"bananas"},{"category":"bakery","seconds":9}]`), http.StatusBadRequest, "invalid_trip"},
		"not json":             {`produce,bakery`, http.StatusBadRequest, "invalid_trip"},
		"two objects":          {trip(aldiID, validSteps) + trip(aldiID, validSteps), http.StatusBadRequest, "invalid_trip"},
		"seconds not integer":  {trip(aldiID, `[{"category":"produce","seconds":0},{"category":"bakery","seconds":1.5}]`), http.StatusBadRequest, "invalid_trip"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := setup(t)
			rec := e.post(t, tc.body)
			if rec.Code != tc.status || code(rec) != tc.code {
				t.Fatalf("%d %s, want %d %q", rec.Code, rec.Body, tc.status, tc.code)
			}
			wantTrips := 0
			if tc.status == http.StatusAccepted {
				wantTrips = 1
				if rec.Header().Get("Cache-Control") != "no-store" || !strings.Contains(rec.Body.String(), `"accepted"`) {
					t.Errorf("accepted response: %q %s", rec.Header().Get("Cache-Control"), rec.Body)
				}
			}
			if got := e.count(t, "trip"); got != wantTrips {
				t.Errorf("trips stored = %d, want %d", got, wantTrips)
			}
		})
	}
}

func TestTripOver64KBIsTooLarge(t *testing.T) {
	t.Parallel()
	e := setup(t)
	body := `{"store_id":"` + aldiID + `","client_version":"` + strings.Repeat("x", 70<<10) + `","steps":[]}`
	if rec := e.post(t, body); rec.Code != http.StatusRequestEntityTooLarge || code(rec) != "invalid_trip" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestTripNeedsAToken(t *testing.T) {
	t.Parallel()
	e := setup(t)
	e.token = strings.Repeat("A", 43)
	if rec := e.post(t, trip(aldiID, validSteps)); rec.Code != http.StatusUnauthorized || code(rec) != "invalid_token" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestTripStoredWithServerTimeOnly(t *testing.T) {
	t.Parallel()
	e := setup(t)
	if rec := e.post(t, trip(aldiID, validSteps)); rec.Code != http.StatusAccepted {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var created time.Time
	var day string
	var cats []string
	var secs []int32
	if err := e.pool.QueryRow(t.Context(), `SELECT t.created_at, t.day::text,
		array_agg(s.category_id ORDER BY s.position), array_agg(s.seconds ORDER BY s.position)
		FROM trip t JOIN trip_step s ON s.trip_id = t.id GROUP BY t.id`).Scan(&created, &day, &cats, &secs); err != nil {
		t.Fatal(err)
	}
	if !created.Equal(start) || day != "2026-12-15" {
		t.Errorf("created %v day %s", created, day)
	}
	if strings.Join(cats, ",") != "produce,bakery,chilled_dairy,frozen" || fmt.Sprint(secs) != "[0 95 240 600]" {
		t.Errorf("steps %v %v", cats, secs)
	}
}

func TestOneTripPerShopPerDay(t *testing.T) {
	t.Parallel()
	e := setup(t)
	if rec := e.post(t, trip(aldiID, validSteps)); rec.Code != http.StatusAccepted {
		t.Fatalf("first: %d %s", rec.Code, rec.Body)
	}
	if rec := e.post(t, trip(aldiID, validSteps)); rec.Code != http.StatusConflict || code(rec) != "trip_already_recorded" {
		t.Fatalf("second: %d %s", rec.Code, rec.Body)
	}
	// 23:30 UTC on 15 December is still 15 December in London (GMT).
	e.clock.t = time.Date(2026, 12, 15, 23, 30, 0, 0, time.UTC)
	if rec := e.post(t, trip(aldiID, validSteps)); rec.Code != http.StatusConflict {
		t.Fatalf("same London day: %d", rec.Code)
	}
	e.clock.t = time.Date(2026, 12, 16, 0, 30, 0, 0, time.UTC)
	if rec := e.post(t, trip(aldiID, validSteps)); rec.Code != http.StatusAccepted {
		t.Fatalf("next day: %d %s", rec.Code, rec.Body)
	}
}

func TestLondonDayInSummer(t *testing.T) {
	t.Parallel()
	e := setup(t)
	// 23:30 UTC in July is 00:30 the next day in London (BST).
	e.clock.t = time.Date(2027, 7, 1, 23, 30, 0, 0, time.UTC)
	// The setup token has expired by July; register again.
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/devices", nil))
	var issued struct{ Token string }
	if err := json.Unmarshal(rec.Body.Bytes(), &issued); err != nil {
		t.Fatal(err)
	}
	e.token = issued.Token
	if rec := e.post(t, trip(aldiID, validSteps)); rec.Code != http.StatusAccepted {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var day string
	if err := e.pool.QueryRow(t.Context(), "SELECT day::text FROM trip").Scan(&day); err != nil || day != "2027-07-02" {
		t.Fatalf("day = %s, %v; want 2027-07-02", day, err)
	}
}

func TestDailyCapPerDevice(t *testing.T) {
	t.Parallel()
	e := setup(t)
	for i := range 21 {
		id := fmt.Sprintf("%08x-0000-5000-8000-000000000000", i+1)
		if _, err := e.pool.Exec(t.Context(), `INSERT INTO store (id, chain_id, format, name, location, osm_ref, seen_at)
			VALUES ($1, 'tesco', 'express', 'Tesco', ST_SetSRID(ST_MakePoint(0.1, 52.2), 4326)::geography, $2, now())`, id, fmt.Sprintf("node/%d", 100+i)); err != nil {
			t.Fatal(err)
		}
		rec := e.post(t, trip(id, validSteps))
		if i < 20 && rec.Code != http.StatusAccepted {
			t.Fatalf("trip %d: %d %s", i+1, rec.Code, rec.Body)
		}
		if i == 20 && (rec.Code != http.StatusTooManyRequests || code(rec) != "rate_limited") {
			t.Fatalf("21st trip: %d %s", rec.Code, rec.Body)
		}
	}
}

func addStores(t *testing.T, e *env, n int) []string {
	t.Helper()
	ids := make([]string, n)
	for i := range n {
		ids[i] = fmt.Sprintf("%08x-0000-5000-8000-000000000001", i+1)
		if _, err := e.pool.Exec(t.Context(), `INSERT INTO store (id, chain_id, format, name, location, osm_ref, seen_at)
			VALUES ($1, 'tesco', 'express', 'Tesco', ST_SetSRID(ST_MakePoint(0.1, 52.2), 4326)::geography, $2, now())`, ids[i], fmt.Sprintf("node/%d", 500+i)); err != nil {
			t.Fatal(err)
		}
	}
	return ids
}

// Parallel uploads must not get round the daily cap by all counting before any inserts.
func TestDailyCapHoldsUnderParallelUploads(t *testing.T) {
	t.Parallel()
	e := setup(t)
	ids := addStores(t, e, 40)
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Go(func() { e.post(t, trip(id, validSteps)) })
	}
	wg.Wait()
	if n := e.count(t, "trip"); n > trips.DailyLimit {
		t.Fatalf("%d trips stored, cap is %d", n, trips.DailyLimit)
	}
}

// An upload racing DELETE /v1/devices/me must not leave a trip behind.
func TestDeleteMeLeavesNoTripWhenRacingUploads(t *testing.T) {
	t.Parallel()
	e := setup(t)
	ids := addStores(t, e, 15)
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Go(func() { e.post(t, trip(id, validSteps)) })
	}
	wg.Go(func() {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/v1/devices/me", nil)
		req.Header.Set("Authorization", "Bearer "+e.token)
		e.h.ServeHTTP(httptest.NewRecorder(), req)
	})
	wg.Wait()
	if e.count(t, "device") != 0 || e.count(t, "trip") != 0 {
		t.Fatalf("after the delete: %d devices, %d trips", e.count(t, "device"), e.count(t, "trip"))
	}
}

func TestDailyCapRetryAfterIsLondonMidnight(t *testing.T) {
	t.Parallel()
	e := setup(t)
	e.clock.t = time.Date(2026, 12, 15, 22, 15, 0, 0, time.UTC) // 22:15 GMT
	ids := addStores(t, e, trips.DailyLimit+1)
	var rec *httptest.ResponseRecorder
	for _, id := range ids {
		rec = e.post(t, trip(id, validSteps))
	}
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "6300" {
		t.Fatalf("%d Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	e.clock.t = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC).Add(-90 * time.Minute) // 22:30
	if rec := e.post(t, trip(ids[0], validSteps)); rec.Code != http.StatusAccepted {
		t.Fatalf("new day: %d", rec.Code)
	}
}

func TestDeleteMeDeletesTrips(t *testing.T) {
	t.Parallel()
	e := setup(t)
	for _, day := range []int{15, 16} {
		e.clock.t = time.Date(2026, 12, day, 10, 0, 0, 0, time.UTC)
		if rec := e.post(t, trip(aldiID, validSteps)); rec.Code != http.StatusAccepted {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
	}
	if e.count(t, "trip") != 2 {
		t.Fatal("want 2 trips before the delete")
	}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/v1/devices/me", nil)
	req.Header.Set("Authorization", "Bearer "+e.token)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if e.count(t, "trip") != 0 || e.count(t, "trip_step") != 0 || e.count(t, "device") != 0 {
		t.Fatal("trips, steps or device left after DELETE /v1/devices/me")
	}
}

func TestTripBodyNeverLogged(t *testing.T) {
	t.Parallel()
	e := setup(t)
	e.post(t, trip(aldiID, validSteps))
	e.post(t, trip(aldiID, `[{"category":"chilled_dairy","seconds":0},{"category":"chilled_dairy","seconds":9}]`))
	if s := e.log.String(); strings.Contains(s, "chilled_dairy") || strings.Contains(s, "sortie-android") || strings.Contains(s, aldiID) {
		t.Fatalf("log contains trip contents: %s", s)
	}
}
