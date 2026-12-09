package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	"xamt-bot/internal/domain"
	"xamt-bot/internal/nomio"
	"xamt-bot/internal/store"
)

type OpsHandler struct {
	bots   *store.BotStore
	events *store.EventStore
	audit  *store.AuditStore
}

func NewOpsHandler(bots *store.BotStore, events *store.EventStore, audit *store.AuditStore) *OpsHandler {
	return &OpsHandler{bots: bots, events: events, audit: audit}
}

func (h *OpsHandler) ListBots(w http.ResponseWriter, r *http.Request) {
	bots, err := h.bots.List(r.Context(), r.URL.Query().Get("status"))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "internal_error"})
		return
	}
	out := make([]map[string]any, 0, len(bots))
	for _, b := range bots {
		out = append(out, serializeBot(b))
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": out})
}

func (h *OpsHandler) ShowBot(w http.ResponseWriter, r *http.Request) {
	bot, err := h.bots.GetByID(r.Context(), r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "internal_error"})
		return
	}
	if bot == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "not_found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": serializeBot(*bot)})
}

func (h *OpsHandler) ListEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	events, err := h.events.ListRecent(r.Context(), store.EventFilter{
		Limit:         parseLimit(q.Get("limit"), 50),
		Status:        q.Get("status"),
		BotInstanceID: q.Get("bot_instance_id"),
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "internal_error"})
		return
	}
	out := make([]map[string]any, 0, len(events))
	for _, ev := range events {
		out = append(out, serializeEvent(ev))
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": out})
}

func (h *OpsHandler) ShowEvent(w http.ResponseWriter, r *http.Request) {
	ev, err := h.events.GetByID(r.Context(), r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "internal_error"})
		return
	}
	if ev == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "not_found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": serializeEvent(*ev)})
}

func (h *OpsHandler) ListExecutions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	logs, err := h.audit.ListExecutions(r.Context(), store.ExecutionFilter{
		Limit:         parseLimit(q.Get("limit"), 50),
		Status:        q.Get("status"),
		BotInstanceID: q.Get("bot_instance_id"),
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "internal_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": logs})
}

func serializeBot(b domain.BotInstance) map[string]any {
	var nomioPath any
	if b.HandlerKey == nomio.HandlerKey {
		nomioPath = "/webhooks/nomio/reviews/" + b.ExternalBotID.String()
	}
	return map[string]any{
		"id":                 b.ID,
		"external_bot_id":    b.ExternalBotID,
		"name":               b.Name,
		"handler_key":        b.HandlerKey,
		"status":             b.Status,
		"webhook_path":       "/webhooks/xamt/" + b.ExternalBotID.String(),
		"nomio_webhook_path": nomioPath,
		"inserted_at":        b.InsertedAt,
		"updated_at":         b.UpdatedAt,
	}
}

func serializeEvent(e domain.EventInbox) map[string]any {
	return map[string]any{
		"id":                e.ID,
		"external_event_id": e.ExternalEventID,
		"event_type":        e.EventType,
		"status":            e.Status,
		"attempt_count":     e.AttemptCount,
		"bot_instance_id":   e.BotInstanceID,
		"bot_name":          e.BotName,
		"last_error":        e.LastError,
		"received_at":       e.ReceivedAt,
		"processed_at":      e.ProcessedAt,
	}
}

func parseLimit(raw string, fallback int) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return fallback
	}
	if n > 200 {
		return 200
	}
	return n
}
