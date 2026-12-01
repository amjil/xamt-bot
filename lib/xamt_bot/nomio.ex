defmodule XamtBot.Nomio do
  @moduledoc """
  Nomio → xamt-bot service authentication and bot lookup.

  Contract (from Nomio.Reviews.Webhook):

      signed_payload = "\#{timestamp}.\#{raw_body}"
      header = "sha256=" <> Base.encode16(HMAC-SHA256(secret, signed_payload), case: :lower)

  Headers:

  - `x-nomio-key-id`
  - `x-nomio-timestamp`
  - `x-nomio-signature`
  - `x-nomio-event-id`
  """

  alias XamtBot.Bots
  alias XamtBot.Bots.BotInstance
  alias XamtBot.Events.Signature

  @handler_key "nomio_review"

  def handler_key, do: @handler_key

  def config do
    Application.get_env(:xamt_bot, __MODULE__, [])
  end

  def service_key_id do
    Keyword.get(config(), :service_key_id)
  end

  def service_secret do
    Keyword.get(config(), :service_secret)
  end

  def service_keys do
    Keyword.get(config(), :service_keys, %{})
  end

  @doc """
  Verifies Nomio webhook headers against the configured service secret(s).
  """
  def verify_request(raw_body, key_id, timestamp, signature, opts \\ [])
      when is_binary(raw_body) do
    with :ok <- require_present(key_id, :missing_key_id),
         :ok <- require_present(timestamp, :missing_headers),
         :ok <- require_present(signature, :missing_headers),
         {:ok, secret} <- fetch_secret(key_id),
         :ok <- Signature.verify(raw_body, timestamp, signature, secret, opts) do
      :ok
    end
  end

  @doc """
  Returns the active bot instance registered for `nomio_review`.

  When `external_bot_id` is given, looks up that instance and requires
  `handler_key == "nomio_review"`. When omitted, falls back to the oldest
  active `nomio_review` instance.
  """
  def fetch_review_bot(external_bot_id \\ nil)

  def fetch_review_bot(nil), do: fetch_default_review_bot()
  def fetch_review_bot(""), do: fetch_default_review_bot()

  def fetch_review_bot(external_bot_id) when is_binary(external_bot_id) do
    case Bots.get_instance_by_external_id(external_bot_id) do
      %BotInstance{handler_key: @handler_key, status: "active"} = bot ->
        {:ok, bot}

      %BotInstance{handler_key: @handler_key} ->
        {:error, :bot_disabled}

      %BotInstance{} ->
        {:error, :bot_not_found}

      nil ->
        {:error, :bot_not_found}
    end
  end

  defp fetch_default_review_bot do
    case Bots.get_active_by_handler_key(@handler_key) do
      %BotInstance{} = bot -> {:ok, bot}
      nil -> {:error, :bot_not_found}
    end
  end

  defp fetch_secret(key_id) do
    if not configured?() do
      {:error, :not_configured}
    else
      secret =
        Map.get(service_keys(), key_id) ||
          if(key_id == service_key_id(), do: service_secret(), else: nil)

      if is_binary(secret) and String.trim(secret) != "" do
        {:ok, secret}
      else
        {:error, :unknown_key_id}
      end
    end
  end

  defp configured? do
    has_single = is_binary(service_secret()) and String.trim(service_secret()) != ""

    has_map =
      is_map(service_keys()) and
        Enum.any?(service_keys(), fn {_k, v} -> is_binary(v) and String.trim(v) != "" end)

    has_single or has_map
  end

  defp require_present(value, reason) when is_binary(value) do
    if String.trim(value) != "", do: :ok, else: {:error, reason}
  end

  defp require_present(_, reason), do: {:error, reason}
end
