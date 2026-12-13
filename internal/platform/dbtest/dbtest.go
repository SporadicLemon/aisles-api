// Package dbtest gives each test its own migrated Postgres database.
//
// One PostGIS container starts per test binary. It holds a migrated template database, and
// every call to New clones that template, which takes milliseconds, so tests can run in
// parallel without seeing each other's rows. Testcontainers' reaper removes the container
// when the test binary exits. Tests that use New are skipped with -short.
package dbtest

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/SporadicLemon/aisles-api/internal/platform/db"
)

const (
	image    = "postgis/postgis:17-3.5-alpine"
	template = "aisles_template"
)

var (
	once    sync.Once
	adminDB string // connection string for the container's postgres database
	setup   error
	counter atomic.Int64
)

// New returns a pool on a fresh database that has every migration applied. The database is
// dropped when the test ends.
func New(t testing.TB) *pgxpool.Pool {
	t.Helper()
	if testing.Short() {
		t.Skip("needs Docker for Postgres; skipped with -short")
	}
	once.Do(func() { adminDB, setup = start() })
	if setup != nil {
		t.Fatalf("start test database: %v", setup)
	}

	ctx := context.Background()
	name := fmt.Sprintf("test_%d", counter.Add(1))
	admin, err := pgx.Connect(ctx, adminDB)
	if err != nil {
		t.Fatalf("connect to test server: %v", err)
	}
	defer func() { _ = admin.Close(ctx) }()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name+" TEMPLATE "+template); err != nil {
		t.Fatalf("create test database: %v", err)
	}

	url, err := withDatabase(adminDB, name)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	t.Cleanup(func() {
		pool.Close()
		ctx := context.Background()
		admin, err := pgx.Connect(ctx, adminDB)
		if err != nil {
			t.Errorf("connect to drop test database: %v", err)
			return
		}
		defer func() { _ = admin.Close(ctx) }()
		if _, err := admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("drop test database: %v", err)
		}
	})
	return pool
}

func start() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	container, err := postgres.Run(ctx, image,
		postgres.WithDatabase("postgres"),
		postgres.WithUsername("aisles"),
		postgres.WithPassword("aisles"),
		// postgis/postgis is only published for amd64; Docker Desktop emulates it on Apple
		// silicon, and CI runners are amd64 already.
		testcontainers.WithImagePlatform("linux/amd64"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).WithStartupTimeout(2*time.Minute)),
	)
	if err != nil {
		return "", fmt.Errorf("run postgis container: %w", err)
	}
	admin, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		return "", fmt.Errorf("container connection string: %w", err)
	}

	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		return "", fmt.Errorf("connect to container: %w", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+template); err != nil {
		return "", fmt.Errorf("create template database: %w", err)
	}
	templateURL, err := withDatabase(admin, template)
	if err != nil {
		return "", err
	}
	if err := db.Migrate(ctx, templateURL); err != nil {
		return "", fmt.Errorf("migrate template database: %w", err)
	}
	return admin, nil
}

func withDatabase(url, name string) (string, error) {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return "", fmt.Errorf("parse test database url: %w", err)
	}
	return fmt.Sprintf("postgres://%s:%s@%s:%d/%s?sslmode=disable",
		cfg.User, cfg.Password, cfg.Host, cfg.Port, name), nil
}
