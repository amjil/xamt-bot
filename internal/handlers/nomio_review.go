package handlers

import (
	"context"
	"fmt"
	"strings"

	"xamt-bot/internal/domain"
	"xamt-bot/internal/runtime"
	"xamt-bot/internal/xamtclient"
)

var reviewEvents = map[string]bool{
	"review.created":         true,
	"review.updated":         true,
	"review.completed":       true,
	"nomio.review.created":   true,
	"nomio.review.updated":   true,
	"nomio.review.completed": true,
	"review.submitted":       true,
}

var reportEvents = map[string]bool{
	"report.created":       true,
	"report.updated":       true,
	"nomio.report.created": true,
	"nomio.report.updated": true,
}

type NomioReview struct {
	client *xamtclient.Client
}

func NewNomioReview(client *xamtclient.Client) *NomioReview {
	return &NomioReview{client: client}
}

func (h *NomioReview) HandleEvent(ctx context.Context, bot domain.BotInstance, event domain.EventInbox) runtime.Result {
	var kind string
	switch {
	case reviewEvents[event.EventType]:
		kind = "review"
	case reportEvents[event.EventType]:
		kind = "report"
	default:
		return runtime.Result{Outcome: runtime.OutcomeIgnored, Reason: "unsupported_event"}
	}

	payload := asMap(event.Payload)
	data := asMap(payload["data"])
	if len(data) == 0 {
		data = payload
	}
	rawContent := data["content"]
	content := asMap(rawContent)
	destination := asMap(data["destination"])

	channelID := firstNonEmpty(
		presentStr(destination["channel_id"]),
		presentStr(data["channel_id"]),
		presentStr(payload["channel_id"]),
		presentStr(asMap(bot.Config)["default_channel_id"]),
	)
	if channelID == "" {
		return runtime.Result{
			Outcome:   runtime.OutcomePermanentError,
			ErrorCode: "missing_channel_id",
			Reason:    "missing_channel_id",
		}
	}

	var body string
	if kind == "review" {
		body = formatReviewMessage(event.EventType, data, content, rawContent)
	} else {
		body = formatReportMessage(event.EventType, data)
	}

	nonce := fmt.Sprintf("nomio_%s:%s", kind, event.ExternalEventID)
	resp, err := h.client.CreateMessage(ctx, bot, channelID, xamtclient.CreateMessageInput{
		Body:  body,
		Nonce: nonce,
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
			"channel_id": channelID,
			"message_id": extractNestedString(resp.Body, "data", "id"),
		},
	}
}

func formatReviewMessage(eventType string, data, content map[string]any, rawContent any) string {
	decision := asMap(data["decision"])

	title := firstNonEmpty(presentStr(content["title"]), presentStr(data["title"]), "Untitled review")
	submitter := firstNonEmpty(presentStr(content["author_display_name"]), presentStr(data["submitter"]), "Unknown user")
	status := firstNonEmpty(presentStr(data["status"]), statusForEvent(eventType))
	reviewURL := firstNonEmpty(
		presentStr(content["review_url"]),
		presentStr(data["review_url"]),
		presentStr(data["url"]),
		presentStr(content["content_url"]),
		presentStr(data["content_url"]),
	)
	summary := firstNonEmpty(
		presentStr(content["summary"]),
		presentStr(data["summary"]),
		presentStr(decision["reason_summary"]),
		presentStr(rawContent),
	)

	headline := fmt.Sprintf("**[Nomio Review]** %s", title)
	if eventType == "review.completed" || eventType == "nomio.review.completed" {
		headline = fmt.Sprintf("**[Nomio Review Result]** %s", title)
	}

	lines := []string{
		headline,
		fmt.Sprintf("- **Status:** %s", humanizeStatus(status)),
		fmt.Sprintf("- **Submitted by:** %s", submitter),
	}
	if action := humanizeDecision(decision["action"]); action != "" {
		lines = append(lines, fmt.Sprintf("- **Decision:** %s", action))
	}
	if reviewer := presentStr(decision["reviewer_display_name"]); reviewer != "" {
		lines = append(lines, fmt.Sprintf("- **Reviewer:** %s", reviewer))
	}
	if summary != "" {
		lines = append(lines, fmt.Sprintf("- **Summary:** %s", summary))
	}
	if reviewURL != "" {
		lines = append(lines, fmt.Sprintf("- **Review link:** %s", reviewURL))
	}
	return strings.Join(lines, "\n")
}

func formatReportMessage(eventType string, data map[string]any) string {
	decision := asMap(data["decision"])
	targetType := firstNonEmpty(presentStr(data["target_type"]), "content")
	title := firstNonEmpty(presentStr(data["target_title"]), humanizeTargetType(targetType))
	scope := firstNonEmpty(presentStr(data["report_scope"]), "content")
	reason := firstNonEmpty(presentStr(data["reason"]), "unspecified")
	reporter := firstNonEmpty(presentStr(data["reporter_display_name"]), "Unknown user")
	details := presentStr(data["details_summary"])
	adminURL := presentStr(data["admin_url"])
	contentURL := presentStr(data["content_url"])
	status := firstNonEmpty(presentStr(data["status"]), "pending")

	headline := fmt.Sprintf("**[Nomio Report]** %s", title)
	if eventType == "report.updated" || eventType == "nomio.report.updated" {
		headline = fmt.Sprintf("**[Nomio Report Update]** %s", title)
	}

	lines := []string{
		headline,
		fmt.Sprintf("- **Scope:** %s", humanizeScope(scope)),
		fmt.Sprintf("- **Target:** %s", humanizeTargetType(targetType)),
		fmt.Sprintf("- **Status:** %s", humanizeStatus(status)),
	}
	if action := humanizeReportAction(decision["action"]); action != "" {
		lines = append(lines, fmt.Sprintf("- **Decision:** %s", action))
	}
	if mod := presentStr(decision["reviewer_display_name"]); mod != "" {
		lines = append(lines, fmt.Sprintf("- **Moderator:** %s", mod))
	}
	lines = append(lines,
		fmt.Sprintf("- **Reason:** %s", reason),
		fmt.Sprintf("- **Reported by:** %s", reporter),
	)
	if details != "" {
		lines = append(lines, fmt.Sprintf("- **Details:** %s", details))
	}
	if contentURL != "" {
		lines = append(lines, fmt.Sprintf("- **Content link:** %s", contentURL))
	}
	if adminURL != "" {
		lines = append(lines, fmt.Sprintf("- **Admin link:** %s", adminURL))
	}
	return strings.Join(lines, "\n")
}

func statusForEvent(eventType string) string {
	switch eventType {
	case "review.completed", "nomio.review.completed":
		return "completed"
	case "review.updated", "nomio.review.updated":
		return "updated"
	default:
		return "pending"
	}
}

func humanizeStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "pending", "pending_review":
		return "Pending review"
	case "open":
		return "Open"
	case "reviewing":
		return "Reviewing"
	case "approved":
		return "Approved"
	case "rejected":
		return "Rejected"
	case "resolved":
		return "Resolved"
	case "changes_requested":
		return "Changes requested"
	case "cancelled":
		return "Cancelled"
	case "completed":
		return "Completed"
	case "updated":
		return "Updated"
	case "":
		return "Pending review"
	default:
		return status
	}
}

func humanizeDecision(raw any) string {
	s := scalarToString(raw)
	switch strings.ToLower(s) {
	case "approve", "approved":
		return "Approve"
	case "reject", "rejected":
		return "Reject"
	case "request_changes", "changes_requested":
		return "Request changes"
	case "cancel", "cancelled":
		return "Cancel"
	default:
		return s
	}
}

func humanizeReportAction(raw any) string {
	s := scalarToString(raw)
	switch strings.ToLower(s) {
	case "dismiss":
		return "Dismissed"
	case "resolved":
		return "Resolved"
	case "reject", "rejected":
		return "Rejected"
	case "reviewing":
		return "Marked reviewing"
	case "remove_content":
		return "Content removed"
	case "ban_user":
		return "User banned"
	default:
		return s
	}
}

func humanizeScope(scope string) string {
	if strings.ToLower(strings.TrimSpace(scope)) == "discover" {
		return "Discover"
	}
	return "Content"
}

func humanizeTargetType(raw any) string {
	s := scalarToString(raw)
	switch strings.ToLower(s) {
	case "article":
		return "Article"
	case "question":
		return "Question"
	case "answer":
		return "Answer"
	case "comment":
		return "Comment"
	case "user":
		return "User"
	case "post":
		return "Discover post"
	case "":
		return "Content"
	default:
		return s
	}
}
