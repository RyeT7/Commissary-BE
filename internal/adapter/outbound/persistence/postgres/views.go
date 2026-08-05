package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"commissary/internal/application/port"
	"commissary/internal/domain/account"
	"commissary/internal/domain/video"
)

type ViewStore struct {
	pool *pgxpool.Pool
}

func NewViewStore(pool *pgxpool.Pool) *ViewStore { return &ViewStore{pool: pool} }

var _ port.ViewRepository = (*ViewStore)(nil)

func (s *ViewStore) Record(ctx context.Context, e port.ViewEvent) (bool, error) {
	var id int64
	err := s.pool.QueryRow(ctx,
		`INSERT INTO view_events (video_id, viewer_hash, window_start, watched_seconds)
		 VALUES ($1, $2, $3, $4)
		 ON CONFLICT (video_id, viewer_hash, window_start) DO NOTHING
		 RETURNING id`,
		string(e.VideoID), e.ViewerHash, e.WindowStart, e.WatchedSeconds).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (s *ViewStore) Rollup(ctx context.Context, batch int) (int64, error) {
	var counted int64
	err := s.pool.QueryRow(ctx,
		`WITH claimed AS (
		   UPDATE view_events SET counted = true
		   WHERE id IN (
		     SELECT id FROM view_events WHERE NOT counted
		     ORDER BY id LIMIT $1 FOR UPDATE SKIP LOCKED
		   )
		   RETURNING video_id
		 ), agg AS (
		   SELECT video_id, count(*)::bigint AS n FROM claimed GROUP BY video_id
		 ), applied AS (
		   UPDATE videos v SET views = v.views + agg.n
		   FROM agg WHERE v.id = agg.video_id
		   RETURNING agg.n
		 )
		 SELECT coalesce(sum(n), 0)::bigint FROM applied`, batch).Scan(&counted)
	if err != nil {
		return 0, err
	}
	return counted, nil
}

type WatchProgressStore struct {
	pool *pgxpool.Pool
}

func NewWatchProgressStore(pool *pgxpool.Pool) *WatchProgressStore {
	return &WatchProgressStore{pool: pool}
}

var _ port.WatchProgressRepository = (*WatchProgressStore)(nil)

func (s *WatchProgressStore) Upsert(ctx context.Context, userID account.UserID, id video.ID, position float64) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO watch_progress (user_id, video_id, position_seconds, updated_at)
		 VALUES ($1, $2, $3, now())
		 ON CONFLICT (user_id, video_id)
		 DO UPDATE SET position_seconds = EXCLUDED.position_seconds, updated_at = now()`,
		string(userID), string(id), position)
	return err
}

func (s *WatchProgressStore) Find(ctx context.Context, userID account.UserID, id video.ID) (float64, bool, error) {
	var pos float64
	err := s.pool.QueryRow(ctx,
		`SELECT position_seconds FROM watch_progress WHERE user_id = $1 AND video_id = $2`,
		string(userID), string(id)).Scan(&pos)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return pos, true, nil
}
