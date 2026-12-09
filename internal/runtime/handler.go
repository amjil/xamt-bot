package runtime

import (
	"context"

	"xamt-bot/internal/domain"
)

type Outcome int

const (
	OutcomeOK Outcome = iota
	OutcomeIgnored
	OutcomeRetry
	OutcomePermanentError
)

type Result struct {
	Outcome   Outcome
	Metadata  map[string]any
	Reason    string
	ErrorCode string
	Err       error
}

type Handler interface {
	HandleEvent(ctx context.Context, bot domain.BotInstance, event domain.EventInbox) Result
}
