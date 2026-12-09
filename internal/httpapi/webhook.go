package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"xamt-bot/internal/nomio"
	"xamt-bot/internal/signature"
	"xamt-bot/internal/store"
)

const maxWebhookBodyBytes = 1 << 20 // 1 MiB

type WebhookHandler struct {
	bots      *store.BotStore
	events    *store.EventStore
	nomioSvc  *nomio.Service
	tolerance time.Duration
	logger    *slog.Logger
}

func NewWebhookHandler(bots *store.BotStore, events *store.EventStore, nomioSvc *nomio.Service, tolerance time.Duration, logger *slog.Logger) *WebhookHandler {
	return &WebhookHandler{
		bots:      bots,
		events:    events,
		nomioSvc:  nomioSvc,
		tolerance: tolerance,
		logger:    logger,
	}
}

func (h *WebhookHandler) HandleXamt(w http.ResponseWriter, r *http.Request) {
	externalBotID := r.PathValue("external_bot_id")
	rawBody, ok := readRawBody(w, r)
	if !ok {
		return
	}

	timestamp := strings.TrimSpace(r.Header.Get("x-xamt-timestamp"))
	sig := strings.TrimSpace(r.Header.Get("x-xamt-signature-256"))
	deliveryID := strings.TrimSpace(r.Header.Get("x-xamt-delivery"))
	eventType := strings.TrimSpace(r.Header.Get("x-xamt-event"))

	bot, err := h.bots.GetByExternalID(r.Context(), externalBotID)
	if err != nil {
		h.respondError(w, err, "bot_id", externalBotID)
		return
	}
	if bot == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "bot_not_found"})
		return
	}

	if timestamp == "" || sig == "" || deliveryID == "" || eventType == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "missing_headers"})
		return
	}

	if err := signature.Verify(rawBody, timestamp, sig, bot.SigningSecret.Expose(), time.Now().UTC(), h.tolerance); err != nil {
		h.respondError(w, err, "bot_id", externalBotID)
		return
	}

	payload, err := decodeJSONMap(rawBody)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid_json"})
		return
	}

	result, event, err := h.events.AcceptDelivery(r.Context(), *bot, store.DeliveryInput{
		ExternalEventID: deliveryID,
		EventType:       eventType,
		Payload:         payload,
	})
	if err != nil {
		if errors.Is(err, store.ErrBotDisabled) {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": "ignored", "reason": "bot_disabled"})
			return
		}
		h.respondError(w, err, "bot_id", externalBotID)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"result":   result,
		"event_id": event.ExternalEventID,
	})
}

func (h *WebhookHandler) HandleNomioReviews(w http.ResponseWriter, r *http.Request) {
	externalBotID := r.PathValue("external_bot_id")
	rawBody, ok := readRawBody(w, r)
	if !ok {
		return
	}

	keyID := strings.TrimSpace(r.Header.Get("x-nomio-key-id"))
	timestamp := strings.TrimSpace(r.Header.Get("x-nomio-timestamp"))
	sig := strings.TrimSpace(r.Header.Get("x-nomio-signature"))
	eventID := strings.TrimSpace(r.Header.Get("x-nomio-event-id"))

	if keyID == "" || timestamp == "" || sig == "" || eventID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "missing_headers"})
		return
	}

	if err := h.nomioSvc.VerifyRequest(rawBody, keyID, timestamp, sig); err != nil {
		h.respondError(w, err, "source", "nomio")
		return
	}

	payload, err := decodeJSONMap(rawBody)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid_json"})
		return
	}

	if isConnectivityTest(payload) {
		writeJSON(w, http.StatusAccepted, map[string]any{
			"ok":       true,
			"result":   "connectivity_ok",
			"event_id": eventID,
		})
		return
	}

	bot, err := h.nomioSvc.FetchReviewBot(r.Context(), externalBotID)
	if err != nil {
		if errors.Is(err, nomio.ErrBotDisabled) {
			writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "result": "ignored", "reason": "bot_disabled"})
			return
		}
		h.respondError(w, err, "source", "nomio")
		return
	}

	result, event, err := h.events.AcceptDelivery(r.Context(), *bot, store.DeliveryInput{
		ExternalEventID: eventID,
		EventType:       resolveNomioEventType(payload),
		Payload:         payload,
	})
	if err != nil {
		if errors.Is(err, store.ErrBotDisabled) {
			writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "result": "ignored", "reason": "bot_disabled"})
			return
		}
		h.respondError(w, err, "source", "nomio")
		return
	}

	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":       true,
		"result":   result,
		"event_id": event.ExternalEventID,
	})
}

func (h *WebhookHandler) respondError(w http.ResponseWriter, err error, logArgs ...any) {
	switch {
	case errors.Is(err, store.ErrInvalidEvent):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"ok": false, "error": "invalid_event"})
	case errors.Is(err, store.ErrEnqueueFailed):
		args := append(logArgs, "error", err)
		h.logger.Error("webhook enqueue failed", args...)
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "enqueue_failed"})
	case errors.Is(err, nomio.ErrBotNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "bot_not_found"})
	case errors.Is(err, nomio.ErrMissingHeaders):
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "missing_headers"})
	case errors.Is(err, nomio.ErrMissingKeyID):
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "missing_key_id"})
	case errors.Is(err, nomio.ErrNotConfigured):
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "not_configured"})
	case errors.Is(err, nomio.ErrUnknownKeyID):
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unknown_key_id"})
	case errors.Is(err, signature.ErrInvalidTimestamp):
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "invalid_timestamp"})
	case errors.Is(err, signature.ErrTimestampOutOfRange):
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "timestamp_out_of_range"})
	case errors.Is(err, signature.ErrInvalidSignature):
		h.logger.Warn("webhook signature rejected", logArgs...)
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "invalid_signature"})
	default:
		args := append(logArgs, "error", err)
		h.logger.Error("webhook accept failed", args...)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "internal_error"})
	}
}

func readRawBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxWebhookBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"ok": false, "error": "payload_too_large"})
			return nil, false
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid_body"})
		return nil, false
	}
	return body, true
}

func decodeJSONMap(raw []byte) (map[string]any, error) {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return map[string]any{}, nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return nil, errors.New("invalid_json")
	}
	return m, nil
}

func isConnectivityTest(payload map[string]any) bool {
	data, ok := payload["data"].(map[string]any)
	if !ok {
		return false
	}
	op, _ := data["operation"].(string)
	return op == "connectivity_test"
}

func resolveNomioEventType(payload map[string]any) string {
	if s, ok := payload["event_type"].(string); ok && strings.TrimSpace(s) != "" {
		return strings.TrimSpace(s)
	}
	if s, ok := payload["type"].(string); ok && strings.TrimSpace(s) != "" {
		return strings.TrimSpace(s)
	}
	return "review.updated"
}
