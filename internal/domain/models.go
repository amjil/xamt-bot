package domain

import (
	"log/slog"
	"time"

	"github.com/google/uuid"
)

// SecretString prevents accidental exposure of credentials in fmt, slog, or JSON.
type SecretString string

func (SecretString) String() string               { return "[REDACTED]" }
func (SecretString) GoString() string             { return `"[REDACTED]"` }
func (SecretString) LogValue() slog.Value         { return slog.StringValue("[REDACTED]") }
func (SecretString) MarshalJSON() ([]byte, error) { return []byte("null"), nil }
func (s SecretString) Expose() string             { return string(s) }

type BotInstance struct {
	ID            uuid.UUID      `json:"id"`
	ExternalBotID uuid.UUID      `json:"external_bot_id"`
	Name          string         `json:"name"`
	HandlerKey    string         `json:"handler_key"`
	Status        string         `json:"status"`
	Config        map[string]any `json:"config"`
	SigningSecret SecretString   `json:"-"`
	APIToken      SecretString   `json:"-"`
	InsertedAt    time.Time      `json:"inserted_at"`
	UpdatedAt     time.Time      `json:"updated_at"`
}

func (b BotInstance) IsActive() bool {
	return b.Status == "active"
}

type EventInbox struct {
	ID              uuid.UUID      `json:"id"`
	ExternalEventID string         `json:"external_event_id"`
	EventType       string         `json:"event_type"`
	BotInstanceID   uuid.UUID      `json:"bot_instance_id"`
	BotName         *string        `json:"bot_name,omitempty"`
	Payload         map[string]any `json:"payload"`
	Status          string         `json:"status"`
	AttemptCount    int            `json:"attempt_count"`
	ReceivedAt      time.Time      `json:"received_at"`
	ProcessedAt     *time.Time     `json:"processed_at"`
	LastError       *string        `json:"last_error"`
	NextRunAt       *time.Time     `json:"-"`
	LockedAt        *time.Time     `json:"-"`
	InsertedAt      time.Time      `json:"inserted_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
}

type ExecutionLog struct {
	ID            uuid.UUID      `json:"id"`
	BotInstanceID uuid.UUID      `json:"bot_instance_id"`
	EventInboxID  *uuid.UUID     `json:"event_inbox_id"`
	HandlerKey    string         `json:"handler_key"`
	Status        string         `json:"status"`
	StartedAt     time.Time      `json:"started_at"`
	FinishedAt    *time.Time     `json:"finished_at"`
	DurationMs    *int           `json:"duration_ms"`
	ErrorCode     *string        `json:"error_code"`
	ErrorMessage  *string        `json:"error_message"`
	Metadata      map[string]any `json:"metadata"`
	InsertedAt    time.Time      `json:"inserted_at"`
	UpdatedAt     time.Time      `json:"updated_at"`
}

type OutboundRequest struct {
	ID             uuid.UUID      `json:"id"`
	BotInstanceID  uuid.UUID      `json:"bot_instance_id"`
	IdempotencyKey string         `json:"idempotency_key"`
	Operation      string         `json:"operation"`
	TargetID       *string        `json:"target_id"`
	Status         string         `json:"status"`
	ResponseCode   *int           `json:"response_code"`
	RequestID      *string        `json:"request_id"`
	Metadata       map[string]any `json:"metadata"`
	InsertedAt     time.Time      `json:"inserted_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
}
