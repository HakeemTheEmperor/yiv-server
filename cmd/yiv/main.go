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
	"github.com/HakeemTheEmperor/yiv-server/internal/blob"
	"github.com/HakeemTheEmperor/yiv-server/internal/config"
	githubapi "github.com/HakeemTheEmperor/yiv-server/internal/github"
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

	// Image storage backend (local in dev, S3-compatible in prod — decisions/0011).
	blobs, err := blob.New(ctx, blob.Options{
		Backend:         cfg.StorageBackend,
		LocalRoot:       cfg.BlobLocalRoot,
		Endpoint:        cfg.S3Endpoint,
		Region:          cfg.S3Region,
		Bucket:          cfg.S3Bucket,
		AccessKeyID:     cfg.S3AccessKeyID,
		SecretAccessKey: cfg.S3SecretAccessKey,
		PublicBase:      cfg.S3PublicBase,
		ForcePathStyle:  cfg.S3ForcePathStyle,
	})
	if err != nil {
		return err
	}

	// Compose the layers: store → services + auth → web (decisions/0009).
	ps := store.New(pool)
	sessions := auth.NewSessions(cfg)
	github := auth.NewGitHub(cfg, ps, ps.DB())
	editions := service.NewEditionService(ps, ps.DB())
	// GitHub sync (v1.5): the connection service keeps the encrypted token and
	// revokes it on disconnect via the OAuth app; the sync service pulls PRs.
	conns := service.NewConnectionService(ps, ps.DB(), cfg.TokenEncKey, github)
	ghClient := githubapi.New()
	if cfg.GitHubGraphQLEndpoint != "" {
		ghClient.Endpoint = cfg.GitHubGraphQLEndpoint
	}
	syncer := service.NewSyncService(ps, conns, ghClient, ps.DB())
	wrapped := service.NewWrappedService(ps, editions, ps.DB(), service.WrappedThresholds{
		FullMinRecords: cfg.WrappedFullMinRecords,
		FullMinThemes:  cfg.WrappedFullMinThemes,
		MinRecords:     cfg.WrappedMinRecords,
	})
	handler := web.NewServer(
		cfg,
		sessions,
		github,
		service.NewRoadmapService(ps, ps.DB()),
		service.NewItemService(ps, editions, ps.DB()),
		service.NewUserService(ps, ps.DB()),
		editions,
		service.NewRecordService(ps, editions, ps.DB(), blobs),
		service.NewAttachmentService(ps, blobs, ps.DB()),
		conns,
		syncer,
		wrapped,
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
