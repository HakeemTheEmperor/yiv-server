// Command yiv is the YIV API server. main is the composition root: it loads
// config, wires the layers together, and starts listening (decisions/0009).
// For now it serves only a health check; the DB, auth, and routes arrive in
// later build steps.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/HakeemTheEmperor/yiv-server/internal/auth"
	"github.com/HakeemTheEmperor/yiv-server/internal/config"
	"github.com/HakeemTheEmperor/yiv-server/internal/service"
	"github.com/HakeemTheEmperor/yiv-server/internal/store"
	"github.com/HakeemTheEmperor/yiv-server/internal/web"
	"github.com/HakeemTheEmperor/yiv-server/migrations"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	if err := run(logger); err != nil {
		logger.Error("server exited with error", "error", err)
		os.Exit(1)
	}
}

// run wires config → server and blocks until a shutdown signal, returning any
// fatal error. Keeping the body in run (not main) lets it return errors and
// keeps main a thin shell.
func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	// Connect the pgx pool and bring the schema up to date before serving.
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := pool.Ping(ctx); err != nil {
		return err
	}

	logger.Info("running migrations")
	if err := store.Migrate(ctx, pool, migrations.FS); err != nil {
		return err
	}

	// Compose the layers: store → services + auth → web (decisions/0009).
	ps := store.New(pool)
	sessions := auth.NewSessions(cfg)
	github := auth.NewGitHub(cfg, ps, ps.DB())
	handler := web.NewServer(
		cfg,
		sessions,
		github,
		service.NewRoadmapService(ps, ps.DB()),
		service.NewItemService(ps, ps.DB()),
		service.NewUserService(ps, ps.DB()),
		logger,
	).Handler()

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	// Listen in the background so main can wait for a signal.
	serverErr := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", cfg.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	shutdown := make(chan os.Signal, 1)
	signal.Notify(shutdown, os.Interrupt, syscall.SIGTERM)

	select {
	case err := <-serverErr:
		return err
	case sig := <-shutdown:
		logger.Info("shutting down", "signal", sig.String())
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(ctx)
	}
}
