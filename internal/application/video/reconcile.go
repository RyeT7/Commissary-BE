package video

import (
	"context"
	"time"

	"commissary/internal/application/port"
)

type ReconcilerDeps struct {
	Repo  port.VideoRepository
	Queue port.JobQueue
	Views port.ViewRepository
}

type Reconciler struct {
	repo  port.VideoRepository
	queue port.JobQueue
	views port.ViewRepository
}

func NewReconciler(d ReconcilerDeps) *Reconciler {
	return &Reconciler{repo: d.Repo, queue: d.Queue, views: d.Views}
}

func (r *Reconciler) RollupViews(ctx context.Context, batch int) (int64, error) {
	return r.views.Rollup(ctx, batch)
}

func (r *Reconciler) RequeueStalled(ctx context.Context, olderThan time.Duration, limit int) (int, error) {
	stalled, err := r.repo.ListStalled(ctx, time.Now().UTC().Add(-olderThan), limit)
	if err != nil {
		return 0, err
	}
	requeued := 0
	for _, v := range stalled {
		if err := enqueueVideoJob(ctx, r.queue, JobTranscode, v.ID); err != nil {
			return requeued, err
		}
		requeued++
	}
	return requeued, nil
}

func (r *Reconciler) RequeuePurges(ctx context.Context, limit int) (int, error) {
	pending, err := r.repo.ListPurgeable(ctx, limit)
	if err != nil {
		return 0, err
	}
	requeued := 0
	for _, v := range pending {
		if err := enqueueVideoJob(ctx, r.queue, JobPurge, v.ID); err != nil {
			return requeued, err
		}
		requeued++
	}
	return requeued, nil
}
