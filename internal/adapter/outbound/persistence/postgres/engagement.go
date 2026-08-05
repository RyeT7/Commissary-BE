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

type EngagementStore struct {
	pool *pgxpool.Pool
}

func NewEngagementStore(pool *pgxpool.Pool) *EngagementStore { return &EngagementStore{pool: pool} }

var _ port.EngagementRepository = (*EngagementStore)(nil)

func (s *EngagementStore) Like(ctx context.Context, userID account.UserID, id video.ID) (int64, error) {
	return s.toggleLike(ctx, userID, id, true)
}

func (s *EngagementStore) Unlike(ctx context.Context, userID account.UserID, id video.ID) (int64, error) {
	return s.toggleLike(ctx, userID, id, false)
}

func (s *EngagementStore) toggleLike(ctx context.Context, userID account.UserID, id video.ID, on bool) (int64, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	var changed int64
	if on {
		tag, err := tx.Exec(ctx,
			`INSERT INTO video_likes (user_id, video_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
			string(userID), string(id))
		if err != nil {
			return 0, err
		}
		changed = tag.RowsAffected()
	} else {
		tag, err := tx.Exec(ctx,
			`DELETE FROM video_likes WHERE user_id = $1 AND video_id = $2`,
			string(userID), string(id))
		if err != nil {
			return 0, err
		}
		changed = -tag.RowsAffected()
	}

	var likes int64
	if changed == 0 {
		err = tx.QueryRow(ctx, `SELECT likes FROM videos WHERE id = $1`, string(id)).Scan(&likes)
	} else {
		err = tx.QueryRow(ctx,
			`UPDATE videos SET likes = GREATEST(0, likes + $2) WHERE id = $1 RETURNING likes`,
			string(id), changed).Scan(&likes)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, video.ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	return likes, tx.Commit(ctx)
}

func (s *EngagementStore) HasLiked(ctx context.Context, userID account.UserID, id video.ID) (bool, error) {
	var one int
	err := s.pool.QueryRow(ctx,
		`SELECT 1 FROM video_likes WHERE user_id = $1 AND video_id = $2`,
		string(userID), string(id)).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (s *EngagementStore) Subscribe(ctx context.Context, userID account.UserID, channelID account.ChannelID) (int64, error) {
	return s.toggleSubscription(ctx, userID, channelID, true)
}

func (s *EngagementStore) Unsubscribe(ctx context.Context, userID account.UserID, channelID account.ChannelID) (int64, error) {
	return s.toggleSubscription(ctx, userID, channelID, false)
}

func (s *EngagementStore) toggleSubscription(ctx context.Context, userID account.UserID, channelID account.ChannelID, on bool) (int64, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	var changed int64
	if on {
		tag, err := tx.Exec(ctx,
			`INSERT INTO subscriptions (user_id, channel_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
			string(userID), string(channelID))
		if err != nil {
			return 0, err
		}
		changed = tag.RowsAffected()
	} else {
		tag, err := tx.Exec(ctx,
			`DELETE FROM subscriptions WHERE user_id = $1 AND channel_id = $2`,
			string(userID), string(channelID))
		if err != nil {
			return 0, err
		}
		changed = -tag.RowsAffected()
	}

	var count int64
	if changed == 0 {
		err = tx.QueryRow(ctx, `SELECT subscriber_count FROM channels WHERE id = $1`, string(channelID)).Scan(&count)
	} else {
		err = tx.QueryRow(ctx,
			`UPDATE channels SET subscriber_count = GREATEST(0, subscriber_count + $2)
			 WHERE id = $1 RETURNING subscriber_count`,
			string(channelID), changed).Scan(&count)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, account.ErrChannelNotFound
	}
	if err != nil {
		return 0, err
	}
	return count, tx.Commit(ctx)
}

func (s *EngagementStore) IsSubscribed(ctx context.Context, userID account.UserID, channelID account.ChannelID) (bool, error) {
	var one int
	err := s.pool.QueryRow(ctx,
		`SELECT 1 FROM subscriptions WHERE user_id = $1 AND channel_id = $2`,
		string(userID), string(channelID)).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}
