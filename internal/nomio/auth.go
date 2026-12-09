package nomio

import (
	"context"
	"errors"
	"strings"
	"time"

	"xamt-bot/internal/domain"
	"xamt-bot/internal/signature"
	"xamt-bot/internal/store"
)

const HandlerKey = "nomio_review"

var (
	ErrMissingKeyID   = errors.New("missing_key_id")
	ErrMissingHeaders = errors.New("missing_headers")
	ErrNotConfigured  = errors.New("not_configured")
	ErrUnknownKeyID   = errors.New("unknown_key_id")
	ErrBotNotFound    = errors.New("bot_not_found")
	ErrBotDisabled    = errors.New("bot_disabled")
)

type Service struct {
	bots          *store.BotStore
	serviceKeyID  string
	serviceSecret string
	serviceKeys   map[string]string
	tolerance     time.Duration
}

func NewService(bots *store.BotStore, keyID, secret string, keys map[string]string, tolerance time.Duration) *Service {
	if keys == nil {
		keys = map[string]string{}
	}
	return &Service{
		bots:          bots,
		serviceKeyID:  keyID,
		serviceSecret: secret,
		serviceKeys:   keys,
		tolerance:     tolerance,
	}
}

func (s *Service) VerifyRequest(rawBody []byte, keyID, timestamp, sig string) error {
	if strings.TrimSpace(keyID) == "" {
		return ErrMissingKeyID
	}
	if strings.TrimSpace(timestamp) == "" || strings.TrimSpace(sig) == "" {
		return ErrMissingHeaders
	}
	secret, err := s.fetchSecret(keyID)
	if err != nil {
		return err
	}
	return signature.Verify(rawBody, timestamp, sig, secret, time.Now().UTC(), s.tolerance)
}

func (s *Service) FetchReviewBot(ctx context.Context, externalBotID string) (*domain.BotInstance, error) {
	if strings.TrimSpace(externalBotID) == "" {
		bot, err := s.bots.GetActiveByHandlerKey(ctx, HandlerKey)
		if err != nil {
			return nil, err
		}
		if bot == nil {
			return nil, ErrBotNotFound
		}
		return bot, nil
	}

	bot, err := s.bots.GetByExternalID(ctx, externalBotID)
	if err != nil {
		return nil, err
	}
	if bot == nil || bot.HandlerKey != HandlerKey {
		return nil, ErrBotNotFound
	}
	if !bot.IsActive() {
		return nil, ErrBotDisabled
	}
	return bot, nil
}

func (s *Service) fetchSecret(keyID string) (string, error) {
	if !s.configured() {
		return "", ErrNotConfigured
	}
	if sec := strings.TrimSpace(s.serviceKeys[keyID]); sec != "" {
		return sec, nil
	}
	if keyID == s.serviceKeyID && strings.TrimSpace(s.serviceSecret) != "" {
		return strings.TrimSpace(s.serviceSecret), nil
	}
	return "", ErrUnknownKeyID
}

func (s *Service) configured() bool {
	if strings.TrimSpace(s.serviceSecret) != "" {
		return true
	}
	for _, v := range s.serviceKeys {
		if strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}
