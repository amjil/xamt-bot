package xamtclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"xamt-bot/internal/domain"
	"xamt-bot/internal/store"
)

type ErrorKind string

const (
	ErrUnauthorized ErrorKind = "unauthorized"
	ErrForbidden    ErrorKind = "forbidden"
	ErrNotFound     ErrorKind = "not_found"
	ErrRateLimited  ErrorKind = "rate_limited"
	ErrServerError  ErrorKind = "server_error"
	ErrHTTPError    ErrorKind = "http_error"
	ErrTransport    ErrorKind = "transport_error"
	ErrInFlight     ErrorKind = "in_flight"
)

type APIError struct {
	Kind       ErrorKind
	StatusCode int
	Code       string
	Err        error
}

func (e *APIError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %v", e.Kind, e.Err)
	}
	if e.StatusCode > 0 {
		return fmt.Sprintf("%s (%d): %s", e.Kind, e.StatusCode, e.Code)
	}
	return fmt.Sprintf("%s: %s", e.Kind, e.Code)
}

func (e *APIError) Retryable() bool {
	switch e.Kind {
	case ErrInFlight, ErrRateLimited, ErrServerError, ErrTransport:
		return true
	default:
		return false
	}
}

type Client struct {
	baseURL    string
	httpClient *http.Client
	audit      *store.AuditStore
	logger     *slog.Logger
}

func New(baseURL string, timeout time.Duration, audit *store.AuditStore, logger *slog.Logger) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{
			Timeout: timeout,
			// Disable redirects to mirror Req `redirect: false`.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		audit:  audit,
		logger: logger,
	}
}

type CreateMessageInput struct {
	Body      string
	ReplyToID string
	Nonce     string
}

type Response struct {
	Replayed  bool
	Status    int
	Body      map[string]any
	RequestID string
}

func (c *Client) CreateMessage(ctx context.Context, bot domain.BotInstance, channelID string, in CreateMessageInput) (*Response, error) {
	payload := map[string]any{
		"body": in.Body,
	}
	if strings.TrimSpace(in.ReplyToID) != "" {
		payload["reply_to_id"] = in.ReplyToID
	}
	if strings.TrimSpace(in.Nonce) != "" {
		payload["nonce"] = in.Nonce
	}

	path := fmt.Sprintf("/api/v1/bot/channels/%s/messages", url.PathEscape(channelID))
	return c.Request(ctx, bot, http.MethodPost, path, payload, RequestOpts{
		Operation:      "messages.create",
		TargetID:       &channelID,
		IdempotencyKey: in.Nonce,
	})
}

type RequestOpts struct {
	Operation      string
	TargetID       *string
	IdempotencyKey string
}

func (c *Client) Request(ctx context.Context, bot domain.BotInstance, method, path string, jsonBody any, opts RequestOpts) (*Response, error) {
	op := opts.Operation
	if op == "" {
		op = strings.ToLower(method) + ":" + path
	}

	if opts.IdempotencyKey != "" && c.audit != nil {
		outcome, _, err := c.audit.ClaimOutbound(ctx, store.ClaimOutboundInput{
			BotInstanceID:  bot.ID,
			IdempotencyKey: opts.IdempotencyKey,
			Operation:      op,
			TargetID:       opts.TargetID,
		})
		if err != nil {
			return nil, err
		}
		switch outcome {
		case store.OutcomeReplayed:
			return &Response{Replayed: true}, nil
		case store.OutcomeInFlight:
			return nil, &APIError{Kind: ErrInFlight, Code: "in_flight"}
		}
	}

	return c.doRequest(ctx, bot, method, path, jsonBody, op, opts.TargetID, opts.IdempotencyKey)
}

func (c *Client) doRequest(ctx context.Context, bot domain.BotInstance, method, path string, jsonBody any, op string, targetID *string, idempotencyKey string) (*Response, error) {
	var bodyReader io.Reader
	if jsonBody != nil {
		raw, err := json.Marshal(jsonBody)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewReader(raw)
	}

	fullURL := c.baseURL + "/" + strings.TrimLeft(path, "/")
	req, err := http.NewRequestWithContext(ctx, method, fullURL, bodyReader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+bot.APIToken.Expose())
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "XamtBot/0.1")
	if jsonBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	start := time.Now()
	resp, err := c.httpClient.Do(req)
	durationMs := time.Since(start).Milliseconds()

	if err != nil {
		c.trackOutbound(ctx, bot, idempotencyKey, op, targetID, "failed", nil, nil, map[string]any{
			"error": "transport_error",
		})
		return nil, &APIError{Kind: ErrTransport, Code: "transport_error", Err: err}
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	var parsed map[string]any
	_ = json.Unmarshal(respBytes, &parsed)

	reqID := strings.TrimSpace(resp.Header.Get("X-Request-Id"))
	var reqIDPtr *string
	if reqID != "" {
		reqIDPtr = &reqID
	}
	status := resp.StatusCode

	if status >= 200 && status <= 299 {
		c.trackOutbound(ctx, bot, idempotencyKey, op, targetID, "succeeded", &status, reqIDPtr, map[string]any{
			"duration_ms": durationMs,
		})
		c.logger.Info("xamt api ok",
			"bot_id", bot.ExternalBotID.String(),
			"operation", op,
			"status", status,
			"duration_ms", durationMs,
		)
		return &Response{Status: status, Body: parsed, RequestID: reqID}, nil
	}

	apiErr := normalizeError(status, parsed)
	c.trackOutbound(ctx, bot, idempotencyKey, op, targetID, "failed", &status, reqIDPtr, map[string]any{
		"duration_ms": durationMs,
		"error":       apiErr.Code,
	})
	c.logger.Warn("xamt api error",
		"bot_id", bot.ExternalBotID.String(),
		"operation", op,
		"status", status,
		"duration_ms", durationMs,
	)
	return nil, apiErr
}

func (c *Client) trackOutbound(ctx context.Context, bot domain.BotInstance, key, op string, targetID *string, status string, code *int, reqID *string, meta map[string]any) {
	if key == "" || c.audit == nil {
		return
	}
	_, _ = c.audit.RememberOutbound(ctx, store.RememberOutboundInput{
		BotInstanceID:  bot.ID,
		IdempotencyKey: key,
		Operation:      op,
		TargetID:       targetID,
		Status:         status,
		ResponseCode:   code,
		RequestID:      reqID,
		Metadata:       meta,
	})
}

func normalizeError(status int, body map[string]any) *APIError {
	errStr := "unknown_error"
	if body != nil {
		if s, ok := body["error"].(string); ok && s != "" {
			errStr = s
		}
	}
	switch {
	case status == http.StatusUnauthorized:
		return &APIError{Kind: ErrUnauthorized, StatusCode: status, Code: "invalid_or_revoked_token"}
	case status == http.StatusForbidden:
		return &APIError{Kind: ErrForbidden, StatusCode: status, Code: errStr}
	case status == http.StatusNotFound:
		return &APIError{Kind: ErrNotFound, StatusCode: status, Code: errStr}
	case status == http.StatusTooManyRequests:
		return &APIError{Kind: ErrRateLimited, StatusCode: status, Code: "rate_limited"}
	case status >= 500:
		return &APIError{Kind: ErrServerError, StatusCode: status, Code: fmt.Sprintf("server_error_%d", status)}
	default:
		return &APIError{Kind: ErrHTTPError, StatusCode: status, Code: fmt.Sprintf("http_error_%d", status)}
	}
}

func AsAPIError(err error) (*APIError, bool) {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr, true
	}
	return nil, false
}
