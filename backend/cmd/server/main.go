package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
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
	healthcheck := flag.Bool("healthcheck", false, "probe local /api/v1/health endpoint and exit")
	flag.Parse()
	if *healthcheck {
		if err := probeHealth(os.Getenv("HTTP_ADDR")); err != nil {
			slog.Error("healthcheck failed", "err", err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		slog.Error("server exited with error", "err", err)
		os.Exit(1)
	}
}

func probeHealth(httpAddr string) error {
	addr := strings.TrimSpace(httpAddr)
	if addr == "" {
		addr = ":8080"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		port = strings.TrimPrefix(addr, ":")
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort(host, port) + "/api/v1/health")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected health status %d", resp.StatusCode)
	}
	return nil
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

	sigCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := repo.OpenPoolWithMaxConns(sigCtx, cfg.DatabaseURL, cfg.DBMaxConns)
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := repo.RunMigrations(sigCtx, pool, cfg.SchemaSQLPath); err != nil {
		return err
	}
	if err := repo.Bootstrap(sigCtx, pool, repo.BootstrapOptions{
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
	if err := store.FailStaleRunningJobs(sigCtx); err != nil {
		slog.Warn("failed to mark stale running jobs", "err", err)
	}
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

	bgCtx, cancelBG := context.WithCancel(context.Background())
	replicator.Start(bgCtx)
	services.Storage.StartLightScrubScheduler(bgCtx, cfg.ScrubLightInterval)
	services.Upload.StartSessionReaper(bgCtx, 15*time.Minute)

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           api.NewRouter(api.Dependencies{Service: svcDeps, Services: services, Version: api.DefaultAPIVersion}),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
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
	case <-sigCtx.Done():
		// Drain active HTTP requests before stopping background workers and closing the DB pool.
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		httpErr := srv.Shutdown(shutdownCtx)
		cancelBG()
		replicator.Stop()
		return httpErr
	case err := <-errCh:
		cancelBG()
		replicator.Stop()
		return err
	}
}
