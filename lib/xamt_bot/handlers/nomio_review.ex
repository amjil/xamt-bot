defmodule XamtBot.Handlers.NomioReview do
  @moduledoc """
  Receives Nomio review and report notifications and posts formatted messages to a Xamt channel.
  """

  @behaviour XamtBot.Runtime.Handler

  alias XamtBot.Bots.BotInstance
  alias XamtBot.Clients.XamtClient
  alias XamtBot.Events.EventInbox

  @review_events [
    "review.created",
    "review.updated",
    "review.completed",
    "nomio.review.created",
    "nomio.review.updated",
    "nomio.review.completed",
    "review.submitted"
  ]

  @report_events [
    "report.created",
    "report.updated",
    "nomio.report.created",
    "nomio.report.updated"
  ]

  @impl true
  def handle_event(%BotInstance{} = bot, %EventInbox{} = event) do
    cond do
      event.event_type in @review_events ->
        forward_to_xamt(bot, event, :review)

      event.event_type in @report_events ->
        forward_to_xamt(bot, event, :report)

      true ->
        {:ignored, :unsupported_event}
    end
  end

  defp forward_to_xamt(bot, event, kind) do
    payload = event.payload || %{}
    data = as_map(Map.get(payload, "data") || payload)
    raw_content = Map.get(data, "content")
    content = as_map(raw_content)
    destination = as_map(Map.get(data, "destination"))

    channel_id =
      present_str(Map.get(destination, "channel_id")) ||
        present_str(Map.get(data, "channel_id")) ||
        present_str(Map.get(payload, "channel_id")) ||
        present_str(Map.get(bot.config || %{}, "default_channel_id"))

    if is_nil(channel_id) do
      {:error, :missing_channel_id}
    else
      body =
        case kind do
          :review -> format_review_message(event.event_type, data, content, raw_content)
          :report -> format_report_message(event.event_type, data)
        end

      nonce = "nomio_#{kind}:#{event.external_event_id}"

      case XamtClient.create_message(bot, channel_id, %{body: body, nonce: nonce}) do
        {:ok, :replayed, _existing} ->
          {:ok, %{"replayed" => true, "channel_id" => channel_id}}

        {:ok, %{body: resp}} ->
          reply_id = get_in(resp, ["data", "id"])
          {:ok, %{"channel_id" => channel_id, "message_id" => reply_id}}

        {:error, {:unauthorized, _} = err} ->
          {:error, err}

        {:error, {:forbidden, _} = err} ->
          {:error, err}

        {:error, :in_flight} ->
          {:error, :retry, :in_flight}

        {:error, {:rate_limited, _} = err} ->
          {:error, :retry, err}

        {:error, {:server_error, _, _} = err} ->
          {:error, :retry, err}

        {:error, {:transport_error, _} = err} ->
          {:error, :retry, err}

        {:error, reason} ->
          {:error, reason}
      end
    end
  end

  defp format_review_message(event_type, data, content, raw_content) do
    decision = as_map(Map.get(data, "decision"))

    title =
      present_str(Map.get(content, "title")) ||
        present_str(Map.get(data, "title")) ||
        "Untitled review"

    submitter =
      present_str(Map.get(content, "author_display_name")) ||
        present_str(Map.get(data, "submitter")) ||
        "Unknown user"

    status =
      present_str(Map.get(data, "status")) ||
        status_for_event(event_type)

    url =
      present_str(Map.get(content, "review_url")) ||
        present_str(Map.get(data, "review_url")) ||
        present_str(Map.get(data, "url")) ||
        present_str(Map.get(content, "content_url")) ||
        present_str(Map.get(data, "content_url"))

    summary =
      present_str(Map.get(content, "summary")) ||
        present_str(Map.get(data, "summary")) ||
        present_str(Map.get(decision, "reason_summary")) ||
        content_text_fallback(raw_content)

    headline =
      case event_type do
        e when e in ["review.completed", "nomio.review.completed"] ->
          "**[Nomio Review Result]** #{title}"

        _ ->
          "**[Nomio Review]** #{title}"
      end

    decision_line =
      case present_str(humanize_decision(Map.get(decision, "action"))) do
        nil -> nil
        action -> "- **Decision:** #{action}"
      end

    reviewer_line =
      case present_str(Map.get(decision, "reviewer_display_name")) do
        nil -> nil
        name -> "- **Reviewer:** #{name}"
      end

    [
      headline,
      "- **Status:** #{humanize_status(status)}",
      "- **Submitted by:** #{submitter}",
      decision_line,
      reviewer_line,
      if(summary, do: "- **Summary:** #{summary}"),
      if(url, do: "- **Review link:** #{url}")
    ]
    |> Enum.reject(&is_nil/1)
    |> Enum.join("\n")
  end

  defp format_report_message(event_type, data) do
    decision = as_map(Map.get(data, "decision"))
    target_type = present_str(Map.get(data, "target_type")) || "content"
    title = present_str(Map.get(data, "target_title")) || humanize_target_type(target_type)
    scope = present_str(Map.get(data, "report_scope")) || "content"
    reason = present_str(Map.get(data, "reason")) || "unspecified"
    reporter = present_str(Map.get(data, "reporter_display_name")) || "Unknown user"
    details = present_str(Map.get(data, "details_summary"))
    admin_url = present_str(Map.get(data, "admin_url"))
    content_url = present_str(Map.get(data, "content_url"))
    status = present_str(Map.get(data, "status")) || "pending"

    headline =
      case event_type do
        e when e in ["report.updated", "nomio.report.updated"] ->
          "**[Nomio Report Update]** #{title}"

        _ ->
          "**[Nomio Report]** #{title}"
      end

    decision_line =
      case present_str(humanize_report_action(Map.get(decision, "action"))) do
        nil -> nil
        action -> "- **Decision:** #{action}"
      end

    reviewer_line =
      case present_str(Map.get(decision, "reviewer_display_name")) do
        nil -> nil
        name -> "- **Moderator:** #{name}"
      end

    [
      headline,
      "- **Scope:** #{humanize_scope(scope)}",
      "- **Target:** #{humanize_target_type(target_type)}",
      "- **Status:** #{humanize_status(status)}",
      decision_line,
      reviewer_line,
      "- **Reason:** #{reason}",
      "- **Reported by:** #{reporter}",
      if(details, do: "- **Details:** #{details}"),
      if(content_url, do: "- **Content link:** #{content_url}"),
      if(admin_url, do: "- **Admin link:** #{admin_url}")
    ]
    |> Enum.reject(&is_nil/1)
    |> Enum.join("\n")
  end

  defp humanize_report_action(action) when is_binary(action) do
    case String.downcase(String.trim(action)) do
      "dismiss" -> "Dismissed"
      "resolved" -> "Resolved"
      "reject" -> "Rejected"
      "rejected" -> "Rejected"
      "reviewing" -> "Marked reviewing"
      "remove_content" -> "Content removed"
      "ban_user" -> "User banned"
      "" -> nil
      other -> other
    end
  end

  defp humanize_report_action(action) when is_atom(action) or is_number(action),
    do: to_string(action)

  defp humanize_report_action(_), do: nil

  defp status_for_event(event) when event in ["review.completed", "nomio.review.completed"],
    do: "completed"

  defp status_for_event(event) when event in ["review.updated", "nomio.review.updated"],
    do: "updated"

  defp status_for_event(_), do: "pending"

  defp humanize_status(status) when is_binary(status) do
    case String.downcase(String.trim(status)) do
      "pending" -> "Pending review"
      "pending_review" -> "Pending review"
      "open" -> "Open"
      "reviewing" -> "Reviewing"
      "approved" -> "Approved"
      "rejected" -> "Rejected"
      "resolved" -> "Resolved"
      "changes_requested" -> "Changes requested"
      "cancelled" -> "Cancelled"
      "completed" -> "Completed"
      "updated" -> "Updated"
      other -> other
    end
  end

  defp humanize_status(_), do: "Pending review"

  defp humanize_decision(action) when is_binary(action) do
    case String.downcase(String.trim(action)) do
      "approve" -> "Approve"
      "approved" -> "Approve"
      "reject" -> "Reject"
      "rejected" -> "Reject"
      "request_changes" -> "Request changes"
      "changes_requested" -> "Request changes"
      "cancel" -> "Cancel"
      "cancelled" -> "Cancel"
      "" -> nil
      other -> other
    end
  end

  defp humanize_decision(action) when is_atom(action) or is_number(action), do: to_string(action)
  defp humanize_decision(_), do: nil

  defp humanize_scope("discover"), do: "Discover"
  defp humanize_scope(_), do: "Content"

  defp humanize_target_type(type) when is_binary(type) do
    case String.downcase(String.trim(type)) do
      "article" -> "Article"
      "question" -> "Question"
      "answer" -> "Answer"
      "comment" -> "Comment"
      "user" -> "User"
      "post" -> "Discover post"
      "" -> "Content"
      other -> other
    end
  end

  defp humanize_target_type(type) when is_atom(type) or is_number(type), do: to_string(type)
  defp humanize_target_type(_), do: "Content"

  defp as_map(value) when is_map(value), do: value
  defp as_map(_), do: %{}

  defp present_str(val) when is_binary(val) do
    case String.trim(val) do
      "" -> nil
      trimmed -> trimmed
    end
  end

  defp present_str(_), do: nil

  defp content_text_fallback(text) when is_binary(text) do
    case String.trim(text) do
      "" -> nil
      trimmed -> trimmed
    end
  end

  defp content_text_fallback(_), do: nil
end
