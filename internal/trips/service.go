// Package trips records the order categories were ticked in during one shop: the raw
// material the nightly job learns walking orders from. A trip holds a store id, category
// ids and seconds since the first tick, and nothing else.
package trips

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"
	_ "time/tzdata" // Europe/London must resolve in the distroless image

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SporadicLemon/aisles-api/internal/catalog"
	"github.com/SporadicLemon/aisles-api/internal/devices"
	"github.com/SporadicLemon/aisles-api/internal/platform/db/dbgen"
	"github.com/SporadicLemon/aisles-api/internal/stores"
)

const (
	minSteps   = 2
	maxSteps   = 18 // every category once
	maxSeconds = 7200
	// DailyLimit is the most trips one device may upload in a London day, across stores.
	DailyLimit = 20
)

var (
	// ErrAlreadyRecorded: this device already sent a trip for this store today.
	ErrAlreadyRecorded = errors.New("trip already recorded today")
	// ErrDailyLimit: this device has sent DailyLimit trips today.
	ErrDailyLimit = errors.New("daily trip limit reached")

	versionPattern = regexp.MustCompile(`^[\x20-\x7E]{1,40}$`)
	london         = mustLondon()
	known          = func() map[string]bool {
		m := make(map[string]bool, len(catalog.Categories))
		for _, c := range catalog.Categories {
			m[c.ID] = true
		}
		return m
	}()
)

// InvalidError says which rule a trip broke. Its message is safe to show the client: it
// never echoes the trip's contents.
type InvalidError struct{ Reason string }

func (e *InvalidError) Error() string { return e.Reason }

// Step is one category, and the seconds from the trip's first tick to its first tick.
type Step struct {
	Category string `json:"category"`
	Seconds  int    `json:"seconds"`
}

// Trip is one shop as the phone reports it.
type Trip struct {
	StoreID       string `json:"store_id"`
	ClientVersion string `json:"client_version"`
	Steps         []Step `json:"steps"`
}

// Validate checks every rule that needs no database.
func (t Trip) Validate() error {
	switch {
	case !stores.ValidID(t.StoreID):
		return &InvalidError{"store_id must be a store id."}
	case !versionPattern.MatchString(t.ClientVersion):
		return &InvalidError{"client_version must be 1 to 40 printable characters."}
	case len(t.Steps) < minSteps || len(t.Steps) > maxSteps:
		return &InvalidError{fmt.Sprintf("steps must have %d to %d entries.", minSteps, maxSteps)}
	case t.Steps[0].Seconds != 0:
		return &InvalidError{"The first step's seconds must be 0."}
	}
	seen := make(map[string]bool, len(t.Steps))
	for i, s := range t.Steps {
		switch {
		case !known[s.Category]:
			return &InvalidError{fmt.Sprintf("steps[%d].category is not a category id.", i)}
		case seen[s.Category]:
			return &InvalidError{fmt.Sprintf("steps[%d].category appears twice.", i)}
		case s.Seconds < 0 || s.Seconds > maxSeconds:
			return &InvalidError{fmt.Sprintf("steps[%d].seconds must be 0 to %d.", i, maxSeconds)}
		case i > 0 && s.Seconds < t.Steps[i-1].Seconds:
			return &InvalidError{fmt.Sprintf("steps[%d].seconds goes backwards.", i)}
		}
		seen[s.Category] = true
	}
	return nil
}

// Service stores trips.
type Service struct {
	pool *pgxpool.Pool
	now  func() time.Time
}

// NewService returns a Service over pool with clock now.
func NewService(pool *pgxpool.Pool, now func() time.Time) *Service {
	return &Service{pool: pool, now: now}
}

// Record validates t and stores it for the device with hash device. Errors: *InvalidError,
// stores.ErrNotFound (unknown or closed store), ErrAlreadyRecorded, ErrDailyLimit,
// devices.ErrInvalidToken (the device was deleted or expired meanwhile).
func (s *Service) Record(ctx context.Context, device []byte, t Trip) error {
	if err := t.Validate(); err != nil {
		return err
	}
	now := s.now().UTC()
	y, m, d := now.In(london).Date()
	day := pgtype.Date{Time: time.Date(y, m, d, 0, 0, 0, 0, time.UTC), Valid: true}

	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		// Lock the device row first: parallel uploads then count one at a time, and an upload
		// racing DELETE /v1/devices/me either finishes first (and its trip is deleted) or
		// finds the device gone.
		_, err := q.LockActiveDevice(ctx, dbgen.LockActiveDeviceParams{TokenHash: device, Now: pgtype.Timestamptz{Time: now, Valid: true}})
		if errors.Is(err, pgx.ErrNoRows) {
			return devices.ErrInvalidToken
		}
		if err != nil {
			return fmt.Errorf("lock device: %w", err)
		}
		active, err := q.StoreIsActive(ctx, t.StoreID)
		if err != nil {
			return fmt.Errorf("check store: %w", err)
		}
		if !active {
			return stores.ErrNotFound
		}
		n, err := q.CountDeviceTripsOnDay(ctx, dbgen.CountDeviceTripsOnDayParams{DeviceHash: device, Day: day})
		if err != nil {
			return fmt.Errorf("count trips: %w", err)
		}
		if n >= DailyLimit {
			return ErrDailyLimit
		}
		id, err := q.InsertTrip(ctx, dbgen.InsertTripParams{
			StoreID:       t.StoreID,
			DeviceHash:    device,
			CreatedAt:     pgtype.Timestamptz{Time: now, Valid: true},
			Day:           day,
			ClientVersion: t.ClientVersion,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAlreadyRecorded
		}
		if err != nil {
			return fmt.Errorf("insert trip: %w", err)
		}
		steps := make([]dbgen.InsertTripStepsParams, len(t.Steps))
		for i, st := range t.Steps {
			steps[i] = dbgen.InsertTripStepsParams{TripID: id, Position: int32(i), CategoryID: st.Category, Seconds: int32(st.Seconds)} //nolint:gosec // bounded by Validate
		}
		if _, err := q.InsertTripSteps(ctx, steps); err != nil {
			return fmt.Errorf("insert steps: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("record trip: %w", err)
	}
	return nil
}

// UntilNextDay is how long until the daily limit resets: London midnight, at least a second.
func (s *Service) UntilNextDay() time.Duration {
	now := s.now().In(london)
	y, m, d := now.Date()
	return max(time.Second, time.Date(y, m, d+1, 0, 0, 0, 0, london).Sub(now))
}

func mustLondon() *time.Location {
	l, err := time.LoadLocation("Europe/London")
	if err != nil {
		panic(err)
	}
	return l
}
