package jobs

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"math/rand"
	"sync"
	"time"

	"commissary/internal/application/port"
)

type Handler func(ctx context.Context, job port.Job) error

type permanent struct{ err error }

func (p permanent) Error() string { return p.err.Error() }
func (p permanent) Unwrap() error { return p.err }

func Permanent(err error) error { return permanent{err: err} }

func IsPermanent(err error) bool {
	var p permanent
	return errors.As(err, &p)
}

type Options struct {
	Concurrency int
	Lease       time.Duration
	IdleWait    time.Duration
	MaxBackoff  time.Duration
	Observe     func(kind string, dur time.Duration, err error)
}

type Runner struct {
	queue    port.JobQueue
	handlers map[string]Handler
	opts     Options
}

func NewRunner(queue port.JobQueue, handlers map[string]Handler, opts Options) *Runner {
	if opts.Concurrency <= 0 {
		opts.Concurrency = 2
	}
	if opts.Lease <= 0 {
		opts.Lease = 30 * time.Minute
	}
	if opts.IdleWait <= 0 {
		opts.IdleWait = 2 * time.Second
	}
	if opts.MaxBackoff <= 0 {
		opts.MaxBackoff = 10 * time.Minute
	}
	return &Runner{queue: queue, handlers: handlers, opts: opts}
}

func (r *Runner) kinds() []string {
	kinds := make([]string, 0, len(r.handlers))
	for k := range r.handlers {
		kinds = append(kinds, k)
	}
	return kinds
}

func (r *Runner) Step(ctx context.Context) (bool, error) {
	return r.step(ctx, r.kinds())
}

func (r *Runner) Run(ctx context.Context) {
	kinds := r.kinds()
	if len(kinds) == 0 {
		return
	}

	var wg sync.WaitGroup
	for i := 0; i < r.opts.Concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.loop(ctx, kinds)
		}()
	}
	wg.Wait()
}

func (r *Runner) loop(ctx context.Context, kinds []string) {
	for {
		if ctx.Err() != nil {
			return
		}
		worked, err := r.step(ctx, kinds)
		if err != nil {
			slog.Warn("job claim failed", "err", err)
		}
		if worked {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(r.opts.IdleWait):
		}
	}
}

func (r *Runner) step(ctx context.Context, kinds []string) (bool, error) {
	job, ok, err := r.queue.Claim(ctx, kinds, r.opts.Lease)
	if err != nil || !ok {
		return false, err
	}

	handler, known := r.handlers[job.Kind]
	if !known {
		_ = r.queue.Fail(ctx, job.ID, "no handler registered for kind "+job.Kind)
		return true, nil
	}

	start := time.Now()
	runErr := r.invoke(ctx, handler, job)
	if r.opts.Observe != nil {
		r.opts.Observe(job.Kind, time.Since(start), runErr)
	}

	switch {
	case runErr == nil:
		if err := r.queue.Complete(ctx, job.ID); err != nil {
			slog.Warn("job complete failed", "id", job.ID, "err", err)
		}
	case IsPermanent(runErr):
		slog.Error("job failed permanently", "kind", job.Kind, "id", job.ID, "err", runErr)
		if err := r.queue.Fail(ctx, job.ID, runErr.Error()); err != nil {
			slog.Warn("job fail failed", "id", job.ID, "err", err)
		}
	default:
		slog.Warn("job failed; scheduling retry", "kind", job.Kind, "id", job.ID,
			"attempt", job.Attempts, "err", runErr)
		if err := r.queue.Retry(ctx, job.ID, time.Now().UTC().Add(r.backoff(job.Attempts)), runErr.Error()); err != nil {
			slog.Warn("job retry failed", "id", job.ID, "err", err)
		}
	}
	return true, nil
}

func (r *Runner) invoke(ctx context.Context, handler Handler, job port.Job) (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = Permanent(errors.New("job handler panicked"))
			slog.Error("job handler panicked", "kind", job.Kind, "id", job.ID, "panic", v)
		}
	}()
	runCtx, cancel := context.WithTimeout(ctx, r.opts.Lease)
	defer cancel()
	return handler(runCtx, job)
}

func (r *Runner) backoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	base := float64(time.Second) * math.Pow(2, float64(attempt-1))
	if base > float64(r.opts.MaxBackoff) {
		base = float64(r.opts.MaxBackoff)
	}
	jitter := 0.5 + rand.Float64()
	return time.Duration(base * jitter)
}
