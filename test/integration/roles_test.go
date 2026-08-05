package integration

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"commissary/internal/adapter/outbound/persistence/postgres"
	"commissary/internal/testsupport"
)

const testLoginRole = "commissary_role_test"

func appRolePool(t *testing.T, admin *pgxpool.Pool) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()

	dropTestRole(t, admin)
	if _, err := admin.Exec(ctx,
		`CREATE ROLE `+testLoginRole+` LOGIN PASSWORD 'role-test'`); err != nil {
		t.Fatalf("create login role: %v", err)
	}
	if _, err := admin.Exec(ctx, `GRANT commissary_app TO `+testLoginRole); err != nil {
		t.Fatalf("grant commissary_app: %v", err)
	}
	t.Cleanup(func() { dropTestRole(t, admin) })

	raw := os.Getenv(testsupport.DBEnv)
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %s: %v", testsupport.DBEnv, err)
	}
	parsed.User = url.UserPassword(testLoginRole, "role-test")

	pool, err := postgres.Open(ctx, parsed.String())
	if err != nil {
		t.Fatalf("open pool as %s: %v", testLoginRole, err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func dropTestRole(t *testing.T, admin *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	_, _ = admin.Exec(ctx, `DROP OWNED BY `+testLoginRole)
	_, _ = admin.Exec(ctx, `DROP ROLE IF EXISTS `+testLoginRole)
}

func TestAppRoleCanReadAndWriteData(t *testing.T) {
	admin := testsupport.RequireDB(t)
	app := appRolePool(t, admin)
	ctx := context.Background()

	var n int
	if err := app.QueryRow(ctx, `SELECT count(*) FROM videos`).Scan(&n); err != nil {
		t.Errorf("app role cannot SELECT from videos: %v", err)
	}
	if _, err := app.Exec(ctx, `DELETE FROM view_events WHERE video_id = 'nonexistent'`); err != nil {
		t.Errorf("app role cannot DELETE: %v", err)
	}
	if _, err := app.Exec(ctx,
		`INSERT INTO jobs (kind, payload) VALUES ('role.probe', '\x')`); err != nil {
		t.Errorf("app role cannot INSERT (needs USAGE on the jobs id sequence): %v", err)
	}
	if _, err := admin.Exec(ctx, `DELETE FROM jobs WHERE kind = 'role.probe'`); err != nil {
		t.Fatalf("cleanup probe job: %v", err)
	}
}

func TestAppRoleCannotChangeTheSchema(t *testing.T) {
	admin := testsupport.RequireDB(t)
	app := appRolePool(t, admin)
	ctx := context.Background()

	cases := []struct {
		name string
		sql  string
	}{
		{"create table", `CREATE TABLE role_test_table (id INT)`},
		{"drop table", `DROP TABLE videos`},
		{"add column", `ALTER TABLE videos ADD COLUMN role_test_col TEXT`},
		{"drop column", `ALTER TABLE videos DROP COLUMN title`},
		{"create index", `CREATE INDEX role_test_idx ON videos (title)`},
		{"truncate", `TRUNCATE videos`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := app.Exec(ctx, c.sql)
			if err == nil {
				t.Fatalf("the application role was allowed to run: %s", c.sql)
			}
			if !strings.Contains(strings.ToLower(err.Error()), "permission denied") &&
				!strings.Contains(strings.ToLower(err.Error()), "must be owner") {
				t.Errorf("expected a permission error, got: %v", err)
			}
		})
	}
}

func TestFutureTablesAreGrantedAutomatically(t *testing.T) {
	admin := testsupport.RequireDB(t)
	app := appRolePool(t, admin)
	ctx := context.Background()

	if _, err := admin.Exec(ctx, `CREATE TABLE IF NOT EXISTS role_test_future (id INT)`); err != nil {
		t.Fatalf("create future table: %v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), `DROP TABLE IF EXISTS role_test_future`)
	})

	var n int
	if err := app.QueryRow(ctx, `SELECT count(*) FROM role_test_future`).Scan(&n); err != nil {
		t.Errorf("ALTER DEFAULT PRIVILEGES did not cover a newly created table: %v", err)
	}
}
