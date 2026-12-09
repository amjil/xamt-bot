package store

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"xamt-bot/internal/domain"
)

func openTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping Postgres integration test")
	}

	ctx := context.Background()
	pool, err := NewPool(ctx, dsn, 4)
	if err != nil {
		t.Fatalf("connect test db: %v", err)
	}
	t.Cleanup(pool.Close)

	if err := RunMigrationFile(ctx, pool, "../../migrations/001_init.sql"); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
	if err := RunMigrationFile(ctx, pool, "../../migrations/002_prune_indexes.sql"); err != nil {
		t.Fatalf("apply prune index migration: %v", err)
	}
	return pool
}

func insertTestBot(t *testing.T, pool *pgxpool.Pool, handlerKey string) *domain.BotInstance {
	t.Helper()
	bots := NewBotStore(pool)
	bot, err := bots.Upsert(context.Background(), UpsertBotInput{
		ExternalBotID: uuid.New(),
		Name:          "Test Bot " + uuid.NewString()[:8],
		HandlerKey:    handlerKey,
		Status:        "active",
		Config:        map[string]any{"default_channel_id": uuid.NewString()},
		SigningSecret: "whsec_secret_" + uuid.NewString(),
		APIToken:      "xamt_token_" + uuid.NewString(),
	})
	if err != nil {
		t.Fatalf("insert test bot: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM bot_instances WHERE id = $1", bot.ID)
	})
	return bot
}

func TestSecretStringRedaction(t *testing.T) {
	bot := domain.BotInstance{
		Name:          "SecretTest",
		SigningSecret: domain.SecretString("whsec_super_secret"),
		APIToken:      domain.SecretString("xamt_bot_super_token"),
	}

	printed := fmt.Sprintf("%+v", bot)
	if strings.Contains(printed, "whsec_super_secret") || strings.Contains(printed, "xamt_bot_super_token") {
		t.Fatalf("fmt leaked secrets: %s", printed)
	}

	rawJSON, err := json.Marshal(bot)
	if err != nil {
		t.Fatalf("marshal bot: %v", err)
	}
	if strings.Contains(string(rawJSON), "whsec_super_secret") || strings.Contains(string(rawJSON), "xamt_bot_super_token") {
		t.Fatalf("json leaked secrets: %s", string(rawJSON))
	}
}

func TestOutboundClaimReplayReclaimAndMonotonicity(t *testing.T) {
	pool := openTestPool(t)
	bot := insertTestBot(t, pool, "echo")
	audit := NewAuditStore(pool)
	ctx := context.Background()

	target := uuid.NewString()
	key := "nonce-" + uuid.NewString()
	claimIn := ClaimOutboundInput{
		BotInstanceID:  bot.ID,
		IdempotencyKey: key,
		Operation:      "messages.create",
		TargetID:       &target,
	}

	// 1. First caller claims pending; concurrent peer gets in_flight.
	outcome, pending, err := audit.ClaimOutbound(ctx, claimIn)
	if err != nil || outcome != OutcomeClaimed || pending.Status != "pending" {
		t.Fatalf("expected claimed pending, got outcome=%s err=%v", outcome, err)
	}
	outcome, _, err = audit.ClaimOutbound(ctx, claimIn)
	if err != nil || outcome != OutcomeInFlight {
		t.Fatalf("expected in_flight, got outcome=%s err=%v", outcome, err)
	}

	// 2. Stale pending lock (>60s) can be reclaimed.
	staleAt := time.Now().UTC().Add(-120 * time.Second)
	if _, err := pool.Exec(ctx, "UPDATE outbound_requests SET updated_at = $2 WHERE id = $1", pending.ID, staleAt); err != nil {
		t.Fatalf("backdate updated_at: %v", err)
	}
	outcome, reclaimed, err := audit.ClaimOutbound(ctx, claimIn)
	if err != nil || outcome != OutcomeClaimed || !reclaimed.UpdatedAt.After(staleAt) {
		t.Fatalf("expected stale pending reclaim, got outcome=%s err=%v", outcome, err)
	}

	// 3. Once succeeded, ClaimOutbound replays and RememberOutbound refuses to downgrade.
	code200, req1 := 200, "req-1"
	if _, err := audit.RememberOutbound(ctx, RememberOutboundInput{
		BotInstanceID:  bot.ID,
		IdempotencyKey: key,
		Operation:      "messages.create",
		TargetID:       &target,
		Status:         "succeeded",
		ResponseCode:   &code200,
		RequestID:      &req1,
	}); err != nil {
		t.Fatalf("remember succeeded: %v", err)
	}

	outcome, replayed, err := audit.ClaimOutbound(ctx, claimIn)
	if err != nil || outcome != OutcomeReplayed || replayed.Status != "succeeded" {
		t.Fatalf("expected replayed succeeded, got outcome=%s err=%v", outcome, err)
	}

	code500, req2 := 500, "req-2"
	kept, err := audit.RememberOutbound(ctx, RememberOutboundInput{
		BotInstanceID:  bot.ID,
		IdempotencyKey: key,
		Operation:      "messages.create",
		TargetID:       &target,
		Status:         "failed",
		ResponseCode:   &code500,
		RequestID:      &req2,
	})
	if err != nil {
		t.Fatalf("remember failed over succeeded: %v", err)
	}
	if kept.Status != "succeeded" || kept.ResponseCode == nil || *kept.ResponseCode != 200 || kept.RequestID == nil || *kept.RequestID != "req-1" {
		t.Fatalf("succeeded row was downgraded: %+v", kept)
	}
}

func TestEventDeduplicationPerBotAndSkipLockedClaim(t *testing.T) {
	pool := openTestPool(t)
	botA := insertTestBot(t, pool, "echo")
	botB := insertTestBot(t, pool, "echo")
	events := NewEventStore(pool)
	ctx := context.Background()

	extEventID := "evt_" + uuid.NewString()
	in := DeliveryInput{
		ExternalEventID: extEventID,
		EventType:       "message.created",
		Payload:         map[string]any{"data": map[string]any{"content": "hello"}},
	}

	res1, first, err := events.AcceptDelivery(ctx, *botA, in)
	if err != nil || res1 != "queued" {
		t.Fatalf("expected queued, got %s err=%v", res1, err)
	}
	res2, dup, err := events.AcceptDelivery(ctx, *botA, in)
	if err != nil || res2 != "duplicate" || dup.ID != first.ID {
		t.Fatalf("expected duplicate for same bot, got %s err=%v", res2, err)
	}

	// Same external_event_id is allowed on a different bot instance.
	res3, other, err := events.AcceptDelivery(ctx, *botB, in)
	if err != nil || res3 != "queued" || other.ID == first.ID {
		t.Fatalf("expected queued for botB, got %s err=%v", res3, err)
	}

	claimed, err := events.ClaimBatch(ctx, 10)
	if err != nil {
		t.Fatalf("claim batch: %v", err)
	}
	foundA, foundB := false, false
	for _, ev := range claimed {
		if ev.ID == first.ID && ev.Status == "processing" && ev.AttemptCount == 1 {
			foundA = true
		}
		if ev.ID == other.ID && ev.Status == "processing" && ev.AttemptCount == 1 {
			foundB = true
		}
	}
	if !foundA || !foundB {
		t.Fatalf("expected both events claimed in processing state, got %d claimed rows", len(claimed))
	}
}
