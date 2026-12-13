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
	"github.com/SporadicLemon/aisles-api/internal/platform/config"
	"github.com/SporadicLemon/aisles-api/internal/platform/db"
)

const usage = `usage: aisles-admin <command>

commands:
  migrate         apply database migrations
  import-stores   import UK stores from OpenStreetMap (Overpass)
`

var errUsage = errors.New("unknown command")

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
	if len(args) != 1 || (args[0] != "migrate" && args[0] != "import-stores") {
		_, _ = fmt.Fprint(out, usage)
		return errUsage
	}
	cfg, err := config.Load(getenv)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	log := slog.New(slog.NewJSONHandler(out, &slog.HandlerOptions{Level: cfg.LogLevel}))

	switch args[0] {
	case "migrate":
		if err := db.Migrate(ctx, cfg.DatabaseURL); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
		log.InfoContext(ctx, "migrations applied")
		return nil
	default: // import-stores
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
		if res.Skipped {
			log.WarnContext(ctx, "import held under 80% of active stores; nothing deactivated", slog.String("result", string(b)))
		} else {
			log.InfoContext(ctx, "stores imported", slog.String("result", string(b)))
		}
		return nil
	}
}
