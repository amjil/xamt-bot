defmodule XamtBot.Handlers.NomioReviewTest do
  use XamtBot.DataCase, async: false

  alias XamtBot.Events
  alias XamtBot.Events.EventInbox
  alias XamtBot.Fixtures
  alias XamtBot.Handlers.NomioReview
  alias XamtBot.Repo

  setup do
    bot =
      Fixtures.bot_instance_fixture(%{
        "handler_key" => "nomio_review",
        "config" => %{"default_channel_id" => Ecto.UUID.generate()}
      })

    previous = Application.get_env(:xamt_bot, XamtBot.Clients.XamtClient)

    on_exit(fn ->
      Application.put_env(:xamt_bot, XamtBot.Clients.XamtClient, previous || [])
    end)

    %{bot: bot}
  end

  test "forwards review.created to Xamt channel in English", %{bot: bot} do
    test_pid = self()
    channel_id = bot.config["default_channel_id"]

    stub_xamt(fn conn ->
      {:ok, body, conn} = Plug.Conn.read_body(conn)
      send(test_pid, {:xamt_api, conn.method, conn.request_path, Jason.decode!(body)})
      Req.Test.json(conn, %{ok: true, data: %{id: Ecto.UUID.generate()}})
    end)

    event =
      insert_event(bot, %{
        "data" => %{
          "status" => "pending",
          "content" => %{
            "title" => "Expense report",
            "author_display_name" => "alice",
            "summary" => "Travel reimbursement 1200",
            "review_url" => "https://nomio.example/admin/reviews/1"
          }
        }
      })

    assert {:ok, meta} = NomioReview.handle_event(bot, event)
    assert meta["channel_id"] == channel_id
    assert meta["message_id"]

    assert_received {:xamt_api, "POST", path, body}
    assert path =~ "/api/v1/bot/channels/#{channel_id}/messages"
    assert body["nonce"] == "nomio_review:#{event.external_event_id}"
    assert body["body"] =~ "**[Nomio Review]** Expense report"
    assert body["body"] =~ "Status:"
    assert body["body"] =~ "Pending review"
    assert body["body"] =~ "Submitted by:"
    assert body["body"] =~ "alice"
    assert body["body"] =~ "Summary:"
    assert body["body"] =~ "Travel reimbursement 1200"
    assert body["body"] =~ "Review link:"
    assert body["body"] =~ "https://nomio.example/admin/reviews/1"
  end

  test "prefers destination.channel_id over bot default", %{bot: bot} do
    test_pid = self()
    payload_channel_id = Ecto.UUID.generate()

    stub_xamt(fn conn ->
      send(test_pid, {:xamt_api, conn.request_path})
      Req.Test.json(conn, %{ok: true, data: %{id: Ecto.UUID.generate()}})
    end)

    event =
      insert_event(bot, %{
        "data" => %{
          "content" => %{"title" => "Contract review"},
          "destination" => %{"channel_id" => payload_channel_id}
        }
      })

    assert {:ok, meta} = NomioReview.handle_event(bot, event)
    assert meta["channel_id"] == payload_channel_id
    assert_received {:xamt_api, path}
    assert path =~ payload_channel_id
  end

  test "formats review.completed with decision details in English", %{bot: bot} do
    test_pid = self()

    stub_xamt(fn conn ->
      {:ok, body, conn} = Plug.Conn.read_body(conn)
      send(test_pid, {:xamt_body, Jason.decode!(body)})
      Req.Test.json(conn, %{ok: true, data: %{id: Ecto.UUID.generate()}})
    end)

    event =
      insert_event(
        bot,
        %{
          "data" => %{
            "status" => "approved",
            "decision" => %{
              "action" => "approve",
              "reviewer_display_name" => "bob",
              "reason_summary" => "Looks good to publish"
            },
            "review_url" => "https://nomio.example/admin/reviews/2",
            "destination" => %{"channel_id" => bot.config["default_channel_id"]}
          }
        },
        "review.completed"
      )

    assert {:ok, _} = NomioReview.handle_event(bot, event)
    assert_received {:xamt_body, body}
    assert body["body"] =~ "**[Nomio Review Result]**"
    assert body["body"] =~ "Approved"
    assert body["body"] =~ "Decision:"
    assert body["body"] =~ "Approve"
    assert body["body"] =~ "Reviewer:"
    assert body["body"] =~ "bob"
    assert body["body"] =~ "Looks good to publish"
  end

  test "forwards report.created to Xamt channel in English", %{bot: bot} do
    test_pid = self()
    channel_id = bot.config["default_channel_id"]

    stub_xamt(fn conn ->
      {:ok, body, conn} = Plug.Conn.read_body(conn)
      send(test_pid, {:xamt_api, conn.method, conn.request_path, Jason.decode!(body)})
      Req.Test.json(conn, %{ok: true, data: %{id: Ecto.UUID.generate()}})
    end)

    event =
      insert_event(
        bot,
        %{
          "data" => %{
            "report_scope" => "content",
            "status" => "pending",
            "target_type" => "article",
            "target_title" => "Spammy article",
            "reason" => "spam",
            "details_summary" => "Looks like ads",
            "reporter_display_name" => "carol",
            "admin_url" => "https://nomio.example/admin/reports",
            "content_url" => "https://nomio.example/articles/spammy",
            "destination" => %{"channel_id" => channel_id}
          }
        },
        "report.created"
      )

    assert {:ok, meta} = NomioReview.handle_event(bot, event)
    assert meta["channel_id"] == channel_id

    assert_received {:xamt_api, "POST", path, body}
    assert path =~ "/api/v1/bot/channels/#{channel_id}/messages"
    assert body["nonce"] == "nomio_report:#{event.external_event_id}"
    assert body["body"] =~ "**[Nomio Report]** Spammy article"
    assert body["body"] =~ "Scope:"
    assert body["body"] =~ "Content"
    assert body["body"] =~ "Target:"
    assert body["body"] =~ "Article"
    assert body["body"] =~ "Reason:"
    assert body["body"] =~ "spam"
    assert body["body"] =~ "Reported by:"
    assert body["body"] =~ "carol"
    assert body["body"] =~ "Admin link:"
    assert body["body"] =~ "https://nomio.example/admin/reports"
  end

  test "forwards report.updated with decision details", %{bot: bot} do
    test_pid = self()
    channel_id = bot.config["default_channel_id"]

    stub_xamt(fn conn ->
      {:ok, body, conn} = Plug.Conn.read_body(conn)
      send(test_pid, {:xamt_body, Jason.decode!(body)})
      Req.Test.json(conn, %{ok: true, data: %{id: Ecto.UUID.generate()}})
    end)

    event =
      insert_event(
        bot,
        %{
          "data" => %{
            "report_scope" => "content",
            "status" => "resolved",
            "target_type" => "article",
            "target_title" => "Handled article",
            "reason" => "spam",
            "reporter_display_name" => "carol",
            "decision" => %{
              "action" => "dismiss",
              "reviewer_display_name" => "admin"
            },
            "admin_url" => "https://nomio.example/admin/reports",
            "destination" => %{"channel_id" => channel_id}
          }
        },
        "report.updated"
      )

    assert {:ok, _} = NomioReview.handle_event(bot, event)
    assert_received {:xamt_body, body}
    assert body["nonce"] == "nomio_report:#{event.external_event_id}"
    assert body["body"] =~ "**[Nomio Report Update]** Handled article"
    assert body["body"] =~ "Decision:"
    assert body["body"] =~ "Dismissed"
    assert body["body"] =~ "Moderator:"
    assert body["body"] =~ "admin"
    assert body["body"] =~ "Resolved"
  end

  test "returns missing_channel_id when neither payload nor config provides one" do
    bot = Fixtures.bot_instance_fixture(%{"handler_key" => "nomio_review", "config" => %{}})
    event = insert_event(bot, %{"data" => %{"content" => %{"title" => "No channel"}}})
    assert {:error, :missing_channel_id} = NomioReview.handle_event(bot, event)
  end

  test "tolerates string content/decision/destination without BadMapError", %{bot: bot} do
    test_pid = self()
    channel_id = bot.config["default_channel_id"]

    stub_xamt(fn conn ->
      {:ok, body, conn} = Plug.Conn.read_body(conn)
      send(test_pid, {:xamt_body, Jason.decode!(body)})
      Req.Test.json(conn, %{ok: true, data: %{id: Ecto.UUID.generate()}})
    end)

    event =
      insert_event(bot, %{
        "data" => %{
          "title" => "Flat payload review",
          "status" => "pending",
          "content" => "这是一段待审核文本",
          "decision" => "approved",
          "destination" => "not-a-map",
          "channel_id" => channel_id
        }
      })

    assert {:ok, meta} = NomioReview.handle_event(bot, event)
    assert meta["channel_id"] == channel_id

    assert_received {:xamt_body, body}
    assert body["body"] =~ "**[Nomio Review]** Flat payload review"
    assert body["body"] =~ "这是一段待审核文本"
  end

  test "ignores unsupported event types", %{bot: bot} do
    event = insert_event(bot, %{}, "message.created")
    assert {:ignored, :unsupported_event} = NomioReview.handle_event(bot, event)
  end

  test "retries on rate limited responses", %{bot: bot} do
    stub_xamt(fn conn ->
      conn
      |> Plug.Conn.put_resp_content_type("application/json")
      |> Plug.Conn.send_resp(429, Jason.encode!(%{ok: false, error: "rate_limited"}))
    end)

    event =
      insert_event(bot, %{
        "data" => %{
          "content" => %{"title" => "Rate limited"},
          "destination" => %{"channel_id" => bot.config["default_channel_id"]}
        }
      })

    assert {:error, :retry, {:rate_limited, "rate_limited"}} =
             NomioReview.handle_event(bot, event)
  end

  defp stub_xamt(fun) do
    Application.put_env(:xamt_bot, XamtBot.Clients.XamtClient,
      base_url: "http://xamt.test",
      receive_timeout: 1_000,
      req_options: [plug: {Req.Test, XamtBot.Clients.XamtClient}]
    )

    Req.Test.stub(XamtBot.Clients.XamtClient, fun)
  end

  defp insert_event(bot, payload, type \\ "review.created") do
    event_id = Map.get(payload, "event_id") || Ecto.UUID.generate()

    {:ok, :queued, event} =
      Events.accept_delivery(bot, %{
        external_event_id: event_id,
        event_type: type,
        payload: payload
      })

    Repo.get!(EventInbox, event.id)
  end
end
