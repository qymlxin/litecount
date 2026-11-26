package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"litecount/internal/config"
	"litecount/internal/guard"
	"litecount/internal/manifest"
	"litecount/internal/server"
	"litecount/internal/store"
)

func main() {
	configPath := flag.String("config", "./config.toml", "path to TOML configuration file")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))

	cfg, err := config.LoadFile(*configPath)
	if err != nil {
		logger.Error("invalid configuration", "config", *configPath, "error", err)
		os.Exit(1)
	}
	logger.Info("loaded configuration", "config", *configPath)

	if len(cfg.StatsSalt) < 16 {
		logger.Warn("security.stats_salt is shorter than 16 characters; use a strong random secret in production")
	}

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		logger.Error("failed to open SQLite store", "db_path", cfg.DBPath, "error", err)
		os.Exit(1)
	}
	defer func() {
		if err := st.Close(); err != nil {
			logger.Error("failed to close SQLite store", "error", err)
		}
	}()

	var cacheRef *server.OverviewCache
	var manifestMgr *manifest.Manager
	if cfg.ManifestPath != "" {
		manifestMgr, err = manifest.New(
			cfg.ManifestPath,
			cfg.ManifestReloadInterval,
			func() {
				if cacheRef != nil {
					cacheRef.Invalidate()
				}
			},
			logger,
		)
		if err != nil {
			logger.Error("failed to load manifest", "manifest_path", cfg.ManifestPath, "error", err)
			os.Exit(1)
		}
		defer manifestMgr.Close()
		logger.Info("loaded content manifest", "path", cfg.ManifestPath, "entries", len(manifestMgr.Snapshot().Entries))
	}

	cacheRef = server.NewOverviewCache(
		st,
		manifestMgr,
		cfg.AllowedPathPrefixes,
		cfg.HotLimit,
		cfg.ColdLimit,
		cfg.ColdIncludeZero,
		cfg.CacheTTL,
	)

	cooldownCleanup := cfg.CooldownDuration / 3
	if cooldownCleanup < time.Minute {
		cooldownCleanup = time.Minute
	}
	cooldown := guard.NewCooldown(cfg.CooldownDuration, cooldownCleanup)
	defer cooldown.Close()

	rateLimiter := guard.NewIPRateLimiter(cfg.RateLimitRPS, cfg.RateLimitBurst, 10*time.Minute, 2*time.Minute)
	defer rateLimiter.Close()

	srv := server.New(server.Dependencies{
		Config:      cfg,
		Store:       st,
		Manifest:    manifestMgr,
		Cooldown:    cooldown,
		RateLimiter: rateLimiter,
		Cache:       cacheRef,
		Logger:      logger,
	})

	httpSrv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv.Handler(),
		ReadTimeout:       5 * time.Second,
		ReadHeaderTimeout: 3 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    8192,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("litecount listening",
			"addr", cfg.ListenAddr,
			"api_prefix", cfg.APIPrefix,
			"db_path", cfg.DBPath,
			"strict_manifest", cfg.StrictManifest,
		)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-errCh:
		if err != nil {
			logger.Error("http server error", "error", err)
			os.Exit(1)
		}
	case sig := <-sigCh:
		logger.Info("shutting down gracefully", "signal", sig.String())
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpSrv.Shutdown(ctx); err != nil {
			logger.Error("http server shutdown error", "error", err)
		}
	}
}
