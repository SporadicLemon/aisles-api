// Package devices issues anonymous, expiring device tokens and checks them. Phones use a
// token to upload trips; the server keeps only its SHA-256, never the token itself.
package devices

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SporadicLemon/aisles-api/internal/platform/db/dbgen"
)

// TokenLifetime is how long a token works. Phones register again after it, which
// rotates the identifier their trips are linked to (design §12).
const TokenLifetime = 90 * 24 * time.Hour

// ErrInvalidToken means the token is malformed, unknown or expired.
var ErrInvalidToken = errors.New("invalid device token")

// 32 random bytes, base64url without padding.
var tokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// Service issues, checks and deletes device tokens.
type Service struct {
	pool   *pgxpool.Pool
	now    func() time.Time
	random io.Reader
}

// NewService returns a Service over pool. now is the clock; random is the token source,
// crypto/rand when nil.
func NewService(pool *pgxpool.Pool, now func() time.Time, random io.Reader) *Service {
	if random == nil {
		random = rand.Reader
	}
	return &Service{pool: pool, now: now, random: random}
}

// Issue creates a device and returns its token and expiry. Only the token's hash is stored.
func (s *Service) Issue(ctx context.Context) (token string, expiresAt time.Time, err error) {
	raw := make([]byte, 32)
	if _, err := io.ReadFull(s.random, raw); err != nil {
		return "", time.Time{}, fmt.Errorf("make token: %w", err)
	}
	token = base64.RawURLEncoding.EncodeToString(raw)
	now := s.now().UTC().Truncate(time.Second)
	expiresAt = now.Add(TokenLifetime)
	err = dbgen.New(s.pool).InsertDevice(ctx, dbgen.InsertDeviceParams{
		TokenHash: Hash(token),
		CreatedAt: pgtype.Timestamptz{Time: now, Valid: true},
		ExpiresAt: pgtype.Timestamptz{Time: expiresAt, Valid: true},
	})
	if err != nil {
		return "", time.Time{}, fmt.Errorf("store device: %w", err)
	}
	return token, expiresAt, nil
}

// Lookup returns the stored hash for a live token, or ErrInvalidToken.
func (s *Service) Lookup(ctx context.Context, token string) ([]byte, error) {
	if !tokenPattern.MatchString(token) {
		return nil, ErrInvalidToken
	}
	hash := Hash(token)
	ok, err := dbgen.New(s.pool).DeviceActive(ctx, dbgen.DeviceActiveParams{
		TokenHash: hash,
		Now:       pgtype.Timestamptz{Time: s.now(), Valid: true},
	})
	if err != nil {
		return nil, fmt.Errorf("look up device: %w", err)
	}
	if !ok {
		return nil, ErrInvalidToken
	}
	return hash, nil
}

// Delete removes the device and every trip it uploaded, in one transaction.
func (s *Service) Delete(ctx context.Context, hash []byte) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		// Device row first: deleting it waits for any upload holding its lock, so the trip
		// delete below (a new snapshot under READ COMMITTED) sees that upload's trip.
		if err := q.DeleteDevice(ctx, hash); err != nil {
			return fmt.Errorf("delete device row: %w", err)
		}
		if err := q.DeleteDeviceTrips(ctx, hash); err != nil {
			return fmt.Errorf("delete trips: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("delete device: %w", err)
	}
	return nil
}

// Hash is what the database stores for token.
func Hash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}
