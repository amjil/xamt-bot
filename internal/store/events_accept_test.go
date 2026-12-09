package store

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"xamt-bot/internal/domain"
)

func TestAcceptDeliveryValidationErrors(t *testing.T) {
	s := &EventStore{} // pool unused for validation path
	bot := domain.BotInstance{
		ID:     uuid.New(),
		Status: "active",
	}

	_, _, err := s.AcceptDelivery(context.Background(), bot, DeliveryInput{
		ExternalEventID: "",
		EventType:       "message.created",
		Payload:         map[string]any{},
	})
	if !errors.Is(err, ErrInvalidEvent) {
		t.Fatalf("empty external_event_id: got %v, want ErrInvalidEvent", err)
	}

	_, _, err = s.AcceptDelivery(context.Background(), bot, DeliveryInput{
		ExternalEventID: "evt-1",
		EventType:       "  ",
		Payload:         map[string]any{},
	})
	if !errors.Is(err, ErrInvalidEvent) {
		t.Fatalf("blank event_type: got %v, want ErrInvalidEvent", err)
	}

	disabled := bot
	disabled.Status = "disabled"
	_, _, err = s.AcceptDelivery(context.Background(), disabled, DeliveryInput{
		ExternalEventID: "evt-1",
		EventType:       "message.created",
	})
	if !errors.Is(err, ErrBotDisabled) {
		t.Fatalf("disabled bot: got %v, want ErrBotDisabled", err)
	}
}
