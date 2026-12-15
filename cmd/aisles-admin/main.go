// Command aisles-admin runs maintenance jobs: database migrations and the weekly
// OpenStreetMap store import. Cloud Run runs it as a job from the API's image.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/SporadicLemon/aisles-api/internal/importer"
	"github.com/SporadicLemon/aisles-api/internal/learn"
	"github.com/SporadicLemon/aisles-api/internal/learnjob"
	"github.com/SporadicLemon/aisles-api/internal/platform/config"
	"github.com/SporadicLemon/aisles-api/internal/platform/db"
	"github.com/SporadicLemon/aisles-api/internal/platform/observability"
)

const usage = `usage: aisles-admin <command>

commands:
  migrate         apply database migrations
  import-stores   import UK stores from OpenStreetMap (Overpass)
  learn-layouts   learn walking orders from uploaded trips; delete expired data
`

// Set at build time via -ldflags; it names the release in Sentry.
var version = "dev"

var (
	errUsage      = errors.New("unknown command")
	errIncomplete = errors.New("import looked incomplete")
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Getenv, os.Stdout)
	stop()
	if err != nil {
		slog.New(slog.NewJSONHandler(os.Stderr, nil)).Error("aisles-admin failed", slog.String("error", err.Error()))
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, out io.Writer) error {
	if len(args) != 1 || (args[0] != "migrate" && args[0] != "import-stores" && args[0] != "learn-layouts") {
		_, _ = fmt.Fprint(out, usage)
		return errUsage
	}
	cfg, err := config.Load(getenv)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	flush, err := observability.Init(cfg, "aisles-admin@"+version)
	if err != nil {
		return err
	}
	defer flush()
	log := slog.New(observability.WithLogs(ctx, slog.NewJSONHandler(out, &slog.HandlerOptions{Level: cfg.LogLevel})))

	switch args[0] {
	case "migrate":
		if err := db.Migrate(ctx, cfg.DatabaseURL); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
		log.InfoContext(ctx, "migrations applied")
		return nil
	case "learn-layouts":
		err := observability.WithCheckIn("layout-learn-"+cfg.SentryEnvironment, cfg.LearnSchedule, func() error {
			return learnLayouts(ctx, cfg, log)
		})
		observability.CaptureError(ctx, err)
		return err
	default: // import-stores
		err := observability.WithCheckIn("store-import-"+cfg.SentryEnvironment, cfg.ImportSchedule, func() error {
			return importStores(ctx, cfg, log)
		})
		observability.CaptureError(ctx, err)
		return err
	}
}

func learnLayouts(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	res, err := learnjob.Run(ctx, pool, time.Now(), learn.Defaults)
	if err != nil {
		return fmt.Errorf("learn layouts: %w", err)
	}
	b, _ := json.Marshal(res)
	log.InfoContext(ctx, "layouts learned", slog.String("result", string(b)))
	return nil
}

func importStores(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer pool.Close()
	res, err := importer.Run(ctx, pool, importer.NewOverpass(cfg.OverpassURL, nil), time.Now)
	if err != nil {
		return fmt.Errorf("import stores: %w", err)
	}
	b, _ := json.Marshal(res)
	log.InfoContext(ctx, "stores imported", slog.String("result", string(b)))
	return importResultError(res)
}

// importResultError fails the job when the import looked incomplete. The stores it did see
// are saved, but none were deactivated, so a failing job is how anyone finds out (and
// Cloud Run retries it).
func importResultError(res importer.Result) error {
	if res.Skipped {
		return fmt.Errorf("%w: kept %d stores, under 80%% of those active; nothing deactivated", errIncomplete, res.Kept)
	}
	return nil
}
