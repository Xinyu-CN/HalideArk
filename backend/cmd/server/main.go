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

	"luminavault/backend/internal/api"
	"luminavault/backend/internal/auth"
	"luminavault/backend/internal/cache"
	"luminavault/backend/internal/config"
	"luminavault/backend/internal/domain"
	"luminavault/backend/internal/mediapipe"
	"luminavault/backend/internal/repo"
	"luminavault/backend/internal/scrubber"
	"luminavault/backend/internal/service"
	"luminavault/backend/internal/storage"
	"luminavault/backend/internal/watermark"
)

func main() {
	if err := run(); err != nil {
		slog.Error("server exited with error", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	if cfg.JWTSecretGenerated {
		slog.Warn("JWT_SECRET not configured; generated ephemeral secret for this process")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := repo.OpenPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := repo.RunMigrations(ctx, pool, cfg.SchemaSQLPath); err != nil {
		return err
	}
	if err := repo.Bootstrap(ctx, pool, repo.BootstrapOptions{
		AdminUsername:    cfg.AdminUsername,
		AdminPassword:    cfg.AdminPassword,
		LocalStorageRoot: cfg.LocalStorageRoot,
	}); err != nil {
		return err
	}

	shareLRU, err := cache.OpenDiskLRU(cfg.ShareLRUDir, cfg.ShareLRUMaxBytes)
	if err != nil {
		return err
	}
	derivatives, err := cache.NewDerivativeStore(cfg.DerivativeCacheDir)
	if err != nil {
		return err
	}

	store := repo.NewStore(pool)
	tokens := auth.NewManager(cfg.JWTSecret, cfg.JWTAccessTTL, cfg.JWTRefreshTTL)
	storage.SetTempDir(cfg.UploadTmpDir)
	driverBuilder := storage.NewCachedDriverBuilder(storage.NewDriver)

	var services *service.Services
	replicator := storage.NewAsyncReplicationManager(
		driverBuilder,
		func(cbCtx context.Context, task domain.ReplicationTask, status domain.ReplicaStatus, actualSize *int64, errMsg string) error {
			return services.Storage.HandleReplicationCallback(cbCtx, task, status, actualSize, errMsg)
		},
		cfg.ReplicationConcurrency,
		cfg.ReplicationQueueSize,
	)

	svcDeps := service.Dependencies{
		Config:          cfg,
		Store:           store,
		Tokens:          tokens,
		ShareCache:      cache.NewTTLCache[string](4096),
		LoginLimiter:    cache.NewRateLimiter(cfg.LoginRateLimit, cfg.LoginRateWindow),
		ShareLimiter:    cache.NewRateLimiter(cfg.ShareUnlockRateLimit, cfg.ShareUnlockRateWindow),
		ShareLRU:        shareLRU,
		Derivatives:     derivatives,
		MediaProcessor:  mediapipe.New(),
		LivePhotoPairer: mediapipe.NewLivePhotoPairer(),
		Watermarker:     watermark.New(),
		DriverBuilder:   driverBuilder,
		PathResolver:    storage.RelativePathResolver{},
		Replicator:      replicator,
		Scrubber:        scrubber.New(driverBuilder).WithTempDir(cfg.UploadTmpDir),
	}
	services = service.NewServices(svcDeps)
	replicator.Start(ctx)
	defer replicator.Stop()
	services.Storage.StartLightScrubScheduler(ctx, cfg.ScrubLightInterval)
	services.Upload.StartSessionReaper(ctx, 15*time.Minute)

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           api.NewRouter(api.Dependencies{Service: svcDeps, Services: services, Version: api.DefaultAPIVersion}),
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("starting HalideArk server", "addr", cfg.HTTPAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	case err := <-errCh:
		return err
	}
}
