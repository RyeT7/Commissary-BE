package postgres

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"commissary/internal/application/port"
	"commissary/internal/domain/video"
)

type SearchStore struct {
	pool *pgxpool.Pool
}

func NewSearchStore(pool *pgxpool.Pool) *SearchStore { return &SearchStore{pool: pool} }

var _ port.SearchIndex = (*SearchStore)(nil)

func (s *SearchStore) Search(ctx context.Context, query string, limit int) ([]video.ID, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id FROM videos
		 WHERE search_tsv @@ websearch_to_tsquery('english', $1)
		   AND `+visibleClause+`
		 ORDER BY ts_rank(search_tsv, websearch_to_tsquery('english', $1)) DESC, created_at DESC
		 LIMIT $2`, query, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	ids := make([]video.ID, 0, limit)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, video.ID(id))
	}
	return ids, rows.Err()
}
