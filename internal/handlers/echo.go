package handlers

import (
	"context"

	"xamt-bot/internal/domain"
	"xamt-bot/internal/runtime"
	"xamt-bot/internal/xamtclient"
)

type Echo struct {
	client *xamtclient.Client
}

func NewEcho(client *xamtclient.Client) *Echo {
	return &Echo{client: client}
}

func (h *Echo) HandleEvent(ctx context.Context, bot domain.BotInstance, event domain.EventInbox) runtime.Result {
	if event.EventType != "message.created" {
		return runtime.Result{Outcome: runtime.OutcomeIgnored, Reason: "unsupported_event"}
	}

	payload := asMap(event.Payload)
	data := asMap(payload["data"])
	message := asMap(payload["message"])

	author := asMap(data["author"])
	if len(author) == 0 {
		author = asMap(message["author"])
	}
	if presentStr(author["type"]) == "bot" {
		return runtime.Result{Outcome: runtime.OutcomeIgnored, Reason: "bot_author"}
	}

	channelID := firstNonEmpty(presentStr(data["channel_id"]), presentStr(payload["channel_id"]))
	if channelID == "" {
		return runtime.Result{
			Outcome:   runtime.OutcomePermanentError,
			ErrorCode: "missing_channel_id",
			Reason:    "missing_channel_id",
		}
	}

	content := firstNonEmpty(presentStr(data["content"]), presentStr(message["body"]))
	messageID := firstNonEmpty(presentStr(data["message_id"]), presentStr(message["id"]))
	nonce := "echo:" + event.ExternalEventID

	resp, err := h.client.CreateMessage(ctx, bot, channelID, xamtclient.CreateMessageInput{
		Body:      "Echo: " + content,
		ReplyToID: messageID,
		Nonce:     nonce,
	})
	if err != nil {
		return mapClientError(err)
	}
	if resp.Replayed {
		return runtime.Result{
			Outcome:  runtime.OutcomeOK,
			Metadata: map[string]any{"replayed": true, "channel_id": channelID},
		}
	}
	return runtime.Result{
		Outcome: runtime.OutcomeOK,
		Metadata: map[string]any{
			"channel_id":       channelID,
			"reply_message_id": extractNestedString(resp.Body, "data", "id"),
		},
	}
}
