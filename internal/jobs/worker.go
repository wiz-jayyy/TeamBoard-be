package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/errgroup"
)

var jobsProcessed = promauto.NewCounterVec(prometheus.CounterOpts{
	Name: "jobs_processed_total",
	Help: "Background jobs processed, by type and result.",
}, []string{"type", "result"})

// Handler processes one job. Returning an error schedules a retry.
type Handler func(ctx context.Context, job Job) error

type Worker struct {
	q           *Queue
	handlers    map[string]Handler
	concurrency int
	consumer    string
}

func NewWorker(q *Queue, concurrency int) *Worker {
	host, _ := os.Hostname()
	return &Worker{
		q:           q,
		handlers:    map[string]Handler{},
		concurrency: concurrency,
		consumer:    fmt.Sprintf("%s-%d", host, os.Getpid()),
	}
}

func (w *Worker) Handle(jobType string, h Handler) { w.handlers[jobType] = h }

// Run processes jobs until ctx is cancelled.
func (w *Worker) Run(ctx context.Context) error {
	err := w.q.rdb.XGroupCreateMkStream(ctx, streamKey, groupName, "0").Err()
	if err != nil && !strings.Contains(err.Error(), "BUSYGROUP") { // BUSYGROUP = already exists
		return fmt.Errorf("create consumer group: %w", err)
	}
	slog.Info("job worker started", "consumer", w.consumer, "concurrency", w.concurrency)

	g, ctx := errgroup.WithContext(ctx)
	for i := 0; i < w.concurrency; i++ {
		g.Go(func() error { w.readLoop(ctx); return nil })
	}
	g.Go(func() error { w.every(ctx, time.Second, w.q.promoteDue); return nil })
	g.Go(func() error { w.every(ctx, 30*time.Second, w.reclaimStuck); return nil })
	return g.Wait()
}

func (w *Worker) readLoop(ctx context.Context) {
	for ctx.Err() == nil {
		streams, err := w.q.rdb.XReadGroup(ctx, &redis.XReadGroupArgs{
			Group:    groupName,
			Consumer: w.consumer,
			Streams:  []string{streamKey, ">"}, // ">" = only new, never-delivered jobs
			Count:    10,
			Block:    5 * time.Second,
		}).Result()
		if err != nil {
			if errors.Is(err, redis.Nil) || ctx.Err() != nil {
				continue
			}
			slog.Error("read jobs failed", "error", err)
			sleep(ctx, 2*time.Second)
			continue
		}
		for _, s := range streams {
			for _, msg := range s.Messages {
				w.process(ctx, parseMessage(msg))
			}
		}
	}
}

func (w *Worker) process(ctx context.Context, job Job) {
	log := slog.With("job_id", job.ID, "type", job.Type, "attempt", job.Attempts+1)

	err := w.run(ctx, job)
	switch {
	case err == nil:
		jobsProcessed.WithLabelValues(job.Type, "success").Inc()
		log.Info("job done")
	case job.Attempts+1 >= MaxAttempts:
		jobsProcessed.WithLabelValues(job.Type, "dead").Inc()
		log.Error("job failed permanently, moved to dead-letter stream", "error", err)
		job.Attempts++
		_ = w.q.deadLetter(ctx, job, err)
	default:
		jobsProcessed.WithLabelValues(job.Type, "retry").Inc()
		log.Warn("job failed, will retry", "error", err)
		job.Attempts++
		if rerr := w.q.retryLater(ctx, job); rerr != nil {
			log.Error("schedule retry failed; job stays pending", "error", rerr)
			return // don't ack: XAUTOCLAIM will pick it up again
		}
	}
	w.q.rdb.XAck(ctx, streamKey, groupName, job.ID)
	w.q.rdb.XDel(ctx, streamKey, job.ID)
}

// run calls the handler with a timeout and turns panics into errors.
func (w *Worker) run(ctx context.Context, job Job) (err error) {
	h, ok := w.handlers[job.Type]
	if !ok {
		return fmt.Errorf("no handler for job type %q", job.Type)
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return h(ctx, job)
}

// reclaimStuck takes over jobs that another worker read but never
// acknowledged within a minute (for example because it crashed).
func (w *Worker) reclaimStuck(ctx context.Context) error {
	msgs, _, err := w.q.rdb.XAutoClaim(ctx, &redis.XAutoClaimArgs{
		Stream: streamKey, Group: groupName, Consumer: w.consumer,
		MinIdle: time.Minute, Start: "0", Count: 50,
	}).Result()
	if err != nil {
		return err
	}
	for _, msg := range msgs {
		w.process(ctx, parseMessage(msg))
	}
	return nil
}

func (w *Worker) every(ctx context.Context, d time.Duration, fn func(context.Context) error) {
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := fn(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("periodic job task failed", "error", err)
			}
		}
	}
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}
