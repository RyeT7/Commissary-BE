package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"commissary/internal/application/port"
)

type RateLimitStore struct {
	pool *pgxpool.Pool
}

func NewRateLimitStore(pool *pgxpool.Pool) *RateLimitStore { return &RateLimitStore{pool: pool} }

var _ port.RateLimitStore = (*RateLimitStore)(nil)

func (s *RateLimitStore) Update(ctx context.Context, key string, decide func(port.BucketState, bool) (port.BucketState, bool)) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)

	var (
		state port.BucketState
		found = true
	)
	err = tx.QueryRow(ctx,
		`SELECT tokens, updated_at FROM rate_limits WHERE bucket_key = $1 FOR UPDATE`, key).
		Scan(&state.Tokens, &state.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		found = false
	} else if err != nil {
		return false, err
	}

	next, allowed := decide(state, found)

	if _, err := tx.Exec(ctx,
		`INSERT INTO rate_limits (bucket_key, tokens, updated_at) VALUES ($1, $2, $3)
		 ON CONFLICT (bucket_key) DO UPDATE SET tokens = EXCLUDED.tokens, updated_at = EXCLUDED.updated_at`,
		key, next.Tokens, next.UpdatedAt); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return allowed, nil
}

func (s *RateLimitStore) DeleteStale(ctx context.Context, olderThan time.Time) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM rate_limits WHERE updated_at < $1`, olderThan)
	return err
}
