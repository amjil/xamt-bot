package store

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPruneAllRespectsRetentionAndActiveStates(t *testing.T) {
	pool := openTestPool(t)
	bot := insertTestBot(t, pool, "echo")
	events := NewEventStore(pool)
	audit := NewAuditStore(pool)
	pruner := NewPruneStore(pool)
	ctx := context.Background()

	now := time.Now().UTC()
	oldTime := now.Add(-10 * 24 * time.Hour)
	recentTime := now.Add(-2 * 24 * time.Hour)

	// 1. Old processed event -> MUST be deleted.
	_, oldProcessed, err := events.AcceptDelivery(ctx, *bot, DeliveryInput{
		ExternalEventID: "evt_old_processed_" + uuid.NewString(),
		EventType:       "message.created",
		Payload:         map[string]any{},
	})
	if err != nil {
		t.Fatalf("insert oldProcessed: %v", err)
	}
	if err := events.MarkProcessed(ctx, oldProcessed.ID); err != nil {
		t.Fatalf("mark processed: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE event_inbox SET updated_at = $2 WHERE id = $1", oldProcessed.ID, oldTime); err != nil {
		t.Fatalf("backdate oldProcessed: %v", err)
	}

	// 2. Old failed event with scheduled retry -> MUST be preserved.
	_, oldRetryable, err := events.AcceptDelivery(ctx, *bot, DeliveryInput{
		ExternalEventID: "evt_old_retry_" + uuid.NewString(),
		EventType:       "message.created",
		Payload:         map[string]any{},
	})
	if err != nil {
		t.Fatalf("insert oldRetryable: %v", err)
	}
	nextRetry := now.Add(time.Minute)
	if err := events.MarkFailed(ctx, oldRetryable.ID, "transient", &nextRetry); err != nil {
		t.Fatalf("mark retryable failed: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE event_inbox SET updated_at = $2 WHERE id = $1", oldRetryable.ID, oldTime); err != nil {
		t.Fatalf("backdate oldRetryable: %v", err)
	}

	// 3. Recent processed event -> MUST be preserved.
	_, recentProcessed, err := events.AcceptDelivery(ctx, *bot, DeliveryInput{
		ExternalEventID: "evt_recent_" + uuid.NewString(),
		EventType:       "message.created",
		Payload:         map[string]any{},
	})
	if err != nil {
		t.Fatalf("insert recentProcessed: %v", err)
	}
	if err := events.MarkProcessed(ctx, recentProcessed.ID); err != nil {
		t.Fatalf("mark recent processed: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE event_inbox SET updated_at = $2 WHERE id = $1", recentProcessed.ID, recentTime); err != nil {
		t.Fatalf("backdate recentProcessed: %v", err)
	}

	// 4. Old execution log -> MUST be deleted.
	oldLog, err := audit.StartExecution(ctx, bot.ID, oldProcessed.ID, "echo", nil)
	if err != nil {
		t.Fatalf("start oldLog: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE bot_execution_logs SET started_at = $2 WHERE id = $1", oldLog.ID, oldTime); err != nil {
		t.Fatalf("backdate oldLog: %v", err)
	}

	// 5. Old outbound request -> MUST be deleted.
	outKey := "nonce_old_" + uuid.NewString()
	_, oldOut, err := audit.ClaimOutbound(ctx, ClaimOutboundInput{
		BotInstanceID:  bot.ID,
		IdempotencyKey: outKey,
		Operation:      "messages.create",
	})
	if err != nil {
		t.Fatalf("claim oldOut: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE outbound_requests SET status = 'succeeded', updated_at = $2 WHERE id = $1", oldOut.ID, oldTime); err != nil {
		t.Fatalf("backdate oldOut: %v", err)
	}

	// Run pruner with 7-day retention and tiny batch size (1) to exercise batch looping.
	stats, err := pruner.PruneAll(ctx, now, PruneOptions{
		EventRetention:    7 * 24 * time.Hour,
		LogRetention:      7 * 24 * time.Hour,
		OutboundRetention: 7 * 24 * time.Hour,
		BatchSize:         1,
	})
	if err != nil {
		t.Fatalf("PruneAll failed: %v", err)
	}

	if stats.ExecutionLogsDeleted < 1 || stats.EventsDeleted < 1 || stats.OutboundRequestsDeleted < 1 {
		t.Fatalf("expected deletions across all tables, got %+v", stats)
	}

	// Verify exact survival expectations.
	if ev, _ := events.GetByID(ctx, oldProcessed.ID.String()); ev != nil {
		t.Errorf("expected oldProcessed to be deleted")
	}
	if ev, _ := events.GetByID(ctx, oldRetryable.ID.String()); ev == nil {
		t.Errorf("expected oldRetryable with next_run_at to be preserved")
	}
	if ev, _ := events.GetByID(ctx, recentProcessed.ID.String()); ev == nil {
		t.Errorf("expected recentProcessed within retention window to be preserved")
	}
	if rec, _ := audit.GetOutbound(ctx, bot.ID, outKey); rec != nil {
		t.Errorf("expected old outbound request to be deleted")
	}
}
