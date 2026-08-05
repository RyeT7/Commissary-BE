package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"commissary/internal/application/port"
)

type JobStore struct {
	pool *pgxpool.Pool
}

func NewJobStore(pool *pgxpool.Pool) *JobStore { return &JobStore{pool: pool} }

var _ port.JobQueue = (*JobStore)(nil)

func (s *JobStore) Enqueue(ctx context.Context, req port.EnqueueRequest) error {
	runAt := req.RunAt
	if runAt.IsZero() {
		runAt = time.Now().UTC()
	}
	maxAttempts := req.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	var dedupe *string
	if req.DedupeKey != "" {
		dedupe = &req.DedupeKey
	}

	_, err := s.pool.Exec(ctx,
		`INSERT INTO jobs (kind, payload, run_at, max_attempts, dedupe_key)
		 VALUES ($1, $2, $3, $4, $5)`,
		req.Kind, req.Payload, runAt, maxAttempts, dedupe)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "jobs_dedupe_idx" {
		return nil
	}
	return err
}

func (s *JobStore) Claim(ctx context.Context, kinds []string, lease time.Duration) (port.Job, bool, error) {
	row := s.pool.QueryRow(ctx,
		`UPDATE jobs SET
		   status = 'running',
		   attempts = attempts + 1,
		   locked_until = now() + $2::interval,
		   updated_at = now()
		 WHERE id = (
		   SELECT id FROM jobs
		   WHERE kind = ANY($1)
		     AND (
		       (status = 'queued' AND run_at <= now())
		       OR (status = 'running' AND locked_until < now())
		     )
		   ORDER BY run_at
		   FOR UPDATE SKIP LOCKED
		   LIMIT 1
		 )
		 RETURNING id, kind, payload, attempts`,
		kinds, lease.String())

	var job port.Job
	err := row.Scan(&job.ID, &job.Kind, &job.Payload, &job.Attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return port.Job{}, false, nil
	}
	if err != nil {
		return port.Job{}, false, err
	}
	return job, true, nil
}

func (s *JobStore) Complete(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx,
		`UPDATE jobs SET status = 'done', locked_until = NULL, last_error = '', updated_at = now()
		 WHERE id = $1`, id)
	return err
}

func (s *JobStore) Retry(ctx context.Context, id int64, runAt time.Time, reason string) error {
	_, err := s.pool.Exec(ctx,
		`UPDATE jobs SET
		   status = CASE WHEN attempts >= max_attempts THEN 'dead' ELSE 'queued' END,
		   run_at = $2,
		   locked_until = NULL,
		   last_error = $3,
		   updated_at = now()
		 WHERE id = $1`, id, runAt, truncateError(reason))
	return err
}

func (s *JobStore) Fail(ctx context.Context, id int64, reason string) error {
	_, err := s.pool.Exec(ctx,
		`UPDATE jobs SET status = 'dead', locked_until = NULL, last_error = $2, updated_at = now()
		 WHERE id = $1`, id, truncateError(reason))
	return err
}

func (s *JobStore) Depth(ctx context.Context) (map[string]int64, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT kind || ':' || status, count(*) FROM jobs
		 WHERE status IN ('queued', 'running', 'dead') GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var (
			key string
			n   int64
		)
		if err := rows.Scan(&key, &n); err != nil {
			return nil, err
		}
		out[key] = n
	}
	return out, rows.Err()
}

func (s *JobStore) DeleteFinished(ctx context.Context, olderThan time.Time) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM jobs WHERE status = 'done' AND updated_at < $1`, olderThan)
	return err
}

func truncateError(s string) string {
	const max = 2000
	if len(s) > max {
		return s[:max]
	}
	return s
}
