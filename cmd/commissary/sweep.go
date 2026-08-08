package main

import (
	"context"
	"log/slog"
	"time"

	"commissary/internal/adapter/outbound/persistence/postgres"
	"commissary/internal/application/jobs"
	videoapp "commissary/internal/application/video"
	"commissary/internal/config"
	"commissary/internal/metrics"
)

func startWorkers(ctx context.Context, cfg config.Config, st stores, svc services, registry *metrics.Registry, transcoder string) {
	if cfg.WorkerCount <= 0 {
		return
	}
	runner := jobs.NewRunner(st.queue, svc.processor.Handlers(), jobs.Options{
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
	slog.Info("job workers started", "count", cfg.WorkerCount, "transcoder", transcoder)
}

type sweepDeps struct {
	sessions    *postgres.SessionStore
	idempotency *postgres.IdempotencyStore
	limits      *postgres.RateLimitStore
	queue       *postgres.JobStore
	reconciler  *videoapp.Reconciler
	registry    *metrics.Registry
}

func sweepDepsFrom(st stores, svc services, registry *metrics.Registry) sweepDeps {
	return sweepDeps{
		sessions:    st.sessions,
		idempotency: st.idempotency,
		limits:      st.limits,
		queue:       st.queue,
		reconciler:  svc.reconciler,
		registry:    registry,
	}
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
			counted, err := d.reconciler.RollupViews(ctx, 1000)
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
			if n, err := d.reconciler.RequeueStalled(ctx, 30*time.Minute, 100); err != nil {
				slog.Warn("stalled video requeue failed", "err", err)
			} else if n > 0 {
				slog.Info("requeued stalled videos", "count", n)
			}
			if n, err := d.reconciler.RequeuePurges(ctx, 100); err != nil {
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
