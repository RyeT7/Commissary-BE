package main

import (
	"context"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"commissary/internal/adapter/outbound/persistence/postgres"
	"commissary/internal/config"
)

const migrateOnlyTimeout = 5 * time.Minute

func withMigrationPool(ctx context.Context, cfg config.Config, serving *pgxpool.Pool) (*pgxpool.Pool, func(), error) {
	if !cfg.SeparateMigrationRole() {
		return serving, func() {}, nil
	}
	pool, err := postgres.Open(ctx, cfg.MigrationDatabaseURL)
	if err != nil {
		return nil, func() {}, fmt.Errorf("open migration pool: %w", err)
	}
	return pool, pool.Close, nil
}

func migrateOnce(ctx context.Context, cfg config.Config, serving *pgxpool.Pool, timeout time.Duration) error {
	pool, release, err := withMigrationPool(ctx, cfg, serving)
	if err != nil {
		return err
	}
	defer release()

	deadline := time.Now().Add(timeout)
	backoff := time.Second
	for {
		err := postgres.Migrate(ctx, pool)
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return err
		}
		slog.Warn("migration attempt failed; retrying", "err", err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		if backoff < 10*time.Second {
			backoff *= 2
		}
	}
}

func migrateUntilReady(ctx context.Context, cfg config.Config, serving *pgxpool.Pool, ready *atomic.Bool) {
	pool, release, err := withMigrationPool(ctx, cfg, serving)
	if err != nil {
		slog.Error("cannot open the migration connection", "err", err)
		return
	}
	defer release()

	backoff := time.Second
	for {
		if err := postgres.Migrate(ctx, pool); err != nil {
			slog.Warn("migrations pending (database not reachable yet?)", "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			if backoff < 30*time.Second {
				backoff *= 2
			}
			continue
		}
		ready.Store(true)
		slog.Info("migrations applied; service ready")
		return
	}
}
