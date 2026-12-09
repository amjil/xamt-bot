package worker

import (
	"context"
	"log/slog"
	"time"

	"xamt-bot/internal/store"
)

type Pruner struct {
	store        *store.PruneStore
	interval     time.Duration
	initialDelay time.Duration
	opts         store.PruneOptions
	logger       *slog.Logger
}

func NewPruner(pruneStore *store.PruneStore, interval time.Duration, opts store.PruneOptions, logger *slog.Logger) *Pruner {
	if interval <= 0 {
		interval = time.Hour
	}
	return &Pruner{
		store:        pruneStore,
		interval:     interval,
		initialDelay: 30 * time.Second,
		opts:         opts,
		logger:       logger,
	}
}

// Run executes an initial prune shortly after startup and then repeats on the configured interval.
func (p *Pruner) Run(ctx context.Context) {
	if p.initialDelay > 0 {
		timer := time.NewTimer(p.initialDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			p.RunOnce(ctx)
		}
	} else {
		p.RunOnce(ctx)
	}

	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.RunOnce(ctx)
		}
	}
}

// RunOnce executes a single prune cycle with a bounded timeout.
func (p *Pruner) RunOnce(ctx context.Context) (store.PruneStats, error) {
	runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	start := time.Now()
	stats, err := p.store.PruneAll(runCtx, time.Now().UTC(), p.opts)
	durationMs := time.Since(start).Milliseconds()

	if err != nil {
		if ctx.Err() == nil {
			p.logger.Error("database prune failed", "error", err, "duration_ms", durationMs)
		}
		return stats, err
	}

	if stats.ExecutionLogsDeleted > 0 || stats.EventsDeleted > 0 || stats.OutboundRequestsDeleted > 0 {
		p.logger.Info("database prune completed",
			"execution_logs_deleted", stats.ExecutionLogsDeleted,
			"events_deleted", stats.EventsDeleted,
			"outbound_requests_deleted", stats.OutboundRequestsDeleted,
			"duration_ms", durationMs,
		)
	}
	return stats, nil
}
