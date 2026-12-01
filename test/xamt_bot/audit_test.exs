defmodule XamtBot.AuditTest do
  use XamtBot.DataCase, async: true

  import Ecto.Query

  alias XamtBot.Audit
  alias XamtBot.Audit.OutboundRequest
  alias XamtBot.Fixtures
  alias XamtBot.Repo

  setup do
    bot = Fixtures.bot_instance_fixture()
    %{bot: bot}
  end

  test "claim_outbound grants pending then blocks in-flight peers", %{bot: bot} do
    key = "nonce-#{System.unique_integer([:positive])}"

    attrs = %{
      bot_instance_id: bot.id,
      idempotency_key: key,
      operation: "messages.create",
      target_id: Ecto.UUID.generate()
    }

    assert {:ok, :claimed, pending} = Audit.claim_outbound(attrs)
    assert pending.status == "pending"
    assert {:error, :in_flight} = Audit.claim_outbound(attrs)
  end

  test "claim_outbound replays succeeded and reclaims failed", %{bot: bot} do
    key = "nonce-#{System.unique_integer([:positive])}"

    attrs = %{
      bot_instance_id: bot.id,
      idempotency_key: key,
      operation: "messages.create",
      target_id: Ecto.UUID.generate()
    }

    assert {:ok, :claimed, _} = Audit.claim_outbound(attrs)

    assert {:ok, _} =
             Audit.remember_outbound(Map.merge(attrs, %{status: "succeeded", response_code: 200}))

    assert {:ok, :replayed, succeeded} = Audit.claim_outbound(attrs)
    assert succeeded.status == "succeeded"

    failed_key = "nonce-failed-#{System.unique_integer([:positive])}"
    failed_attrs = Map.put(attrs, :idempotency_key, failed_key)

    assert {:ok, :claimed, _} = Audit.claim_outbound(failed_attrs)

    assert {:ok, _} =
             Audit.remember_outbound(
               Map.merge(failed_attrs, %{status: "failed", response_code: 500})
             )

    assert {:ok, :claimed, reclaimed} = Audit.claim_outbound(failed_attrs)
    assert reclaimed.status == "pending"
  end

  test "remember_outbound does not overwrite a succeeded row", %{bot: bot} do
    key = "nonce-mono-#{System.unique_integer([:positive])}"

    attrs = %{
      bot_instance_id: bot.id,
      idempotency_key: key,
      operation: "messages.create",
      target_id: Ecto.UUID.generate()
    }

    assert {:ok, :claimed, _} = Audit.claim_outbound(attrs)

    assert {:ok, succeeded} =
             Audit.remember_outbound(
               Map.merge(attrs, %{status: "succeeded", response_code: 200, request_id: "req-1"})
             )

    assert succeeded.status == "succeeded"

    assert {:ok, kept} =
             Audit.remember_outbound(
               Map.merge(attrs, %{status: "failed", response_code: 500, request_id: "req-2"})
             )

    assert kept.status == "succeeded"
    assert kept.response_code == 200
    assert kept.request_id == "req-1"
  end

  test "claim_outbound reclaims stale pending locks", %{bot: bot} do
    key = "nonce-stale-#{System.unique_integer([:positive])}"

    attrs = %{
      bot_instance_id: bot.id,
      idempotency_key: key,
      operation: "messages.create",
      target_id: Ecto.UUID.generate()
    }

    assert {:ok, :claimed, pending} = Audit.claim_outbound(attrs)

    stale_at = DateTime.add(DateTime.utc_now(), -120, :second)

    {1, _} =
      from(o in OutboundRequest, where: o.id == ^pending.id)
      |> Repo.update_all(set: [updated_at: stale_at])

    assert {:ok, :claimed, reclaimed} = Audit.claim_outbound(attrs)
    assert reclaimed.id == pending.id
    assert reclaimed.status == "pending"
    assert DateTime.compare(reclaimed.updated_at, stale_at) == :gt
  end
end
