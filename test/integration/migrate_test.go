package integration

import (
	"context"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"commissary/internal/adapter/outbound/persistence/postgres"
	"commissary/internal/testsupport"
)

func TestConcurrentMigratorsDoNotRace(t *testing.T) {
	pool := testsupport.RequireDB(t)
	ctx := context.Background()

	if _, err := pool.Exec(ctx, `DROP TABLE IF EXISTS schema_migrations`); err != nil {
		t.Fatalf("reset schema_migrations: %v", err)
	}

	const replicas = 8
	errs := make([]error, replicas)
	var wg sync.WaitGroup
	start := make(chan struct{})

	for i := 0; i < replicas; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			errs[i] = postgres.Migrate(ctx, pool)
		}(i)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("replica %d failed to migrate: %v", i, err)
		}
	}

	var versions int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&versions); err != nil {
		t.Fatalf("count schema_migrations: %v", err)
	}
	if versions == 0 {
		t.Fatal("no migrations were recorded")
	}

	var duplicates int
	err := pool.QueryRow(ctx,
		`SELECT count(*) FROM (
		   SELECT version FROM schema_migrations GROUP BY version HAVING count(*) > 1
		 ) d`).Scan(&duplicates)
	if err != nil {
		t.Fatalf("check for duplicates: %v", err)
	}
	if duplicates != 0 {
		t.Errorf("%d migrations were recorded more than once", duplicates)
	}
}

func TestMigrateIsIdempotent(t *testing.T) {
	pool := testsupport.RequireDB(t)
	ctx := context.Background()

	before := countMigrations(t, pool)
	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("second migrate run failed: %v", err)
	}
	if after := countMigrations(t, pool); after != before {
		t.Errorf("re-running migrations changed the recorded count from %d to %d", before, after)
	}
}

func countMigrations(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM schema_migrations`).Scan(&n); err != nil {
		t.Fatalf("count schema_migrations: %v", err)
	}
	return n
}
