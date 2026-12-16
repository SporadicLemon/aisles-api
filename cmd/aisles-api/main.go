// Command aisles-api runs the Aisles HTTP API.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SporadicLemon/aisles-api/internal/devices"
	"github.com/SporadicLemon/aisles-api/internal/layouts"

	"github.com/SporadicLemon/aisles-api/internal/platform/config"
	"github.com/SporadicLemon/aisles-api/internal/platform/db"
	"github.com/SporadicLemon/aisles-api/internal/platform/middleware"
	"github.com/SporadicLemon/aisles-api/internal/platform/observability"
	"github.com/SporadicLemon/aisles-api/internal/postcodes"
	"github.com/SporadicLemon/aisles-api/internal/server"
	"github.com/SporadicLemon/aisles-api/internal/stores"
	"github.com/SporadicLemon/aisles-api/internal/trips"
)

// Set at build time via -ldflags.
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Getenv)
	stop()
	if err != nil {
		slog.New(slog.NewJSONHandler(os.Stderr, nil)).Error("server exited with error", slog.String("error", err.Error()))
		os.Exit(1)
	}
}

// run serves until ctx is cancelled. It does not migrate: aisles-admin migrate does that
// before each deploy.
func run(ctx context.Context, getenv func(string) string) error {
	cfg, err := config.Load(getenv)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	flush, err := observability.Init(cfg, "aisles-api@"+version)
	if err != nil {
		return err
	}
	defer flush()
	logger := slog.New(observability.WithLogs(ctx,
		slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel})))
	slog.SetDefault(logger)

	openCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	pool, err := db.Open(openCtx, cfg.DatabaseURL)
	cancel()
	if err != nil {
		err = fmt.Errorf("database: %w", err)
		observability.CaptureError(ctx, err)
		return err
	}
	defer pool.Close()

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           routes(cfg, pool, logger),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("starting server", slog.String("addr", srv.Addr), slog.String("version", version))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("listen: %w", err)
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	logger.Info("shutting down")
	// Cloud Run kills the container 10 s after SIGTERM; finish well inside that so the pool
	// closes and the shutdown is logged.
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	return nil
}

// routes wires every service into the router. It is separate from run so a test can check
// the real wiring.
func routes(cfg config.Config, pool *pgxpool.Pool, logger *slog.Logger) http.Handler {
	storeService := stores.NewService(pool, postcodes.New(cfg.PostcodesBaseURL, nil))
	return server.NewRouter(server.Deps{
		Version: version,
		Logger:  logger,
		Pool:    pool,
		Stores:  storeService,
		Layouts: layouts.NewService(pool, storeService),
		Devices: devices.NewService(pool, time.Now, nil),
		Trips:   trips.NewService(pool, time.Now),
		// Three registrations per IP, then one every 20 minutes.
		DeviceIssueLimiter: middleware.NewIPLimiter(1.0/1200, 3, time.Now),
		Limiter:            middleware.NewIPLimiter(cfg.RateLimitRPS, cfg.RateLimitBurst, time.Now),
		TrustedProxyHops:   cfg.TrustedProxyHops,
		CORSAllowOrigin:    cfg.CORSAllowOrigin,
	})
}
