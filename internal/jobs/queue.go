// Package jobs is a small background job queue built on Redis Streams.
//
//   - Enqueue adds a job to a stream (XADD).
//   - Workers read jobs through a consumer group (XREADGROUP): each job goes
//     to exactly one worker, even with many worker processes.
//   - A job is acknowledged (XACK) only after it succeeds. If a worker
//     crashes mid-job, the job stays "pending" and is reclaimed (XAUTOCLAIM).
//   - Failed jobs are retried with exponential backoff via a sorted set of
//     delayed jobs; after MaxAttempts they go to a dead-letter stream.
package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	streamKey   = "jobs:stream"
	groupName   = "workers"
	delayedKey  = "jobs:delayed"
	deadKey     = "jobs:dead"
	MaxAttempts = 5
)

type Job struct {
	ID       string          `json:"id,omitempty"` // Redis stream entry ID
	Type     string          `json:"type"`
	Payload  json.RawMessage `json:"payload"`
	Attempts int             `json:"attempts"`
}

// Enqueuer is what services depend on, so tests can swap in a fake.
type Enqueuer interface {
	Enqueue(ctx context.Context, jobType string, payload any) error
}

type Queue struct {
	rdb *redis.Client
}

func NewQueue(rdb *redis.Client) *Queue { return &Queue{rdb: rdb} }

func (q *Queue) Enqueue(ctx context.Context, jobType string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal job payload: %w", err)
	}
	return q.add(ctx, Job{Type: jobType, Payload: data})
}

func (q *Queue) add(ctx context.Context, job Job) error {
	return q.rdb.XAdd(ctx, &redis.XAddArgs{
		Stream: streamKey,
		MaxLen: 100_000, // cap the stream so it cannot grow forever
		Approx: true,
		Values: map[string]any{
			"type":     job.Type,
			"payload":  string(job.Payload),
			"attempts": job.Attempts,
		},
	}).Err()
}

// retryLater schedules a failed job to run again after an exponential backoff
// (2s, 4s, 8s, 16s ...).
func (q *Queue) retryLater(ctx context.Context, job Job) error {
	job.ID = ""
	data, _ := json.Marshal(job)
	runAt := time.Now().Add(time.Duration(1<<job.Attempts) * time.Second)
	return q.rdb.ZAdd(ctx, delayedKey, redis.Z{Score: float64(runAt.UnixMilli()), Member: data}).Err()
}

func (q *Queue) deadLetter(ctx context.Context, job Job, cause error) error {
	return q.rdb.XAdd(ctx, &redis.XAddArgs{
		Stream: deadKey,
		MaxLen: 10_000,
		Approx: true,
		Values: map[string]any{
			"type": job.Type, "payload": string(job.Payload),
			"attempts": job.Attempts, "error": cause.Error(),
		},
	}).Err()
}

// promoteDue moves delayed jobs whose time has come back into the stream.
func (q *Queue) promoteDue(ctx context.Context) error {
	due, err := q.rdb.ZRangeArgs(ctx, redis.ZRangeArgs{
		Key: delayedKey, ByScore: true, Start: "-inf", Stop: time.Now().UnixMilli(), Count: 100,
	}).Result()
	if err != nil {
		return err
	}
	for _, raw := range due {
		// ZRem returns 1 only for the instance that removed it: with several
		// workers, exactly one of them re-adds the job.
		if n, _ := q.rdb.ZRem(ctx, delayedKey, raw).Result(); n != 1 {
			continue
		}
		var job Job
		if err := json.Unmarshal([]byte(raw), &job); err != nil {
			continue
		}
		if err := q.add(ctx, job); err != nil {
			return err
		}
	}
	return nil
}

func parseMessage(msg redis.XMessage) Job {
	job := Job{ID: msg.ID}
	job.Type, _ = msg.Values["type"].(string)
	if p, ok := msg.Values["payload"].(string); ok {
		job.Payload = json.RawMessage(p)
	}
	if a, ok := msg.Values["attempts"].(string); ok {
		job.Attempts, _ = strconv.Atoi(a)
	}
	return job
}
