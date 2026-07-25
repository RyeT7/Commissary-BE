package testsupport

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	inboundhttp "commissary/internal/adapter/inbound/http"
	"commissary/internal/adapter/outbound/blob/localfs"
	"commissary/internal/adapter/outbound/persistence/postgres"
	authapp "commissary/internal/application/auth"
	channelapp "commissary/internal/application/channel"
	videoapp "commissary/internal/application/video"
)

func NewServer(t *testing.T, pool *pgxpool.Pool) *httptest.Server {
	t.Helper()
	blobs := localfs.New(t.TempDir())

	authSvc := authapp.NewService(
		postgres.NewAccountStore(pool),
		postgres.NewUserStore(pool),
		postgres.NewSessionStore(pool),
	)
	videoSvc := videoapp.NewService(postgres.NewVideoStore(pool), blobs)
	channelSvc := channelapp.NewService(postgres.NewChannelStore(pool))

	handler := inboundhttp.NewHandler(authSvc, videoSvc, channelSvc, inboundhttp.Options{
		AllowedOrigin:  "http://localhost:5173",
		MaxUploadBytes: 100 << 20,
		Health:         func(ctx context.Context) error { return pool.Ping(ctx) },
		IsUnavailable:  postgres.IsUnavailable,
		Idempotency:    postgres.NewIdempotencyStore(pool),
	})

	srv := httptest.NewServer(handler.Routes())
	t.Cleanup(srv.Close)
	return srv
}
