package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"commissary/internal/application/port"
	"commissary/internal/domain/account"
	"commissary/internal/domain/video"
)

type VideoStore struct {
	pool *pgxpool.Pool
}

func NewVideoStore(pool *pgxpool.Pool) *VideoStore { return &VideoStore{pool: pool} }

var _ port.VideoRepository = (*VideoStore)(nil)

const videoColumns = `id, channel_id, title, description, storage_key, mime_type, size,
	thumbnail_key, thumbnail_mime, views, likes, status, failure_reason, visibility,
	duration_seconds, master_playlist_key, created_at, deleted_at`

const videoColumnsAliased = `v.id, v.channel_id, v.title, v.description, v.storage_key, v.mime_type, v.size,
	v.thumbnail_key, v.thumbnail_mime, v.views, v.likes, v.status, v.failure_reason, v.visibility,
	v.duration_seconds, v.master_playlist_key, v.created_at, v.deleted_at`

const visibleClause = `deleted_at IS NULL AND status = 'ready' AND visibility = 'public'`

func (s *VideoStore) Save(ctx context.Context, v *video.Video) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO videos (`+videoColumns+`)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)`,
		string(v.ID), v.ChannelID, v.Title, v.Description, string(v.StorageKey),
		v.MIMEType, v.Size, string(v.ThumbnailKey), v.ThumbnailMIME, v.Views, v.Likes,
		string(v.Status), v.FailureReason, string(v.Visibility), v.DurationSeconds,
		string(v.MasterPlaylistKey), v.CreatedAt, v.DeletedAt)
	return err
}

func (s *VideoStore) UpdateProcessing(ctx context.Context, v *video.Video) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	tag, err := tx.Exec(ctx,
		`UPDATE videos SET status = $2, failure_reason = $3, duration_seconds = $4,
		   master_playlist_key = $5, thumbnail_key = $6, thumbnail_mime = $7, updated_at = now()
		 WHERE id = $1`,
		string(v.ID), string(v.Status), v.FailureReason, v.DurationSeconds,
		string(v.MasterPlaylistKey), string(v.ThumbnailKey), v.ThumbnailMIME)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return video.ErrNotFound
	}

	if _, err := tx.Exec(ctx, `DELETE FROM video_renditions WHERE video_id = $1`, string(v.ID)); err != nil {
		return err
	}
	for _, r := range v.Renditions {
		if _, err := tx.Exec(ctx,
			`INSERT INTO video_renditions (video_id, name, width, height, bandwidth, codecs, playlist_key)
			 VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			string(v.ID), r.Name, r.Width, r.Height, r.Bandwidth, r.Codecs, string(r.PlaylistKey)); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *VideoStore) UpdateMetadata(ctx context.Context, v *video.Video) error {
	tag, err := s.pool.Exec(ctx,
		`UPDATE videos SET title = $2, description = $3, visibility = $4, updated_at = now()
		 WHERE id = $1 AND deleted_at IS NULL`,
		string(v.ID), v.Title, v.Description, string(v.Visibility))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return video.ErrNotFound
	}
	return nil
}

func (s *VideoStore) FindByID(ctx context.Context, id video.ID) (*video.Video, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+videoColumns+` FROM videos WHERE id = $1`, string(id))
	v, err := scanVideo(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, video.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := s.loadRenditions(ctx, v); err != nil {
		return nil, err
	}
	return v, nil
}

func (s *VideoStore) FindByIDs(ctx context.Context, ids []video.ID) (map[video.ID]*video.Video, error) {
	out := make(map[video.ID]*video.Video, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	raw := make([]string, 0, len(ids))
	for _, id := range ids {
		raw = append(raw, string(id))
	}
	rows, err := s.pool.Query(ctx, `SELECT `+videoColumns+` FROM videos WHERE id = ANY($1)`, raw)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list, err := collectVideos(rows)
	if err != nil {
		return nil, err
	}
	for _, v := range list {
		out[v.ID] = v
	}
	return out, nil
}

func (s *VideoStore) loadRenditions(ctx context.Context, v *video.Video) error {
	rows, err := s.pool.Query(ctx,
		`SELECT name, width, height, bandwidth, codecs, playlist_key
		 FROM video_renditions WHERE video_id = $1 ORDER BY bandwidth`, string(v.ID))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			r   video.Rendition
			key string
		)
		if err := rows.Scan(&r.Name, &r.Width, &r.Height, &r.Bandwidth, &r.Codecs, &key); err != nil {
			return err
		}
		r.PlaylistKey = video.StorageKey(key)
		v.Renditions = append(v.Renditions, r)
	}
	return rows.Err()
}

func (s *VideoStore) ListRecent(ctx context.Context, limit int) ([]*video.Video, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+videoColumns+` FROM videos WHERE `+visibleClause+`
		 ORDER BY created_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectVideos(rows)
}

func (s *VideoStore) ListByChannel(ctx context.Context, channelID string, includeHidden bool) ([]*video.Video, error) {
	sql := `SELECT ` + videoColumns + ` FROM videos WHERE channel_id = $1 AND ` + visibleClause + ` ORDER BY created_at DESC`
	if includeHidden {
		sql = `SELECT ` + videoColumns + ` FROM videos WHERE channel_id = $1 AND deleted_at IS NULL ORDER BY created_at DESC`
	}
	rows, err := s.pool.Query(ctx, sql, channelID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectVideos(rows)
}

func (s *VideoStore) ListBySubscriptions(ctx context.Context, userID account.UserID, limit int) ([]*video.Video, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+videoColumnsAliased+` FROM videos v
		 JOIN subscriptions s ON s.channel_id = v.channel_id
		 WHERE s.user_id = $1 AND v.deleted_at IS NULL AND v.status = 'ready' AND v.visibility = 'public'
		 ORDER BY v.created_at DESC LIMIT $2`, string(userID), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectVideos(rows)
}

func (s *VideoStore) ListStalled(ctx context.Context, olderThan time.Time, limit int) ([]*video.Video, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+videoColumns+` FROM videos
		 WHERE deleted_at IS NULL AND status IN ('pending', 'processing') AND updated_at < $1
		 ORDER BY updated_at LIMIT $2`, olderThan, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectVideos(rows)
}

func (s *VideoStore) SoftDelete(ctx context.Context, id video.ID) error {
	tag, err := s.pool.Exec(ctx,
		`UPDATE videos SET deleted_at = now() WHERE id = $1 AND deleted_at IS NULL`, string(id))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return video.ErrNotFound
	}
	return nil
}

func (s *VideoStore) Purge(ctx context.Context, id video.ID) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM videos WHERE id = $1 AND deleted_at IS NOT NULL`, string(id))
	return err
}

func (s *VideoStore) ListPurgeable(ctx context.Context, limit int) ([]*video.Video, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+videoColumns+` FROM videos WHERE deleted_at IS NOT NULL ORDER BY deleted_at LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectVideos(rows)
}

type scanner interface {
	Scan(dest ...any) error
}

func scanVideo(row scanner) (*video.Video, error) {
	var (
		id, channelID, title, description, storageKey, mimeType string
		thumbKey, thumbMIME, status, failureReason, visibility  string
		masterKey                                               string
		size, views, likes                                      int64
		duration                                                float64
		createdAt                                               time.Time
		deletedAt                                               *time.Time
	)
	if err := row.Scan(&id, &channelID, &title, &description, &storageKey, &mimeType, &size,
		&thumbKey, &thumbMIME, &views, &likes, &status, &failureReason, &visibility,
		&duration, &masterKey, &createdAt, &deletedAt); err != nil {
		return nil, err
	}
	return &video.Video{
		ID:                video.ID(id),
		ChannelID:         channelID,
		Title:             title,
		Description:       description,
		StorageKey:        video.StorageKey(storageKey),
		MIMEType:          mimeType,
		Size:              size,
		ThumbnailKey:      video.StorageKey(thumbKey),
		ThumbnailMIME:     thumbMIME,
		Views:             views,
		Likes:             likes,
		Status:            video.Status(status),
		FailureReason:     failureReason,
		Visibility:        video.Visibility(visibility),
		DurationSeconds:   duration,
		MasterPlaylistKey: video.StorageKey(masterKey),
		CreatedAt:         createdAt,
		DeletedAt:         deletedAt,
	}, nil
}

func collectVideos(rows pgx.Rows) ([]*video.Video, error) {
	result := make([]*video.Video, 0)
	for rows.Next() {
		v, err := scanVideo(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, rows.Err()
}
