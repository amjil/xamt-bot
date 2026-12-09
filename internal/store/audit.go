package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"xamt-bot/internal/domain"
)

const PendingStaleDuration = 60 * time.Second

type ClaimOutcome string

const (
	OutcomeClaimed  ClaimOutcome = "claimed"
	OutcomeReplayed ClaimOutcome = "replayed"
	OutcomeInFlight ClaimOutcome = "in_flight"
)

type AuditStore struct {
	pool *pgxpool.Pool
}

func NewAuditStore(pool *pgxpool.Pool) *AuditStore {
	return &AuditStore{pool: pool}
}

func (s *AuditStore) StartExecution(ctx context.Context, botID, eventID uuid.UUID, handlerKey string, meta map[string]any) (*domain.ExecutionLog, error) {
	if meta == nil {
		meta = map[string]any{}
	}
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	log := &domain.ExecutionLog{
		ID:            uuid.New(),
		BotInstanceID: botID,
		EventInboxID:  &eventID,
		HandlerKey:    handlerKey,
		Status:        "started",
		StartedAt:     now,
		Metadata:      meta,
		InsertedAt:    now,
		UpdatedAt:     now,
	}

	_, err = s.pool.Exec(ctx, `
		INSERT INTO bot_execution_logs (
			id, bot_instance_id, event_inbox_id, handler_key, status,
			started_at, metadata, inserted_at, updated_at
		)
		VALUES ($1, $2, $3, $4, 'started', $5, $6, $5, $5)
	`, log.ID, botID, eventID, handlerKey, now, metaJSON)
	if err != nil {
		return nil, err
	}
	return log, nil
}

type FinishExecutionInput struct {
	Status       string
	ErrorCode    *string
	ErrorMessage *string
	Metadata     map[string]any
}

func (s *AuditStore) FinishExecution(ctx context.Context, log *domain.ExecutionLog, in FinishExecutionInput) error {
	now := time.Now().UTC()
	durationMs := int(now.Sub(log.StartedAt).Milliseconds())
	if durationMs < 0 {
		durationMs = 0
	}

	merged := make(map[string]any, len(log.Metadata)+len(in.Metadata))
	for k, v := range log.Metadata {
		merged[k] = v
	}
	for k, v := range in.Metadata {
		merged[k] = v
	}
	metaJSON, err := json.Marshal(merged)
	if err != nil {
		return err
	}

	var errMsg *string
	if in.ErrorMessage != nil {
		t := truncate(*in.ErrorMessage, 1000)
		errMsg = &t
	}

	_, err = s.pool.Exec(ctx, `
		UPDATE bot_execution_logs
		SET status = $2,
		    finished_at = $3,
		    duration_ms = $4,
		    error_code = $5,
		    error_message = $6,
		    metadata = $7,
		    updated_at = $3
		WHERE id = $1
	`, log.ID, in.Status, now, durationMs, in.ErrorCode, errMsg, metaJSON)
	return err
}

type ClaimOutboundInput struct {
	BotInstanceID  uuid.UUID
	IdempotencyKey string
	Operation      string
	TargetID       *string
}

// ClaimOutbound atomically reserves an idempotency slot, reclaiming failed or stale pending locks.
func (s *AuditStore) ClaimOutbound(ctx context.Context, in ClaimOutboundInput) (ClaimOutcome, *domain.OutboundRequest, error) {
	now := time.Now().UTC()
	staleCutoff := now.Add(-PendingStaleDuration)

	row := s.pool.QueryRow(ctx, `
		INSERT INTO outbound_requests (
			id, bot_instance_id, idempotency_key, operation, target_id,
			status, metadata, inserted_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, 'pending', '{}'::jsonb, $6, $6)
		ON CONFLICT (bot_instance_id, idempotency_key) DO UPDATE
		SET status = 'pending',
		    operation = EXCLUDED.operation,
		    target_id = EXCLUDED.target_id,
		    response_code = NULL,
		    request_id = NULL,
		    metadata = '{}'::jsonb,
		    updated_at = EXCLUDED.updated_at
		WHERE outbound_requests.status = 'failed'
		   OR (outbound_requests.status = 'pending' AND outbound_requests.updated_at < $7)
		RETURNING id, bot_instance_id, idempotency_key, operation, target_id,
		          status, response_code, request_id, metadata, inserted_at, updated_at
	`, uuid.New(), in.BotInstanceID, in.IdempotencyKey, in.Operation, in.TargetID, now, staleCutoff)

	rec, err := scanOutboundRow(row)
	if err == nil {
		return OutcomeClaimed, rec, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", nil, err
	}

	existing, err := s.GetOutbound(ctx, in.BotInstanceID, in.IdempotencyKey)
	if err != nil {
		return "", nil, err
	}
	if existing != nil && existing.Status == "succeeded" {
		return OutcomeReplayed, existing, nil
	}
	return OutcomeInFlight, existing, nil
}

type RememberOutboundInput struct {
	BotInstanceID  uuid.UUID
	IdempotencyKey string
	Operation      string
	TargetID       *string
	Status         string
	ResponseCode   *int
	RequestID      *string
	Metadata       map[string]any
}

// RememberOutbound records the outcome without ever downgrading a succeeded row.
func (s *AuditStore) RememberOutbound(ctx context.Context, in RememberOutboundInput) (*domain.OutboundRequest, error) {
	if in.Metadata == nil {
		in.Metadata = map[string]any{}
	}
	metaJSON, err := json.Marshal(in.Metadata)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()

	row := s.pool.QueryRow(ctx, `
		INSERT INTO outbound_requests (
			id, bot_instance_id, idempotency_key, operation, target_id,
			status, response_code, request_id, metadata, inserted_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $10)
		ON CONFLICT (bot_instance_id, idempotency_key) DO UPDATE
		SET status = EXCLUDED.status,
		    response_code = EXCLUDED.response_code,
		    request_id = EXCLUDED.request_id,
		    metadata = EXCLUDED.metadata,
		    updated_at = EXCLUDED.updated_at
		WHERE outbound_requests.status != 'succeeded'
		RETURNING id, bot_instance_id, idempotency_key, operation, target_id,
		          status, response_code, request_id, metadata, inserted_at, updated_at
	`, uuid.New(), in.BotInstanceID, in.IdempotencyKey, in.Operation, in.TargetID,
		in.Status, in.ResponseCode, in.RequestID, metaJSON, now)

	rec, err := scanOutboundRow(row)
	if err == nil {
		return rec, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return s.GetOutbound(ctx, in.BotInstanceID, in.IdempotencyKey)
	}
	return nil, err
}

func (s *AuditStore) GetOutbound(ctx context.Context, botInstanceID uuid.UUID, key string) (*domain.OutboundRequest, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT id, bot_instance_id, idempotency_key, operation, target_id,
		       status, response_code, request_id, metadata, inserted_at, updated_at
		FROM outbound_requests
		WHERE bot_instance_id = $1 AND idempotency_key = $2
	`, botInstanceID, key)
	rec, err := scanOutboundRow(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return rec, err
}

type ExecutionFilter struct {
	Limit         int
	Status        string
	BotInstanceID string
}

func (s *AuditStore) ListExecutions(ctx context.Context, f ExecutionFilter) ([]domain.ExecutionLog, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	if f.Limit > 200 {
		f.Limit = 200
	}

	var conds []string
	var args []any

	if status := strings.TrimSpace(f.Status); status != "" {
		args = append(args, status)
		conds = append(conds, fmt.Sprintf("status = $%d", len(args)))
	}
	if rawBotID := strings.TrimSpace(f.BotInstanceID); rawBotID != "" {
		botUUID, err := uuid.Parse(rawBotID)
		if err != nil {
			return []domain.ExecutionLog{}, nil
		}
		args = append(args, botUUID)
		conds = append(conds, fmt.Sprintf("bot_instance_id = $%d", len(args)))
	}

	query := `
		SELECT id, bot_instance_id, event_inbox_id, handler_key, status,
		       started_at, finished_at, duration_ms, error_code, error_message,
		       metadata, inserted_at, updated_at
		FROM bot_execution_logs
	`
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	args = append(args, f.Limit)
	query += fmt.Sprintf(" ORDER BY started_at DESC LIMIT $%d", len(args))

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	logs := make([]domain.ExecutionLog, 0)
	for rows.Next() {
		var l domain.ExecutionLog
		var metaBytes []byte
		if err := rows.Scan(
			&l.ID, &l.BotInstanceID, &l.EventInboxID, &l.HandlerKey, &l.Status,
			&l.StartedAt, &l.FinishedAt, &l.DurationMs, &l.ErrorCode, &l.ErrorMessage,
			&metaBytes, &l.InsertedAt, &l.UpdatedAt,
		); err != nil {
			return nil, err
		}
		l.Metadata = map[string]any{}
		if len(metaBytes) > 0 {
			_ = json.Unmarshal(metaBytes, &l.Metadata)
		}
		logs = append(logs, l)
	}
	return logs, rows.Err()
}

func scanOutboundRow(r rowScanner) (*domain.OutboundRequest, error) {
	var rec domain.OutboundRequest
	var metaBytes []byte
	err := r.Scan(
		&rec.ID, &rec.BotInstanceID, &rec.IdempotencyKey, &rec.Operation, &rec.TargetID,
		&rec.Status, &rec.ResponseCode, &rec.RequestID, &metaBytes, &rec.InsertedAt, &rec.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	rec.Metadata = map[string]any{}
	if len(metaBytes) > 0 {
		_ = json.Unmarshal(metaBytes, &rec.Metadata)
	}
	return &rec, nil
}
