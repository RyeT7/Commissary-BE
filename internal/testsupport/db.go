package testsupport

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"commissary/internal/adapter/outbound/persistence/postgres"
)

const DBEnv = "TEST_DATABASE_URL"

func RequireDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv(DBEnv)
	if url == "" {
		t.Skipf("%s not set; skipping integration test", DBEnv)
	}
	ctx := context.Background()
	pool, err := postgres.Open(ctx, url)
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	if err := postgres.Migrate(ctx, pool); err != nil {
		pool.Close()
		t.Fatalf("migrate test db: %v", err)
	}
	if _, err := pool.Exec(ctx, `TRUNCATE users, channels, videos, video_renditions, sessions,
		idempotency_keys, jobs, view_events, watch_progress, video_likes, subscriptions,
		rate_limits CASCADE`); err != nil {
		pool.Close()
		t.Fatalf("truncate test db: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}
