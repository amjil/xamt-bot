package httpapi

import (
	"log/slog"
	"net/http"
)

func NewRouter(webhooks *WebhookHandler, ops *OpsHandler, opsToken string, logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "service": "xamt-bot"})
	})
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "service": "xamt-bot", "status": "up"})
	})

	mux.HandleFunc("POST /webhooks/xamt/{external_bot_id}", webhooks.HandleXamt)
	mux.HandleFunc("POST /webhooks/nomio/reviews", webhooks.HandleNomioReviews)
	mux.HandleFunc("POST /webhooks/nomio/reviews/{external_bot_id}", webhooks.HandleNomioReviews)

	opsMux := http.NewServeMux()
	opsMux.HandleFunc("GET /ops/bots", ops.ListBots)
	opsMux.HandleFunc("GET /ops/bots/{id}", ops.ShowBot)
	opsMux.HandleFunc("GET /ops/events", ops.ListEvents)
	opsMux.HandleFunc("GET /ops/events/{id}", ops.ShowEvent)
	opsMux.HandleFunc("GET /ops/executions", ops.ListExecutions)

	mux.Handle("/ops/", OpsAuthMiddleware(opsToken, opsMux))

	return RecoverMiddleware(logger, mux)
}
