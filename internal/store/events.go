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

var (
	ErrBotDisabled   = errors.New("bot_disabled")
	ErrInvalidEvent  = errors.New("invalid_event")
	ErrEnqueueFailed = errors.New("enqueue_failed")
)

const (
	MaxAttempts       = 5
	StaleLockDuration = 2 * time.Minute
)

type EventStore struct {
	pool   *pgxpool.Pool
	wakeCh chan struct{}
}

func NewEventStore(pool *pgxpool.Pool) *EventStore {
	return &EventStore{
		pool:   pool,
		wakeCh: make(chan struct{}, 1),
	}
}

// WakeChannel signals the local worker pool immediately when a new event is queued.
func (s *EventStore) WakeChannel() <-chan struct{} {
	return s.wakeCh
}

func (s *EventStore) notifyWake() {
	select {
	case s.wakeCh <- struct{}{}:
	default:
	}
}

type DeliveryInput struct {
	ExternalEventID string
	EventType       string
	Payload         map[string]any
}

// AcceptDelivery atomically persists and enqueues a verified webhook event.
// Validation failures return ErrInvalidEvent; persist failures return ErrEnqueueFailed
// so webhook callers can map them to 422 / 503 and retry when appropriate.
func (s *EventStore) AcceptDelivery(ctx context.Context, bot domain.BotInstance, in DeliveryInput) (string, *domain.EventInbox, error) {
	if !bot.IsActive() {
		return "", nil, ErrBotDisabled
	}
	if strings.TrimSpace(in.ExternalEventID) == "" || strings.TrimSpace(in.EventType) == "" {
		return "", nil, fmt.Errorf("%w: external_event_id and event_type are required", ErrInvalidEvent)
	}
	if in.Payload == nil {
		in.Payload = map[string]any{}
	}
	payloadJSON, err := json.Marshal(in.Payload)
	if err != nil {
		return "", nil, fmt.Errorf("%w: %v", ErrInvalidEvent, err)
	}

	now := time.Now().UTC()
	var event domain.EventInbox
	var returnedPayload []byte

	err = s.pool.QueryRow(ctx, `
		INSERT INTO event_inbox (
			id, external_event_id, event_type, bot_instance_id,
			payload, status, attempt_count, received_at, next_run_at,
			inserted_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, 'queued', 0, $6, $6, $6, $6)
		ON CONFLICT (bot_instance_id, external_event_id) DO NOTHING
		RETURNING id, external_event_id, event_type, bot_instance_id,
		          payload, status, attempt_count, received_at, processed_at,
		          last_error, next_run_at, locked_at, inserted_at, updated_at
	`, uuid.New(), in.ExternalEventID, in.EventType, bot.ID, payloadJSON, now).Scan(
		&event.ID, &event.ExternalEventID, &event.EventType, &event.BotInstanceID,
		&returnedPayload, &event.Status, &event.AttemptCount, &event.ReceivedAt, &event.ProcessedAt,
		&event.LastError, &event.NextRunAt, &event.LockedAt, &event.InsertedAt, &event.UpdatedAt,
	)

	if errors.Is(err, pgx.ErrNoRows) {
		existing, fetchErr := s.GetByExternalID(ctx, bot.ID, in.ExternalEventID)
		if fetchErr != nil {
			return "", nil, fmt.Errorf("%w: %v", ErrEnqueueFailed, fetchErr)
		}
		return "duplicate", existing, nil
	}
	if err != nil {
		return "", nil, fmt.Errorf("%w: %v", ErrEnqueueFailed, err)
	}

	_ = json.Unmarshal(returnedPayload, &event.Payload)
	s.notifyWake()
	return "queued", &event, nil
}

// ClaimBatch atomically claims due events using FOR UPDATE SKIP LOCKED.
func (s *EventStore) ClaimBatch(ctx context.Context, batchSize int) ([]domain.EventInbox, error) {
	if batchSize <= 0 {
		return nil, nil
	}
	now := time.Now().UTC()
	staleCutoff := now.Add(-StaleLockDuration)

	rows, err := s.pool.Query(ctx, `
		WITH due AS (
			SELECT id
			FROM event_inbox
			WHERE (
				status IN ('queued', 'failed')
				AND next_run_at IS NOT NULL
				AND next_run_at <= $1
				AND attempt_count < $2
			) OR (
				status = 'processing'
				AND locked_at IS NOT NULL
				AND locked_at < $3
				AND attempt_count < $2
			)
			ORDER BY COALESCE(next_run_at, received_at) ASC
			FOR UPDATE SKIP LOCKED
			LIMIT $4
		)
		UPDATE event_inbox e
		SET status = 'processing',
		    attempt_count = e.attempt_count + 1,
		    locked_at = $1,
		    updated_at = $1
		FROM due
		WHERE e.id = due.id
		RETURNING e.id, e.external_event_id, e.event_type, e.bot_instance_id,
		          e.payload, e.status, e.attempt_count, e.received_at, e.processed_at,
		          e.last_error, e.next_run_at, e.locked_at, e.inserted_at, e.updated_at
	`, now, MaxAttempts, staleCutoff, batchSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var claimed []domain.EventInbox
	for rows.Next() {
		ev, err := scanEventRow(rows, false)
		if err != nil {
			return nil, err
		}
		claimed = append(claimed, *ev)
	}
	return claimed, rows.Err()
}

func (s *EventStore) MarkProcessed(ctx context.Context, id uuid.UUID) error {
	now := time.Now().UTC()
	_, err := s.pool.Exec(ctx, `
		UPDATE event_inbox
		SET status = 'processed',
		    processed_at = $2,
		    last_error = NULL,
		    next_run_at = NULL,
		    locked_at = NULL,
		    updated_at = $2
		WHERE id = $1
	`, id, now)
	return err
}

func (s *EventStore) MarkIgnored(ctx context.Context, id uuid.UUID, reason string) error {
	now := time.Now().UTC()
	_, err := s.pool.Exec(ctx, `
		UPDATE event_inbox
		SET status = 'ignored',
		    processed_at = $2,
		    last_error = $3,
		    next_run_at = NULL,
		    locked_at = NULL,
		    updated_at = $2
		WHERE id = $1
	`, id, now, truncate(reason, 2000))
	return err
}

// MarkFailed records an error; pass a non-nil nextRunAt to schedule a retry, or nil for permanent failure.
func (s *EventStore) MarkFailed(ctx context.Context, id uuid.UUID, reason string, nextRunAt *time.Time) error {
	now := time.Now().UTC()
	_, err := s.pool.Exec(ctx, `
		UPDATE event_inbox
		SET status = 'failed',
		    last_error = $2,
		    next_run_at = $3,
		    locked_at = NULL,
		    updated_at = $4
		WHERE id = $1
	`, id, truncate(reason, 2000), nextRunAt, now)
	return err
}

func (s *EventStore) GetByID(ctx context.Context, rawID string) (*domain.EventInbox, error) {
	id, err := uuid.Parse(rawID)
	if err != nil {
		return nil, nil
	}
	row := s.pool.QueryRow(ctx, `
		SELECT e.id, e.external_event_id, e.event_type, e.bot_instance_id,
		       e.payload, e.status, e.attempt_count, e.received_at, e.processed_at,
		       e.last_error, e.next_run_at, e.locked_at, e.inserted_at, e.updated_at,
		       b.name
		FROM event_inbox e
		LEFT JOIN bot_instances b ON b.id = e.bot_instance_id
		WHERE e.id = $1
	`, id)
	ev, err := scanEventRow(row, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return ev, err
}

func (s *EventStore) GetByExternalID(ctx context.Context, botInstanceID uuid.UUID, externalEventID string) (*domain.EventInbox, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT id, external_event_id, event_type, bot_instance_id,
		       payload, status, attempt_count, received_at, processed_at,
		       last_error, next_run_at, locked_at, inserted_at, updated_at
		FROM event_inbox
		WHERE bot_instance_id = $1 AND external_event_id = $2
	`, botInstanceID, externalEventID)
	ev, err := scanEventRow(row, false)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return ev, err
}

type EventFilter struct {
	Limit         int
	Status        string
	BotInstanceID string
}

func (s *EventStore) ListRecent(ctx context.Context, f EventFilter) ([]domain.EventInbox, error) {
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
		conds = append(conds, fmt.Sprintf("e.status = $%d", len(args)))
	}
	if rawBotID := strings.TrimSpace(f.BotInstanceID); rawBotID != "" {
		botUUID, err := uuid.Parse(rawBotID)
		if err != nil {
			return []domain.EventInbox{}, nil
		}
		args = append(args, botUUID)
		conds = append(conds, fmt.Sprintf("e.bot_instance_id = $%d", len(args)))
	}

	query := `
		SELECT e.id, e.external_event_id, e.event_type, e.bot_instance_id,
		       e.payload, e.status, e.attempt_count, e.received_at, e.processed_at,
		       e.last_error, e.next_run_at, e.locked_at, e.inserted_at, e.updated_at,
		       b.name
		FROM event_inbox e
		LEFT JOIN bot_instances b ON b.id = e.bot_instance_id
	`
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	args = append(args, f.Limit)
	query += fmt.Sprintf(" ORDER BY e.received_at DESC LIMIT $%d", len(args))

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	events := make([]domain.EventInbox, 0)
	for rows.Next() {
		ev, err := scanEventRow(rows, true)
		if err != nil {
			return nil, err
		}
		events = append(events, *ev)
	}
	return events, rows.Err()
}

func scanEventRow(r rowScanner, withBotName bool) (*domain.EventInbox, error) {
	var ev domain.EventInbox
	var payloadBytes []byte
	var err error

	if withBotName {
		err = r.Scan(
			&ev.ID, &ev.ExternalEventID, &ev.EventType, &ev.BotInstanceID,
			&payloadBytes, &ev.Status, &ev.AttemptCount, &ev.ReceivedAt, &ev.ProcessedAt,
			&ev.LastError, &ev.NextRunAt, &ev.LockedAt, &ev.InsertedAt, &ev.UpdatedAt,
			&ev.BotName,
		)
	} else {
		err = r.Scan(
			&ev.ID, &ev.ExternalEventID, &ev.EventType, &ev.BotInstanceID,
			&payloadBytes, &ev.Status, &ev.AttemptCount, &ev.ReceivedAt, &ev.ProcessedAt,
			&ev.LastError, &ev.NextRunAt, &ev.LockedAt, &ev.InsertedAt, &ev.UpdatedAt,
		)
	}
	if err != nil {
		return nil, err
	}
	ev.Payload = map[string]any{}
	if len(payloadBytes) > 0 {
		if err := json.Unmarshal(payloadBytes, &ev.Payload); err != nil {
			return nil, err
		}
	}
	return &ev, nil
}

func truncate(s string, maxLen int) string {
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen])
}
