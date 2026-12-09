package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"xamt-bot/internal/nomio"
	"xamt-bot/internal/signature"
	"xamt-bot/internal/store"
)

func TestRespondErrorStatusMapping(t *testing.T) {
	h := &WebhookHandler{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}

	cases := []struct {
		name string
		err  error
		code int
		body string
	}{
		{"invalid_event", store.ErrInvalidEvent, http.StatusUnprocessableEntity, "invalid_event"},
		{"invalid_event_wrapped", errors.Join(store.ErrInvalidEvent, errors.New("blank id")), http.StatusUnprocessableEntity, "invalid_event"},
		{"enqueue_failed", store.ErrEnqueueFailed, http.StatusServiceUnavailable, "enqueue_failed"},
		{"enqueue_failed_wrapped", errors.Join(store.ErrEnqueueFailed, errors.New("db down")), http.StatusServiceUnavailable, "enqueue_failed"},
		{"bot_not_found", nomio.ErrBotNotFound, http.StatusNotFound, "bot_not_found"},
		{"missing_headers", nomio.ErrMissingHeaders, http.StatusBadRequest, "missing_headers"},
		{"not_configured", nomio.ErrNotConfigured, http.StatusServiceUnavailable, "not_configured"},
		{"unknown_key", nomio.ErrUnknownKeyID, http.StatusUnauthorized, "unknown_key_id"},
		{"bad_timestamp", signature.ErrInvalidTimestamp, http.StatusUnauthorized, "invalid_timestamp"},
		{"ts_range", signature.ErrTimestampOutOfRange, http.StatusUnauthorized, "timestamp_out_of_range"},
		{"bad_sig", signature.ErrInvalidSignature, http.StatusUnauthorized, "invalid_signature"},
		{"fallback", errors.New("boom"), http.StatusInternalServerError, "internal_error"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.respondError(rec, tc.err)
			if rec.Code != tc.code {
				t.Fatalf("status = %d, want %d", rec.Code, tc.code)
			}
			var payload map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatalf("json: %v", err)
			}
			if got, _ := payload["error"].(string); got != tc.body {
				t.Fatalf("error = %q, want %q", got, tc.body)
			}
		})
	}
}
