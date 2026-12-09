package worker

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"xamt-bot/internal/domain"
	"xamt-bot/internal/runtime"
	"xamt-bot/internal/store"
)

type Pool struct {
	events       *store.EventStore
	processor    *runtime.Processor
	concurrency  int
	pollInterval time.Duration
	logger       *slog.Logger
}

func NewPool(events *store.EventStore, processor *runtime.Processor, concurrency int, pollInterval time.Duration, logger *slog.Logger) *Pool {
	if concurrency <= 0 {
		concurrency = 10
	}
	if pollInterval <= 0 {
		pollInterval = 500 * time.Millisecond
	}
	return &Pool{
		events:       events,
		processor:    processor,
		concurrency:  concurrency,
		pollInterval: pollInterval,
		logger:       logger,
	}
}

// Run starts the dispatcher and worker goroutines until ctx is cancelled,
// then waits for all in-flight events to finish gracefully.
func (p *Pool) Run(ctx context.Context) {
	jobs := make(chan domain.EventInbox, p.concurrency)
	var wg sync.WaitGroup

	for i := 0; i < p.concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ev := range jobs {
				// Use a detached timeout so graceful shutdown can finish in-flight HTTP calls.
				jobCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				p.processor.ProcessClaimedEvent(jobCtx, ev)
				cancel()
			}
		}()
	}

	ticker := time.NewTicker(p.pollInterval)
	defer ticker.Stop()

	dispatch := func() {
		for {
			freeSlots := cap(jobs) - len(jobs)
			if freeSlots <= 0 || ctx.Err() != nil {
				return
			}
			batch, err := p.events.ClaimBatch(ctx, freeSlots)
			if err != nil {
				if ctx.Err() == nil {
					p.logger.Error("failed to claim events batch", "error", err)
				}
				return
			}
			if len(batch) == 0 {
				return
			}
			for _, ev := range batch {
				jobs <- ev
			}
			if len(batch) < freeSlots {
				return
			}
		}
	}

	// Drain ready events immediately on startup.
	dispatch()

	for {
		select {
		case <-ctx.Done():
			close(jobs)
			wg.Wait()
			return
		case <-p.events.WakeChannel():
			dispatch()
		case <-ticker.C:
			dispatch()
		}
	}
}
