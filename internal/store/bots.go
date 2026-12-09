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

type BotStore struct {
	pool *pgxpool.Pool
}

func NewBotStore(pool *pgxpool.Pool) *BotStore {
	return &BotStore{pool: pool}
}

func (s *BotStore) GetByID(ctx context.Context, rawID string) (*domain.BotInstance, error) {
	id, err := uuid.Parse(rawID)
	if err != nil {
		return nil, nil
	}
	return s.scanOne(ctx, `
		SELECT id, external_bot_id, name, handler_key, status, config,
		       signing_secret, api_token, inserted_at, updated_at
		FROM bot_instances
		WHERE id = $1
	`, id)
}

func (s *BotStore) GetByExternalID(ctx context.Context, rawExternalID string) (*domain.BotInstance, error) {
	extID, err := uuid.Parse(rawExternalID)
	if err != nil {
		return nil, nil
	}
	return s.scanOne(ctx, `
		SELECT id, external_bot_id, name, handler_key, status, config,
		       signing_secret, api_token, inserted_at, updated_at
		FROM bot_instances
		WHERE external_bot_id = $1
	`, extID)
}

func (s *BotStore) GetActiveByHandlerKey(ctx context.Context, handlerKey string) (*domain.BotInstance, error) {
	return s.scanOne(ctx, `
		SELECT id, external_bot_id, name, handler_key, status, config,
		       signing_secret, api_token, inserted_at, updated_at
		FROM bot_instances
		WHERE handler_key = $1 AND status = 'active'
		ORDER BY inserted_at ASC
		LIMIT 1
	`, handlerKey)
}

func (s *BotStore) List(ctx context.Context, statusFilter string) ([]domain.BotInstance, error) {
	query := `
		SELECT id, external_bot_id, name, handler_key, status, config,
		       signing_secret, api_token, inserted_at, updated_at
		FROM bot_instances
	`
	var args []any
	if strings.TrimSpace(statusFilter) != "" {
		query += " WHERE status = $1"
		args = append(args, strings.TrimSpace(statusFilter))
	}
	query += " ORDER BY name ASC"

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var bots []domain.BotInstance
	for rows.Next() {
		bot, err := scanBotRow(rows)
		if err != nil {
			return nil, err
		}
		bots = append(bots, *bot)
	}
	return bots, rows.Err()
}

type UpsertBotInput struct {
	ExternalBotID uuid.UUID
	Name          string
	HandlerKey    string
	Status        string
	Config        map[string]any
	SigningSecret string
	APIToken      string
}

func (s *BotStore) Upsert(ctx context.Context, in UpsertBotInput) (*domain.BotInstance, error) {
	if in.Status != "active" && in.Status != "disabled" {
		return nil, fmt.Errorf("invalid bot status: %q", in.Status)
	}
	if strings.TrimSpace(in.Name) == "" || len(in.Name) > 120 {
		return nil, fmt.Errorf("invalid bot name")
	}
	if strings.TrimSpace(in.HandlerKey) == "" || len(in.HandlerKey) > 64 {
		return nil, fmt.Errorf("invalid handler_key")
	}
	if in.Config == nil {
		in.Config = map[string]any{}
	}
	cfgJSON, err := json.Marshal(in.Config)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	return s.scanOne(ctx, `
		INSERT INTO bot_instances (
			id, external_bot_id, name, handler_key, status, config,
			signing_secret, api_token, inserted_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $9)
		ON CONFLICT (external_bot_id) DO UPDATE
		SET name = EXCLUDED.name,
		    handler_key = EXCLUDED.handler_key,
		    status = EXCLUDED.status,
		    config = EXCLUDED.config,
		    signing_secret = EXCLUDED.signing_secret,
		    api_token = EXCLUDED.api_token,
		    updated_at = EXCLUDED.updated_at
		RETURNING id, external_bot_id, name, handler_key, status, config,
		          signing_secret, api_token, inserted_at, updated_at
	`, uuid.New(), in.ExternalBotID, in.Name, in.HandlerKey, in.Status, cfgJSON, in.SigningSecret, in.APIToken, now)
}

func (s *BotStore) scanOne(ctx context.Context, query string, args ...any) (*domain.BotInstance, error) {
	row := s.pool.QueryRow(ctx, query, args...)
	bot, err := scanBotRow(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return bot, err
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanBotRow(r rowScanner) (*domain.BotInstance, error) {
	var bot domain.BotInstance
	var cfgBytes []byte
	var signingSecret, apiToken string

	err := r.Scan(
		&bot.ID,
		&bot.ExternalBotID,
		&bot.Name,
		&bot.HandlerKey,
		&bot.Status,
		&cfgBytes,
		&signingSecret,
		&apiToken,
		&bot.InsertedAt,
		&bot.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	bot.SigningSecret = domain.SecretString(signingSecret)
	bot.APIToken = domain.SecretString(apiToken)
	bot.Config = map[string]any{}
	if len(cfgBytes) > 0 {
		if err := json.Unmarshal(cfgBytes, &bot.Config); err != nil {
			return nil, err
		}
	}
	return &bot, nil
}
