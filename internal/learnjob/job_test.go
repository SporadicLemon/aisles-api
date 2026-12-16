package learnjob_test

import (
	"errors"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SporadicLemon/aisles-api/internal/devices"
	"github.com/SporadicLemon/aisles-api/internal/layouts"
	"github.com/SporadicLemon/aisles-api/internal/learn"
	"github.com/SporadicLemon/aisles-api/internal/learn/learntest"
	"github.com/SporadicLemon/aisles-api/internal/learnjob"
	"github.com/SporadicLemon/aisles-api/internal/platform/dbtest"
	"github.com/SporadicLemon/aisles-api/internal/stores"
	"github.com/SporadicLemon/aisles-api/internal/trips"
)

const (
	aldiStore = "ed62b6a5-904c-59c6-99df-6e216267bb78"
	lidlStore = "1d2595dd-d0f4-5faa-b1fb-531a4f939b5c"
)

var (
	now = time.Date(2026, 12, 15, 2, 30, 0, 0, time.UTC)
	day = 24 * time.Hour
	// truth is a walking order unlike every seed.
	truth = []string{
		"frozen", "drinks", "produce", "household", "bakery", "snacks", "meat_fish", "cupboard", "deli",
		"pet", "chilled_dairy", "baby", "ready_meals", "health_beauty", "free_from", "alcohol", "world_foods", "breakfast",
	}
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func setup(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := dbtest.New(t)
	if _, err := pool.Exec(t.Context(), `INSERT INTO store (id, chain_id, format, name, location, osm_ref, seen_at) VALUES
		($1, 'aldi', 'supermarket', 'Aldi', ST_SetSRID(ST_MakePoint(0.13, 52.2), 4326)::geography, 'node/1', now()),
		($2, 'lidl', 'supermarket', 'Lidl', ST_SetSRID(ST_MakePoint(0.14, 52.21), 4326)::geography, 'node/2', now())`,
		aldiStore, lidlStore); err != nil {
		t.Fatal(err)
	}
	return pool
}

// record uploads n trips through the real services: devices new devices, each sending one
// trip a day from start, in order (with no noise) .
func record(t *testing.T, pool *pgxpool.Pool, store string, order []string, n, ndev int, start time.Time) {
	t.Helper()
	c := &clock{t: start}
	devs := devices.NewService(pool, c.now, nil)
	svc := trips.NewService(pool, c.now)
	hashes := make([][]byte, ndev)
	for i := range hashes {
		token, _, err := devs.Issue(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		hashes[i] = devices.Hash(token)
	}
	synth := learntest.Synth(order, n, ndev, 0, rand.New(rand.NewPCG(uint64(n), uint64(ndev))), start, 0)
	for k, s := range synth {
		c.t = start.Add(time.Duration(k/ndev) * day)
		tr := trips.Trip{StoreID: store, ClientVersion: "test"}
		for _, st := range s.Steps {
			tr.Steps = append(tr.Steps, trips.Step{Category: st.Category, Seconds: st.Seconds})
		}
		if err := svc.Record(t.Context(), hashes[k%ndev], tr); err != nil {
			t.Fatalf("trip %d: %v", k, err)
		}
	}
}

func run(t *testing.T, pool *pgxpool.Pool, at time.Time) learnjob.Result {
	t.Helper()
	res, err := learnjob.Run(t.Context(), pool, at, learn.Defaults)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

type row struct {
	ordering   []string
	source     string
	sampleSize int32
	confidence float32
	version    int32
}

func layout(t *testing.T, pool *pgxpool.Pool, scope, id string) (row, bool) {
	t.Helper()
	var r row
	var conf *float32
	err := pool.QueryRow(t.Context(), `SELECT ordering, source, sample_size, confidence, version FROM layout
		WHERE scope = $1 AND scope_id = $2`, scope, id).Scan(&r.ordering, &r.source, &r.sampleSize, &conf, &r.version)
	if err != nil {
		return r, false
	}
	if conf != nil {
		r.confidence = *conf
	}
	return r, true
}

func count(t *testing.T, pool *pgxpool.Pool, q string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), q).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRetentionDeletesOldTripsAndExpiredDevices(t *testing.T) {
	t.Parallel()
	pool := setup(t)
	record(t, pool, aldiStore, truth, 1, 1, now.Add(-91*day))
	record(t, pool, aldiStore, truth, 1, 1, now.Add(-89*day))
	res := run(t, pool, now)
	if res.TripsDeleted != 1 || res.DevicesExpired != 1 {
		t.Fatalf("%+v", res)
	}
	if count(t, pool, "SELECT count(*) FROM trip") != 1 || count(t, pool, "SELECT count(*) FROM device") != 1 {
		t.Fatal("wrong trips or devices left")
	}
	if n := count(t, pool, "SELECT count(*) FROM trip_step s LEFT JOIN trip t ON t.id = s.trip_id WHERE t.id IS NULL"); n != 0 {
		t.Fatalf("%d orphaned steps", n)
	}
}

func TestStoreLayoutPublishedAboveThresholds(t *testing.T) {
	t.Parallel()
	pool := setup(t)
	record(t, pool, aldiStore, truth, 20, 6, now.Add(-5*day))
	res := run(t, pool, now)
	r, ok := layout(t, pool, "store", aldiStore)
	if !ok || r.source != "learned" || r.sampleSize != 20 || r.confidence < 0.6 || res.Published["store"] != 1 {
		t.Fatalf("row %+v %v, result %+v", r, ok, res)
	}
	if learntest.Kendall(r.ordering, truth) > 2 {
		t.Fatalf("learned %v", r.ordering)
	}
	// 20 trips are too few for the chain or its format: the Aldi seed stays.
	if c, _ := layout(t, pool, "chain", "aldi"); c.source != "seed" {
		t.Fatalf("chain row %+v", c)
	}
	if _, ok := layout(t, pool, "chain_format", "aldi/supermarket"); ok {
		t.Fatal("format published below threshold")
	}
}

func forStore(t *testing.T, pool *pgxpool.Pool, id string) layouts.Layout {
	t.Helper()
	l, err := layouts.NewService(pool, stores.NewService(pool, nil)).ForStore(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestStoreBelowThresholdFallsBack(t *testing.T) {
	t.Parallel()
	pool := setup(t)
	record(t, pool, aldiStore, truth, 10, 5, now.Add(-5*day))
	run(t, pool, now)
	if _, ok := layout(t, pool, "store", aldiStore); ok {
		t.Fatal("published with 10 trips")
	}
	if l := forStore(t, pool, aldiStore); l.Scope != "chain" || l.ScopeID != "aldi" {
		t.Fatalf("served %s %s", l.Scope, l.ScopeID)
	}
}

func TestWithdrawnWhenDataAgesOut(t *testing.T) {
	t.Parallel()
	pool := setup(t)
	record(t, pool, aldiStore, truth, 20, 6, now.Add(-5*day))
	run(t, pool, now)
	res := run(t, pool, now.Add(91*day))
	if _, ok := layout(t, pool, "store", aldiStore); ok || res.Withdrawn["store"] != 1 {
		t.Fatalf("store row still there or not counted: %+v", res)
	}
}

func TestChainLearnedThenWithdrawnRestoresSeed(t *testing.T) {
	t.Parallel()
	pool := setup(t)
	seed, _ := layout(t, pool, "chain", "lidl")
	record(t, pool, lidlStore, truth, 40, 10, now.Add(-5*day))
	res := run(t, pool, now)
	learned, _ := layout(t, pool, "chain", "lidl")
	if learned.source != "learned" || res.Published["chain"] != 1 || res.Published["chain_format"] != 1 || res.Published["store"] != 1 {
		t.Fatalf("chain %+v, result %+v", learned, res)
	}
	res = run(t, pool, now.Add(91*day))
	back, _ := layout(t, pool, "chain", "lidl")
	if back.source != "seed" || !slices.Equal(back.ordering, seed.ordering) || back.version <= learned.version {
		t.Fatalf("chain after withdrawal %+v (seed %+v)", back, seed)
	}
	if res.Withdrawn["chain"] != 1 || res.Withdrawn["chain_format"] != 1 || res.Withdrawn["store"] != 1 {
		t.Fatalf("%+v", res)
	}
	if _, ok := layout(t, pool, "chain_format", "lidl/supermarket"); ok {
		t.Fatal("format row left")
	}
}

func TestVersionBumpsOnlyOnChange(t *testing.T) {
	t.Parallel()
	pool := setup(t)
	record(t, pool, aldiStore, truth, 20, 6, now.Add(-30*day))
	run(t, pool, now)
	first, _ := layout(t, pool, "store", aldiStore)
	run(t, pool, now)
	if again, _ := layout(t, pool, "store", aldiStore); again.version != first.version {
		t.Fatalf("version moved without a change: %d -> %d", first.version, again.version)
	}
	record(t, pool, aldiStore, learntest.Reverse(truth), 60, 15, now.Add(-4*day))
	run(t, pool, now)
	changed, ok := layout(t, pool, "store", aldiStore)
	if !ok || slices.Equal(changed.ordering, first.ordering) || changed.version != first.version+1 {
		t.Fatalf("after contrary trips: %+v (was %+v)", changed, first)
	}
}

func TestLayoutsEndpointServesLearned(t *testing.T) {
	t.Parallel()
	pool := setup(t)
	before := forStore(t, pool, aldiStore)
	record(t, pool, aldiStore, truth, 20, 6, now.Add(-5*day))
	run(t, pool, now)
	after := forStore(t, pool, aldiStore)
	if after.Scope != "store" || after.ETag() == before.ETag() || !slices.Equal(after.Ordering, func() []string {
		r, _ := layout(t, pool, "store", aldiStore)
		return r.ordering
	}()) {
		t.Fatalf("served %s, ETag %s (was %s)", after.Scope, after.ETag(), before.ETag())
	}
}

func TestConcurrentRunsDoNotOverlap(t *testing.T) {
	t.Parallel()
	pool := setup(t)
	record(t, pool, aldiStore, truth, 1, 1, now.Add(-91*day))
	conn, err := pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(t.Context(), "SELECT pg_advisory_lock(7340118)"); err != nil {
		t.Fatal(err)
	}
	if _, err := learnjob.Run(t.Context(), pool, now, learn.Defaults); !errors.Is(err, learnjob.ErrAlreadyRunning) {
		t.Fatalf("err = %v, want ErrAlreadyRunning", err)
	}
	if count(t, pool, "SELECT count(*) FROM trip") != 1 {
		t.Fatal("the second run wrote")
	}
}

func TestHandMadeLayoutIsNeverOverwritten(t *testing.T) {
	t.Parallel()
	pool := setup(t)
	hand := learntest.Reverse(truth)
	if _, err := pool.Exec(t.Context(), `INSERT INTO layout (scope, scope_id, ordering) VALUES ('store', $1, $2)`, aldiStore, hand); err != nil {
		t.Fatal(err)
	}
	record(t, pool, aldiStore, truth, 20, 6, now.Add(-5*day))
	res := run(t, pool, now)
	r, ok := layout(t, pool, "store", aldiStore)
	if !ok || r.source != "seed" || !slices.Equal(r.ordering, hand) || res.Published["store"] != 0 {
		t.Fatalf("hand-made row %+v %v, result %+v", r, ok, res)
	}
	run(t, pool, now.Add(91*day))
	if r, ok := layout(t, pool, "store", aldiStore); !ok || !slices.Equal(r.ordering, hand) {
		t.Fatal("hand-made row deleted when data aged out")
	}
}

func TestTooFewDevicesIsNotPublished(t *testing.T) {
	t.Parallel()
	pool := setup(t)
	record(t, pool, aldiStore, truth, 20, 4, now.Add(-5*day)) // 20 trips, but 4 devices < 5
	if res := run(t, pool, now); res.Published["store"] != 0 {
		t.Fatalf("%+v", res)
	}
}

func TestLowConfidenceIsNotPublished(t *testing.T) {
	t.Parallel()
	pool := setup(t)
	// Half the shoppers walk one way round, half the other: plenty of trips, no agreement.
	record(t, pool, aldiStore, truth, 12, 6, now.Add(-5*day))
	record(t, pool, aldiStore, learntest.Reverse(truth), 12, 6, now.Add(-5*day))
	if res := run(t, pool, now); res.Published["store"] != 0 {
		t.Fatalf("%+v", res)
	}
}

// A store starts from its chain's order: categories its trips never visit keep the Lidl
// seed's order (bakery before produce), not the national one (produce first).
func TestStoreLearnsFromItsChainsOrder(t *testing.T) {
	t.Parallel()
	pool := setup(t)
	var visited []string
	for _, c := range truth {
		if c != "bakery" && c != "produce" {
			visited = append(visited, c)
		}
	}
	record(t, pool, lidlStore, visited, 20, 6, now.Add(-5*day))
	run(t, pool, now)
	r, ok := layout(t, pool, "store", lidlStore)
	if !ok || slices.Index(r.ordering, "bakery") > slices.Index(r.ordering, "produce") {
		t.Fatalf("store row %+v %v", r, ok)
	}
}

// A refit on too little recent data withdraws the store's order (back to the chain's)
// rather than publishing a handful of devices' order.
func TestRefitOnThinDataWithdraws(t *testing.T) {
	t.Parallel()
	pool := setup(t)
	record(t, pool, aldiStore, truth, 20, 6, now.Add(-40*day))
	run(t, pool, now.Add(-20*day))
	if _, ok := layout(t, pool, "store", aldiStore); !ok {
		t.Fatal("not published")
	}
	record(t, pool, aldiStore, learntest.Reverse(truth), 6, 3, now.Add(-5*day))
	res := run(t, pool, now)
	if _, ok := layout(t, pool, "store", aldiStore); ok || res.Withdrawn["store"] != 1 {
		t.Fatalf("store row kept after a thin refit: %+v", res)
	}
}

func TestLockIsReleased(t *testing.T) {
	t.Parallel()
	pool := setup(t)
	run(t, pool, now)
	conn, err := pgx.Connect(t.Context(), pool.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(t.Context()) }()
	var got bool
	if err := conn.QueryRow(t.Context(), "SELECT pg_try_advisory_lock(7340118)").Scan(&got); err != nil || !got {
		t.Fatalf("lock still held after Run: %v %v", got, err)
	}
}
