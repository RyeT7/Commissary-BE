package main

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	inboundhttp "commissary/internal/adapter/inbound/http"
	"commissary/internal/adapter/outbound/persistence/postgres"
	authapp "commissary/internal/application/auth"
	channelapp "commissary/internal/application/channel"
	"commissary/internal/application/port"
	"commissary/internal/application/ratelimit"
	videoapp "commissary/internal/application/video"
	"commissary/internal/config"
	"commissary/internal/metrics"
)

type stores struct {
	accounts    *postgres.AccountStore
	users       *postgres.UserStore
	channels    *postgres.ChannelStore
	videos      *postgres.VideoStore
	sessions    *postgres.SessionStore
	idempotency *postgres.IdempotencyStore
	queue       *postgres.JobStore
	views       *postgres.ViewStore
	progress    *postgres.WatchProgressStore
	engagement  *postgres.EngagementStore
	search      *postgres.SearchStore
	limits      *postgres.RateLimitStore
}

func openStores(pool *pgxpool.Pool) stores {
	return stores{
		accounts:    postgres.NewAccountStore(pool),
		users:       postgres.NewUserStore(pool),
		channels:    postgres.NewChannelStore(pool),
		videos:      postgres.NewVideoStore(pool),
		sessions:    postgres.NewSessionStore(pool),
		idempotency: postgres.NewIdempotencyStore(pool),
		queue:       postgres.NewJobStore(pool),
		views:       postgres.NewViewStore(pool),
		progress:    postgres.NewWatchProgressStore(pool),
		engagement:  postgres.NewEngagementStore(pool),
		search:      postgres.NewSearchStore(pool),
		limits:      postgres.NewRateLimitStore(pool),
	}
}

type services struct {
	auth       *authapp.Service
	channels   *channelapp.Service
	catalog    *videoapp.Catalog
	playback   *videoapp.Playback
	engagement *videoapp.Engagement
	reconciler *videoapp.Reconciler
	processor  *videoapp.Processor
	viewers    videoapp.ViewerHasher
}

func buildServices(cfg config.Config, st stores, blobs port.BlobStore, transcoder port.Transcoder) services {
	return services{
		auth:     authapp.NewService(st.accounts, st.users, st.sessions),
		channels: channelapp.NewService(st.channels, st.engagement),
		catalog: videoapp.NewCatalog(videoapp.CatalogDeps{
			Repo:     st.videos,
			Blobs:    blobs,
			Queue:    st.queue,
			Search:   st.search,
			Progress: st.progress,
			Engage:   st.engagement,
		}),
		playback: videoapp.NewPlayback(videoapp.PlaybackDeps{
			Repo:  st.videos,
			Blobs: blobs,
		}),
		engagement: videoapp.NewEngagement(videoapp.EngagementDeps{
			Repo:     st.videos,
			Views:    st.views,
			Progress: st.progress,
			Engage:   st.engagement,
		}),
		reconciler: videoapp.NewReconciler(videoapp.ReconcilerDeps{
			Repo:  st.videos,
			Queue: st.queue,
			Views: st.views,
		}),
		processor: videoapp.NewProcessor(st.videos, blobs, transcoder),
		viewers:   videoapp.NewViewerHasher(cfg.ViewSalt),
	}
}

func newHandler(cfg config.Config, st stores, svc services, registry *metrics.Registry,
	health func(context.Context) error) *inboundhttp.Handler {
	return inboundhttp.NewHandler(svc.auth, inboundhttp.VideoServices{
		Catalog:    svc.catalog,
		Playback:   svc.playback,
		Engagement: svc.engagement,
		Viewers:    svc.viewers,
	}, svc.channels, inboundhttp.Options{
		AllowedOrigin:  cfg.AllowedOrigin,
		SecureCookies:  cfg.SecureCookies,
		MaxUploadBytes: cfg.MaxUploadBytes,
		Health:         health,
		IsUnavailable:  postgres.IsUnavailable,
		Idempotency:    st.idempotency,
		Limiter:        ratelimit.NewLimiter(st.limits),
		Metrics:        registry,
	})
}
