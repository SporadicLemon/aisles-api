// Package learnjob is the nightly job that learns walking orders from uploaded trips and
// publishes them as layouts: chains first, then chain formats, then single stores, each
// starting from its parent's order. It also enforces retention: expired devices and trips
// over 90 days old are deleted.
package learnjob

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SporadicLemon/aisles-api/internal/learn"
	"github.com/SporadicLemon/aisles-api/internal/platform/db/dbgen"
)

// Retention is how long a trip is kept after upload.
const Retention = 90 * 24 * time.Hour

// ErrAlreadyRunning means another run holds the job's lock.
var ErrAlreadyRunning = errors.New("learn-layouts is already running")

// Threshold is what a learned order needs before it is published.
type Threshold struct {
	Trips, Devices int
	Confidence     float64
}

// Thresholds per scope (design §9). A chain or format speaks for many shops, so it needs more.
var Thresholds = map[string]Threshold{
	"chain":        {Trips: 40, Devices: 10, Confidence: 0.6},
	"chain_format": {Trips: 40, Devices: 10, Confidence: 0.6},
	"store":        {Trips: 15, Devices: 5, Confidence: 0.6},
}

// Result summarises a run; it is logged as one JSON line.
type Result struct {
	DevicesExpired int64          `json:"devices_expired"`
	TripsDeleted   int64          `json:"trips_deleted"`
	Published      map[string]int `json:"published"` // by scope
	Withdrawn      map[string]int `json:"withdrawn"` // by scope
	Refits         int            `json:"refits"`
}

type key struct{ scope, id string }

// Run does one nightly pass at time now. Each step commits on its own, so a failure late in
// the run keeps the earlier steps' work.
func Run(ctx context.Context, pool *pgxpool.Pool, now time.Time, p learn.Params) (Result, error) {
	res := Result{Published: map[string]int{}, Withdrawn: map[string]int{}}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return res, fmt.Errorf("acquire connection: %w", err)
	}
	defer conn.Release()
	q := dbgen.New(conn)
	locked, err := q.TryLockLearn(ctx)
	if err != nil {
		return res, fmt.Errorf("lock: %w", err)
	}
	if !locked {
		return res, ErrAlreadyRunning
	}
	defer func() {
		// A connection still holding the lock must not go back to the pool.
		if unlocked, err := q.UnlockLearn(context.WithoutCancel(ctx)); err != nil || !unlocked {
			_ = conn.Hijack().Close(context.WithoutCancel(ctx))
		}
	}()

	ts := pgtype.Timestamptz{Time: now, Valid: true}
	if err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		qt := dbgen.New(tx)
		if res.DevicesExpired, err = qt.DeleteExpiredDevices(ctx, ts); err != nil {
			return fmt.Errorf("delete expired devices: %w", err)
		}
		if res.TripsDeleted, err = qt.DeleteTripsBefore(ctx, pgtype.Timestamptz{Time: now.Add(-Retention), Valid: true}); err != nil {
			return fmt.Errorf("delete old trips: %w", err)
		}
		return nil
	}); err != nil {
		return res, fmt.Errorf("retention: %w", err)
	}

	s, err := load(ctx, q, now)
	if err != nil {
		return res, err
	}
	for _, step := range []struct {
		scope  string
		groups map[string][]learn.Trip
		parent func(id string) []string
	}{
		{"chain", s.byChain, func(id string) []string { return s.first(key{"seed_chain", id}, key{"national", "gb"}) }},
		{"chain_format", s.byFormat, func(id string) []string {
			return s.first(key{"chain", s.chainOf[id]}, key{"national", "gb"})
		}},
		{"store", s.byStore, func(id string) []string {
			return s.first(key{"chain_format", s.formatOf[id]}, key{"chain", s.chainOf[id]}, key{"national", "gb"})
		}},
	} {
		if err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			return s.publish(ctx, dbgen.New(tx), step.scope, step.groups, step.parent, now, p, &res)
		}); err != nil {
			return res, fmt.Errorf("learn %s layouts: %w", step.scope, err)
		}
	}
	return res, nil
}

// state is everything a run reads up front, kept current as layouts are published so each
// scope starts from its parent's newest order.
type state struct {
	layouts  map[key][]string // current layout rows, plus "seed_chain" seeds
	learned  map[key]bool     // rows the job owns (source 'learned')
	seeds    map[key][]string
	byChain  map[string][]learn.Trip
	byFormat map[string][]learn.Trip
	byStore  map[string][]learn.Trip
	chainOf  map[string]string // format or store id -> chain
	formatOf map[string]string // store id -> chain/format
}

func (s *state) first(keys ...key) []string {
	for _, k := range keys {
		if o, ok := s.layouts[k]; ok {
			return o
		}
	}
	return nil
}

func load(ctx context.Context, q *dbgen.Queries, now time.Time) (*state, error) {
	s := &state{
		layouts: map[key][]string{}, learned: map[key]bool{}, seeds: map[key][]string{},
		byChain: map[string][]learn.Trip{}, byFormat: map[string][]learn.Trip{}, byStore: map[string][]learn.Trip{},
		chainOf: map[string]string{}, formatOf: map[string]string{},
	}
	rows, err := q.AllLayouts(ctx)
	if err != nil {
		return nil, fmt.Errorf("read layouts: %w", err)
	}
	for _, r := range rows {
		s.layouts[key{r.Scope, r.ScopeID}] = r.Ordering
		s.learned[key{r.Scope, r.ScopeID}] = r.Source == "learned"
	}
	seeds, err := q.AllSeeds(ctx)
	if err != nil {
		return nil, fmt.Errorf("read seeds: %w", err)
	}
	for _, r := range seeds {
		s.seeds[key{r.Scope, r.ScopeID}] = r.Ordering
		if r.Scope == "chain" {
			s.layouts[key{"seed_chain", r.ScopeID}] = r.Ordering
		}
	}
	steps, err := q.TripStepsSince(ctx, pgtype.Timestamptz{Time: now.Add(-Retention), Valid: true})
	if err != nil {
		return nil, fmt.Errorf("read trips: %w", err)
	}
	var cur *learn.Trip
	var curStore string
	flush := func() {
		if cur == nil {
			return
		}
		chain, format := s.chainOf[curStore], s.formatOf[curStore]
		s.byStore[curStore] = append(s.byStore[curStore], *cur)
		s.byFormat[format] = append(s.byFormat[format], *cur)
		s.byChain[chain] = append(s.byChain[chain], *cur)
	}
	var curID pgtype.UUID
	for _, r := range steps {
		if cur == nil || r.TripID != curID {
			flush()
			curID, curStore = r.TripID, r.StoreID
			format := r.ChainID + "/" + r.Format
			s.chainOf[r.StoreID], s.formatOf[r.StoreID], s.chainOf[format] = r.ChainID, format, r.ChainID
			cur = &learn.Trip{Device: hex.EncodeToString(r.DeviceHash), At: r.CreatedAt.Time}
		}
		cur.Steps = append(cur.Steps, learn.Step{Category: r.CategoryID, Seconds: int(r.Seconds)})
	}
	flush()
	return s, nil
}

// publish learns every group of one scope, publishes those over the threshold and
// withdraws the job's earlier rows for the rest.
func (s *state) publish(ctx context.Context, q *dbgen.Queries, scope string, groups map[string][]learn.Trip,
	parent func(string) []string, now time.Time, p learn.Params, res *Result,
) error {
	th := Thresholds[scope]
	ts := pgtype.Timestamptz{Time: now, Valid: true}
	published := map[string]bool{}
	for id, trips := range groups {
		prior := parent(id)
		if prior == nil {
			continue // no national layout: nothing to learn against
		}
		r := learn.Order(trips, prior, now, p)
		if r.Trips < th.Trips || r.Devices < th.Devices || r.Confidence < th.Confidence {
			continue
		}
		n, err := q.UpsertLearnedLayout(ctx, dbgen.UpsertLearnedLayoutParams{
			Scope: scope, ScopeID: id, Ordering: r.Ordering,
			Confidence: pgtype.Float4{Float32: float32(r.Confidence), Valid: true},
			SampleSize: int32(min(r.Trips, 1<<31-1)), //nolint:gosec // bounded above
			Now:        ts,
		})
		if err != nil {
			return fmt.Errorf("publish %s %s: %w", scope, id, err)
		}
		if n == 0 {
			continue // a hand-made row: it stays, and stays the children's prior
		}
		k := key{scope, id}
		s.layouts[k], s.learned[k], published[id] = r.Ordering, true, true
		res.Published[scope]++
		if r.Refit {
			res.Refits++
		}
	}
	for k, owned := range s.learned {
		if k.scope != scope || !owned || published[k.id] {
			continue
		}
		if seed, ok := s.seeds[k]; ok {
			if err := q.RestoreSeedLayout(ctx, dbgen.RestoreSeedLayoutParams{Ordering: seed, Now: ts, Scope: k.scope, ScopeID: k.id}); err != nil {
				return fmt.Errorf("restore %s %s: %w", k.scope, k.id, err)
			}
			s.layouts[k] = seed
		} else {
			if err := q.DeleteLearnedLayout(ctx, dbgen.DeleteLearnedLayoutParams{Scope: k.scope, ScopeID: k.id}); err != nil {
				return fmt.Errorf("withdraw %s %s: %w", k.scope, k.id, err)
			}
			delete(s.layouts, k)
		}
		s.learned[k] = false
		res.Withdrawn[scope]++
	}
	return nil
}
