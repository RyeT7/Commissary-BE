package testsupport

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	inboundhttp "commissary/internal/adapter/inbound/http"
	"commissary/internal/adapter/outbound/blob/localfs"
	"commissary/internal/adapter/outbound/persistence/postgres"
	"commissary/internal/adapter/outbound/transcode/passthrough"
	authapp "commissary/internal/application/auth"
	channelapp "commissary/internal/application/channel"
	"commissary/internal/application/jobs"
	"commissary/internal/application/ratelimit"
	videoapp "commissary/internal/application/video"
	"commissary/internal/metrics"
)

type Harness struct {
	Server     *httptest.Server
	Runner     *jobs.Runner
	Processor  *videoapp.Processor
	Catalog    *videoapp.Catalog
	Engagement *videoapp.Engagement
	Reconciler *videoapp.Reconciler
	Queue      *postgres.JobStore
}

func NewHarness(t *testing.T, pool *pgxpool.Pool) *Harness {
	t.Helper()
	blobs := localfs.New(t.TempDir())

	queue := postgres.NewJobStore(pool)
	videoStore := postgres.NewVideoStore(pool)
	engagement := postgres.NewEngagementStore(pool)

	authSvc := authapp.NewService(
		postgres.NewAccountStore(pool),
		postgres.NewUserStore(pool),
		postgres.NewSessionStore(pool),
	)
	views := postgres.NewViewStore(pool)
	progress := postgres.NewWatchProgressStore(pool)

	catalog := videoapp.NewCatalog(videoapp.CatalogDeps{
		Repo:     videoStore,
		Blobs:    blobs,
		Queue:    queue,
		Search:   postgres.NewSearchStore(pool),
		Progress: progress,
		Engage:   engagement,
	})
	playback := videoapp.NewPlayback(videoapp.PlaybackDeps{Repo: videoStore, Blobs: blobs})
	engagementSvc := videoapp.NewEngagement(videoapp.EngagementDeps{
		Repo:     videoStore,
		Views:    views,
		Progress: progress,
		Engage:   engagement,
	})
	reconciler := videoapp.NewReconciler(videoapp.ReconcilerDeps{
		Repo:  videoStore,
		Queue: queue,
		Views: views,
	})
	channelSvc := channelapp.NewService(postgres.NewChannelStore(pool), engagement)
	processor := videoapp.NewProcessor(videoStore, blobs, passthrough.New())

	handler := inboundhttp.NewHandler(authSvc, inboundhttp.VideoServices{
		Catalog:    catalog,
		Playback:   playback,
		Engagement: engagementSvc,
		Viewers:    videoapp.NewViewerHasher("test-salt"),
	}, channelSvc, inboundhttp.Options{
		AllowedOrigin:  "http://localhost:5173",
		MaxUploadBytes: 100 << 20,
		Health:         func(ctx context.Context) error { return pool.Ping(ctx) },
		IsUnavailable:  postgres.IsUnavailable,
		Idempotency:    postgres.NewIdempotencyStore(pool),
		Limiter:        ratelimit.NewLimiter(postgres.NewRateLimitStore(pool)),
		Metrics:        metrics.NewRegistry(),
	})

	srv := httptest.NewServer(handler.Routes())
	t.Cleanup(srv.Close)

	return &Harness{
		Server:     srv,
		Runner:     jobs.NewRunner(queue, processor.Handlers(), jobs.Options{Concurrency: 1}),
		Processor:  processor,
		Catalog:    catalog,
		Engagement: engagementSvc,
		Reconciler: reconciler,
		Queue:      queue,
	}
}

func NewServer(t *testing.T, pool *pgxpool.Pool) *httptest.Server {
	t.Helper()
	return NewHarness(t, pool).Server
}

func (h *Harness) DrainJobs(t *testing.T, ctx context.Context) {
	t.Helper()
	for i := 0; i < 50; i++ {
		worked, err := h.Runner.Step(ctx)
		if err != nil {
			t.Fatalf("drain jobs: %v", err)
		}
		if !worked {
			return
		}
	}
}
