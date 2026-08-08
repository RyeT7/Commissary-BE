package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"commissary/internal/adapter/outbound/blob/localfs"
	"commissary/internal/adapter/outbound/persistence/postgres"
	"commissary/internal/config"
	"commissary/internal/metrics"
)

func main() {
	migrateOnly := flag.Bool("migrate-only", false, "apply pending migrations, then exit")
	skipMigrate := flag.Bool("skip-migrate", false, "serve without applying migrations")
	flag.Parse()

	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})))

	if *migrateOnly && *skipMigrate {
		slog.Error("-migrate-only and -skip-migrate are mutually exclusive")
		os.Exit(1)
	}

	cfg, err := loadConfig()
	if err != nil {
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := postgres.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		slog.Error("invalid database config", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	if cfg.SeparateMigrationRole() {
		slog.Info("migrations will use MIGRATION_DATABASE_URL; the serving connection has no DDL rights")
	}

	if *migrateOnly {
		if err := migrateOnce(ctx, cfg, pool, migrateOnlyTimeout); err != nil {
			slog.Error("migrations failed", "err", err)
			pool.Close()
			os.Exit(1)
		}
		slog.Info("migrations up to date; exiting")
		return
	}

	var ready atomic.Bool
	if *skipMigrate {
		ready.Store(true)
		slog.Info("skipping migrations; the schema is assumed to be managed out of band")
	} else {
		go migrateUntilReady(ctx, cfg, pool, &ready)
	}

	registry := metrics.NewRegistry()
	blobs := localfs.New(cfg.BlobDir)
	transcoder := selectTranscoder(cfg, blobs)
	st := openStores(pool)
	svc := buildServices(cfg, st, blobs, transcoder)

	startWorkers(ctx, cfg, st, svc, registry, transcoderName(transcoder))
	go sweep(ctx, sweepDepsFrom(st, svc, registry))

	health := func(ctx context.Context) error {
		if !ready.Load() {
			return errors.New("not ready")
		}
		pingCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		return pool.Ping(pingCtx)
	}

	handler := newHandler(cfg, st, svc, registry, health)
	serveHTTP(ctx, cfg, handler.Routes(), stop)
}

func loadConfig() (config.Config, error) {
	loaded, err := config.LoadDotenv()
	if err != nil {
		slog.Error("could not read env file", "path", loaded.Path, "err", err)
		return config.Config{}, err
	}

	cfg := config.FromEnv()
	if loaded.Found {
		slog.Info("env file loaded", "env", cfg.Env, "path", loaded.Path,
			"applied", loaded.Loaded, "skipped", loaded.Skipped)
	} else {
		slog.Info("no env file found; using the process environment",
			"env", cfg.Env, "path", loaded.Path)
	}
	for _, w := range cfg.Warnings() {
		slog.Warn(w)
	}

	if cfg.DatabaseURL == "" {
		slog.Error("DATABASE_URL is required")
		return config.Config{}, errors.New("DATABASE_URL is required")
	}
	return cfg, nil
}
