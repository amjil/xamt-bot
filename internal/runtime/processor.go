package runtime

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"xamt-bot/internal/domain"
	"xamt-bot/internal/store"
)

type Processor struct {
	bots     *store.BotStore
	events   *store.EventStore
	audit    *store.AuditStore
	registry *Registry
	logger   *slog.Logger
}

func NewProcessor(bots *store.BotStore, events *store.EventStore, audit *store.AuditStore, registry *Registry, logger *slog.Logger) *Processor {
	return &Processor{
		bots:     bots,
		events:   events,
		audit:    audit,
		registry: registry,
		logger:   logger,
	}
}

// Backoff matches Oban formula: 2^(attempt-1) * 15s (15s, 30s, 60s, 120s, 240s).
func Backoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	secs := 15 << (attempt - 1)
	return time.Duration(secs) * time.Second
}

// ProcessClaimedEvent executes a single event already claimed by the worker pool.
func (p *Processor) ProcessClaimedEvent(ctx context.Context, event domain.EventInbox) {
	bot, err := p.bots.GetByID(ctx, event.BotInstanceID.String())
	if err != nil {
		p.scheduleRetry(ctx, event, fmt.Sprintf("load bot: %v", err))
		return
	}
	if bot == nil {
		_ = p.events.MarkFailed(ctx, event.ID, "bot_missing", nil)
		return
	}
	if !bot.IsActive() {
		_ = p.events.MarkIgnored(ctx, event.ID, "bot_disabled")
		return
	}

	handler, err := p.registry.Fetch(bot.HandlerKey)
	if err != nil {
		_ = p.events.MarkFailed(ctx, event.ID, "unknown_handler:"+bot.HandlerKey, nil)
		return
	}

	execLog, err := p.audit.StartExecution(ctx, bot.ID, event.ID, bot.HandlerKey, map[string]any{
		"event_type": event.EventType,
	})
	if err != nil {
		p.scheduleRetry(ctx, event, fmt.Sprintf("start execution log: %v", err))
		return
	}

	started := time.Now()
	res := p.safeHandle(ctx, handler, *bot, event)
	durationMs := time.Since(started).Milliseconds()

	switch res.Outcome {
	case OutcomeOK:
		_ = p.events.MarkProcessed(ctx, event.ID)
		_ = p.audit.FinishExecution(ctx, execLog, store.FinishExecutionInput{
			Status:   "succeeded",
			Metadata: res.Metadata,
		})
		p.logger.Info("bot handler succeeded",
			"bot_id", bot.ExternalBotID.String(),
			"event_id", event.ExternalEventID,
			"handler_key", bot.HandlerKey,
			"duration_ms", durationMs,
		)

	case OutcomeIgnored:
		reason := res.Reason
		if reason == "" {
			reason = "ignored"
		}
		_ = p.events.MarkIgnored(ctx, event.ID, reason)
		_ = p.audit.FinishExecution(ctx, execLog, store.FinishExecutionInput{
			Status:   "ignored",
			Metadata: map[string]any{"reason": reason},
		})
		p.logger.Info("bot handler ignored event",
			"bot_id", bot.ExternalBotID.String(),
			"event_id", event.ExternalEventID,
			"handler_key", bot.HandlerKey,
			"reason", reason,
			"duration_ms", durationMs,
		)

	case OutcomeRetry:
		msg := res.Reason
		if msg == "" && res.Err != nil {
			msg = res.Err.Error()
		}
		code := res.ErrorCode
		if code == "" {
			code = "handler_error"
		}
		p.scheduleRetry(ctx, event, msg)
		_ = p.audit.FinishExecution(ctx, execLog, store.FinishExecutionInput{
			Status:       "failed",
			ErrorCode:    &code,
			ErrorMessage: &msg,
		})
		p.logger.Warn("bot handler failed; will retry",
			"bot_id", bot.ExternalBotID.String(),
			"event_id", event.ExternalEventID,
			"handler_key", bot.HandlerKey,
			"attempt", event.AttemptCount,
			"duration_ms", durationMs,
		)

	default:
		msg := res.Reason
		if msg == "" && res.Err != nil {
			msg = res.Err.Error()
		}
		code := res.ErrorCode
		if code == "" {
			code = "handler_error"
		}
		_ = p.events.MarkFailed(ctx, event.ID, msg, nil)
		_ = p.audit.FinishExecution(ctx, execLog, store.FinishExecutionInput{
			Status:       "failed",
			ErrorCode:    &code,
			ErrorMessage: &msg,
		})
		p.logger.Warn("bot handler failed permanently",
			"bot_id", bot.ExternalBotID.String(),
			"event_id", event.ExternalEventID,
			"handler_key", bot.HandlerKey,
			"duration_ms", durationMs,
		)
	}
}

func (p *Processor) safeHandle(ctx context.Context, h Handler, bot domain.BotInstance, event domain.EventInbox) (res Result) {
	defer func() {
		if r := recover(); r != nil {
			res = Result{
				Outcome:   OutcomeRetry,
				ErrorCode: "panic",
				Reason:    fmt.Sprintf("panic: %v", r),
			}
		}
	}()
	return h.HandleEvent(ctx, bot, event)
}

func (p *Processor) scheduleRetry(ctx context.Context, event domain.EventInbox, msg string) {
	if event.AttemptCount >= store.MaxAttempts {
		_ = p.events.MarkFailed(ctx, event.ID, msg, nil)
		return
	}
	next := time.Now().UTC().Add(Backoff(event.AttemptCount))
	_ = p.events.MarkFailed(ctx, event.ID, msg, &next)
}
