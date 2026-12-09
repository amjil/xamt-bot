package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type PruneStore struct {
	pool *pgxpool.Pool
}

func NewPruneStore(pool *pgxpool.Pool) *PruneStore {
	return &PruneStore{pool: pool}
}

type PruneOptions struct {
	EventRetention    time.Duration
	LogRetention      time.Duration
	OutboundRetention time.Duration
	BatchSize         int
	// MaxBatchesPerTable caps work per cycle so a huge backlog will not starve Postgres.
	MaxBatchesPerTable int
}

type PruneStats struct {
	ExecutionLogsDeleted    int64
	EventsDeleted           int64
	OutboundRequestsDeleted int64
}

// PruneAll deletes expired terminal rows across all three high-volume tables in batches.
// Order matters: execution logs are removed before event_inbox to avoid redundant
// ON DELETE SET NULL updates on rows that are about to be deleted anyway.
func (s *PruneStore) PruneAll(ctx context.Context, now time.Time, opts PruneOptions) (PruneStats, error) {
	batchSize := opts.BatchSize
	if batchSize <= 0 {
		batchSize = 1000
	}
	maxBatches := opts.MaxBatchesPerTable
	if maxBatches <= 0 {
		maxBatches = 100
	}

	var stats PruneStats
	var err error

	if opts.LogRetention > 0 {
		cutoff := now.UTC().Add(-opts.LogRetention)
		stats.ExecutionLogsDeleted, err = s.pruneBatches(ctx, batchSize, maxBatches, func(ctx context.Context, limit int) (int64, error) {
			return s.deleteExecutionLogsBatch(ctx, cutoff, limit)
		})
		if err != nil {
			return stats, err
		}
	}

	if opts.EventRetention > 0 {
		cutoff := now.UTC().Add(-opts.EventRetention)
		stats.EventsDeleted, err = s.pruneBatches(ctx, batchSize, maxBatches, func(ctx context.Context, limit int) (int64, error) {
			return s.deleteEventInboxBatch(ctx, cutoff, limit)
		})
		if err != nil {
			return stats, err
		}
	}

	if opts.OutboundRetention > 0 {
		cutoff := now.UTC().Add(-opts.OutboundRetention)
		stats.OutboundRequestsDeleted, err = s.pruneBatches(ctx, batchSize, maxBatches, func(ctx context.Context, limit int) (int64, error) {
			return s.deleteOutboundRequestsBatch(ctx, cutoff, limit)
		})
		if err != nil {
			return stats, err
		}
	}

	return stats, nil
}

func (s *PruneStore) pruneBatches(ctx context.Context, batchSize, maxBatches int, deleteOne func(context.Context, int) (int64, error)) (int64, error) {
	var total int64
	for i := 0; i < maxBatches; i++ {
		if ctx.Err() != nil {
			return total, ctx.Err()
		}
		n, err := deleteOne(ctx, batchSize)
		if err != nil {
			return total, err
		}
		total += n
		if n < int64(batchSize) {
			break
		}
	}
	return total, nil
}

func (s *PruneStore) deleteExecutionLogsBatch(ctx context.Context, cutoff time.Time, limit int) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		WITH doomed AS (
			SELECT id
			FROM bot_execution_logs
			WHERE started_at < $1
			ORDER BY started_at ASC
			LIMIT $2
			FOR UPDATE SKIP LOCKED
		)
		DELETE FROM bot_execution_logs l
		USING doomed
		WHERE l.id = doomed.id
	`, cutoff, limit)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// Only deletes terminal inbox records; queued, active processing, and retryable rows are preserved.
func (s *PruneStore) deleteEventInboxBatch(ctx context.Context, cutoff time.Time, limit int) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		WITH doomed AS (
			SELECT id
			FROM event_inbox
			WHERE updated_at < $1
			  AND (
				  status IN ('processed', 'ignored')
				  OR (status = 'failed' AND next_run_at IS NULL)
				  OR (status = 'processing' AND attempt_count >= $3 AND COALESCE(locked_at, updated_at) < $1)
			  )
			ORDER BY updated_at ASC
			LIMIT $2
			FOR UPDATE SKIP LOCKED
		)
		DELETE FROM event_inbox e
		USING doomed
		WHERE e.id = doomed.id
	`, cutoff, limit, MaxAttempts)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func (s *PruneStore) deleteOutboundRequestsBatch(ctx context.Context, cutoff time.Time, limit int) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		WITH doomed AS (
			SELECT id
			FROM outbound_requests
			WHERE updated_at < $1
			ORDER BY updated_at ASC
			LIMIT $2
			FOR UPDATE SKIP LOCKED
		)
		DELETE FROM outbound_requests o
		USING doomed
		WHERE o.id = doomed.id
	`, cutoff, limit)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
