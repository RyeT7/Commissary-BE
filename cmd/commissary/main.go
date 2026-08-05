package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	inboundhttp "commissary/internal/adapter/inbound/http"
	"commissary/internal/adapter/outbound/blob/localfs"
	"commissary/internal/adapter/outbound/persistence/postgres"
	"commissary/internal/adapter/outbound/transcode/ffmpeg"
	"commissary/internal/adapter/outbound/transcode/passthrough"
	authapp "commissary/internal/application/auth"
	channelapp "commissary/internal/application/channel"
	"commissary/internal/application/jobs"
	"commissary/internal/application/port"
	"commissary/internal/application/ratelimit"
	videoapp "commissary/internal/application/video"
	"commissary/internal/config"
	"commissary/internal/metrics"
)

const migrateOnlyTimeout = 5 * time.Minute

func main() {
	migrateOnly := flag.Bool("migrate-only", false, "apply pending migrations, then exit")
	skipMigrate := flag.Bool("skip-migrate", false, "serve without applying migrations")
	flag.Parse()

	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})))

	if *migrateOnly && *skipMigrate {
		slog.Error("-migrate-only and -skip-migrate are mutually exclusive")
		os.Exit(1)
	}

	loaded, err := config.LoadDotenv()
	if err != nil {
		slog.Error("could not read env file", "path", loaded.Path, "err", err)
		os.Exit(1)
	}

	cfg := config.FromEnv()
	if loaded.Found {
		slog.Info("env file loaded", "env", cfg.Env, "path", loaded.Path,
			"applied", loaded.Loaded, "skipped", loaded.Skipped)
	} else {
		slog.Info("no env file found; using the process environment",
			"env", cfg.Env, "path", loaded.Path)
	}
	for _, w := range cfg.Warnings() {
		slog.Warn(w)
	}

	if cfg.DatabaseURL == "" {
		slog.Error("DATABASE_URL is required")
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := postgres.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		slog.Error("invalid database config", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	if cfg.SeparateMigrationRole() {
		slog.Info("migrations will use MIGRATION_DATABASE_URL; the serving connection has no DDL rights")
	}

	if *migrateOnly {
		if err := migrateOnce(ctx, cfg, pool, migrateOnlyTimeout); err != nil {
			slog.Error("migrations failed", "err", err)
			pool.Close()
			os.Exit(1)
		}
		slog.Info("migrations up to date; exiting")
		return
	}

	var ready atomic.Bool
	if *skipMigrate {
		ready.Store(true)
		slog.Info("skipping migrations; the schema is assumed to be managed out of band")
	} else {
		go migrateUntilReady(ctx, cfg, pool, &ready)
	}

	registry := metrics.NewRegistry()

	blobs := localfs.New(cfg.BlobDir)
	accounts := postgres.NewAccountStore(pool)
	users := postgres.NewUserStore(pool)
	channels := postgres.NewChannelStore(pool)
	videos := postgres.NewVideoStore(pool)
	sessions := postgres.NewSessionStore(pool)
	idempotency := postgres.NewIdempotencyStore(pool)
	queue := postgres.NewJobStore(pool)
	views := postgres.NewViewStore(pool)
	progress := postgres.NewWatchProgressStore(pool)
	engagement := postgres.NewEngagementStore(pool)
	search := postgres.NewSearchStore(pool)
	limits := postgres.NewRateLimitStore(pool)

	transcoder := selectTranscoder(cfg, blobs)

	authSvc := authapp.NewService(accounts, users, sessions)
	videoSvc := videoapp.NewService(videoapp.Deps{
		Repo:     videos,
		Blobs:    blobs,
		Queue:    queue,
		Views:    views,
		Progress: progress,
		Engage:   engagement,
		Search:   search,
	})
	channelSvc := channelapp.NewService(channels, engagement)
	processor := videoapp.NewProcessor(videos, blobs, transcoder)

	if cfg.WorkerCount > 0 {
		runner := jobs.NewRunner(queue, processor.Handlers(), jobs.Options{
			Concurrency: cfg.WorkerCount,
			Observe: func(kind string, dur time.Duration, err error) {
				outcome := "ok"
				if err != nil {
					outcome = "error"
				}
				registry.CounterInc("commissary_jobs_processed_total", "Jobs processed by the worker pool.",
					[]string{"kind", "outcome"}, []string{kind, outcome})
				registry.Observe("commissary_job_duration_seconds", "Job execution time.",
					[]string{"kind"}, []string{kind}, dur.Seconds())
			},
		})
		go runner.Run(ctx)
		slog.Info("job workers started", "count", cfg.WorkerCount, "transcoder", transcoderName(transcoder))
	}

	go sweep(ctx, sweepDeps{
		sessions:    sessions,
		idempotency: idempotency,
		limits:      limits,
		queue:       queue,
		videos:      videoSvc,
		registry:    registry,
	})

	health := func(ctx context.Context) error {
		if !ready.Load() {
			return errors.New("not ready")
		}
		pingCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		return pool.Ping(pingCtx)
	}

	handler := inboundhttp.NewHandler(authSvc, videoSvc, channelSvc, inboundhttp.Options{
		AllowedOrigin:  cfg.AllowedOrigin,
		SecureCookies:  cfg.SecureCookies,
		MaxUploadBytes: cfg.MaxUploadBytes,
		Health:         health,
		IsUnavailable:  postgres.IsUnavailable,
		Idempotency:    idempotency,
		Limiter:        ratelimit.NewLimiter(limits),
		Metrics:        registry,
		ViewSalt:       cfg.ViewSalt,
	})

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler.Routes(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		slog.Info("commissary video starting", "env", cfg.Env, "http", cfg.HTTPAddr,
			"blobDir", cfg.BlobDir, "origin", cfg.AllowedOrigin)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server error", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("shutdown error", "err", err)
	}
}

func selectTranscoder(cfg config.Config, blobs port.BlobStore) port.Transcoder {
	candidate := ffmpeg.New(blobs, ffmpeg.Options{
		FFmpegPath:  cfg.FFmpegPath,
		FFprobePath: cfg.FFprobePath,
		WorkDir:     cfg.TranscodeTmpDir,
	})
	if candidate.Available() {
		return candidate
	}
	slog.Warn("ffmpeg not found; uploads will be published without transcoding and played back progressively",
		"ffmpeg", cfg.FFmpegPath, "ffprobe", cfg.FFprobePath)
	return passthrough.New()
}

func transcoderName(t port.Transcoder) string {
	if t.Available() {
		return "ffmpeg"
	}
	return "passthrough"
}

func withMigrationPool(ctx context.Context, cfg config.Config, serving *pgxpool.Pool) (*pgxpool.Pool, func(), error) {
	if !cfg.SeparateMigrationRole() {
		return serving, func() {}, nil
	}
	pool, err := postgres.Open(ctx, cfg.MigrationDatabaseURL)
	if err != nil {
		return nil, func() {}, fmt.Errorf("open migration pool: %w", err)
	}
	return pool, pool.Close, nil
}

func migrateOnce(ctx context.Context, cfg config.Config, serving *pgxpool.Pool, timeout time.Duration) error {
	pool, release, err := withMigrationPool(ctx, cfg, serving)
	if err != nil {
		return err
	}
	defer release()

	deadline := time.Now().Add(timeout)
	backoff := time.Second
	for {
		err := postgres.Migrate(ctx, pool)
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return err
		}
		slog.Warn("migration attempt failed; retrying", "err", err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		if backoff < 10*time.Second {
			backoff *= 2
		}
	}
}

func migrateUntilReady(ctx context.Context, cfg config.Config, serving *pgxpool.Pool, ready *atomic.Bool) {
	pool, release, err := withMigrationPool(ctx, cfg, serving)
	if err != nil {
		slog.Error("cannot open the migration connection", "err", err)
		return
	}
	defer release()

	backoff := time.Second
	for {
		if err := postgres.Migrate(ctx, pool); err != nil {
			slog.Warn("migrations pending (database not reachable yet?)", "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			if backoff < 30*time.Second {
				backoff *= 2
			}
			continue
		}
		ready.Store(true)
		slog.Info("migrations applied; service ready")
		return
	}
}

type sweepDeps struct {
	sessions    *postgres.SessionStore
	idempotency *postgres.IdempotencyStore
	limits      *postgres.RateLimitStore
	queue       *postgres.JobStore
	videos      *videoapp.Service
	registry    *metrics.Registry
}

func sweep(ctx context.Context, d sweepDeps) {
	rollup := time.NewTicker(30 * time.Second)
	defer rollup.Stop()
	reconcile := time.NewTicker(5 * time.Minute)
	defer reconcile.Stop()
	prune := time.NewTicker(time.Hour)
	defer prune.Stop()

	for {
		select {
		case <-ctx.Done():
			return

		case <-rollup.C:
			counted, err := d.videos.RollupViews(ctx, 1000)
			if err != nil {
				slog.Warn("view rollup failed", "err", err)
				continue
			}
			if counted > 0 {
				d.registry.CounterAdd("commissary_views_counted_total", "View events rolled up into video counters.",
					nil, nil, float64(counted))
			}
			if depth, err := d.queue.Depth(ctx); err == nil {
				for key, n := range depth {
					d.registry.GaugeSet("commissary_jobs_pending", "Jobs by kind and status.",
						[]string{"state"}, []string{key}, float64(n))
				}
			}

		case <-reconcile.C:
			if n, err := d.videos.RequeueStalled(ctx, 30*time.Minute, 100); err != nil {
				slog.Warn("stalled video requeue failed", "err", err)
			} else if n > 0 {
				slog.Info("requeued stalled videos", "count", n)
			}
			if n, err := d.videos.RequeuePurges(ctx, 100); err != nil {
				slog.Warn("purge requeue failed", "err", err)
			} else if n > 0 {
				slog.Info("requeued pending purges", "count", n)
			}

		case <-prune.C:
			if err := d.sessions.DeleteExpired(ctx); err != nil {
				slog.Warn("session sweep failed", "err", err)
			}
			if err := d.idempotency.DeleteExpired(ctx); err != nil {
				slog.Warn("idempotency sweep failed", "err", err)
			}
			if err := d.limits.DeleteStale(ctx, time.Now().UTC().Add(-24*time.Hour)); err != nil {
				slog.Warn("rate limit sweep failed", "err", err)
			}
			if err := d.queue.DeleteFinished(ctx, time.Now().UTC().Add(-24*time.Hour)); err != nil {
				slog.Warn("job sweep failed", "err", err)
			}
		}
	}
}
