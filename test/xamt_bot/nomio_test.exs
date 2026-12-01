defmodule XamtBot.NomioTest do
  use XamtBot.DataCase, async: false

  alias XamtBot.Fixtures
  alias XamtBot.Nomio

  setup do
    previous = Application.get_env(:xamt_bot, XamtBot.Nomio)

    on_exit(fn ->
      Application.put_env(:xamt_bot, XamtBot.Nomio, previous || [])
    end)

    :ok
  end

  test "verify_request returns unknown_key_id when only service_keys are configured" do
    Application.put_env(:xamt_bot, XamtBot.Nomio,
      service_key_id: nil,
      service_secret: nil,
      service_keys: %{"nomio-v1" => "sec1", "nomio-v2" => "sec2"}
    )

    assert {:error, :unknown_key_id} =
             Nomio.verify_request("{}", "nomio-v3", "1", "sha256=00")
  end

  test "verify_request returns not_configured when no secrets are set" do
    Application.put_env(:xamt_bot, XamtBot.Nomio,
      service_key_id: nil,
      service_secret: nil,
      service_keys: %{}
    )

    assert {:error, :not_configured} =
             Nomio.verify_request("{}", "nomio-v1", "1", "sha256=00")
  end

  test "verify_request returns not_configured when service_keys only contain blanks" do
    Application.put_env(:xamt_bot, XamtBot.Nomio,
      service_key_id: nil,
      service_secret: nil,
      service_keys: %{"nomio-v1" => "", "nomio-v2" => "   "}
    )

    assert {:error, :not_configured} =
             Nomio.verify_request("{}", "nomio-v1", "1", "sha256=00")
  end

  test "verify_request returns missing_key_id for blank key id" do
    Application.put_env(:xamt_bot, XamtBot.Nomio,
      service_key_id: "nomio-v1",
      service_secret: "secret",
      service_keys: %{}
    )

    assert {:error, :missing_key_id} =
             Nomio.verify_request("{}", "", "1", "sha256=00")
  end

  test "fetch_review_bot can target a specific external_bot_id" do
    first =
      Fixtures.bot_instance_fixture(%{
        "handler_key" => "nomio_review",
        "name" => "First"
      })

    second =
      Fixtures.bot_instance_fixture(%{
        "handler_key" => "nomio_review",
        "name" => "Second"
      })

    assert {:ok, bot} = Nomio.fetch_review_bot(second.external_bot_id)
    assert bot.id == second.id

    assert {:ok, default} = Nomio.fetch_review_bot()
    assert default.id == first.id
  end

  test "fetch_review_bot returns bot_disabled for inactive targeted bot" do
    bot =
      Fixtures.bot_instance_fixture(%{
        "handler_key" => "nomio_review",
        "status" => "disabled"
      })

    assert {:error, :bot_disabled} = Nomio.fetch_review_bot(bot.external_bot_id)
  end

  test "fetch_review_bot returns bot_not_found for non-uuid external_bot_id" do
    assert {:error, :bot_not_found} = Nomio.fetch_review_bot("not-a-uuid")
  end
end
