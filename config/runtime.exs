import Config

# config/runtime.exs is executed for all environments, including
# during releases. It is executed after compilation and before the
# system starts, so it is typically used to load production configuration
# and secrets from environment variables or elsewhere. Do not define
# any compile-time configuration in here, as it won't be applied.
# The block below contains prod specific runtime configuration.

# ## Using releases
#
# If you use `mix release`, you need to explicitly enable the server
# by passing the PHX_SERVER=true when you start it:
#
#     PHX_SERVER=true bin/xamt_bot start
#
# Alternatively, you can use `mix phx.gen.release` to generate a `bin/server`
# script that automatically sets the env var above.

# Empty strings are truthy in Elixir; treat blank/invalid values as missing.
non_empty_env = fn key ->
  case System.get_env(key) do
    nil -> nil
    raw -> if String.trim(raw) == "", do: nil, else: String.trim(raw)
  end
end

parse_int_env = fn key, default ->
  case System.get_env(key) do
    nil ->
      default

    raw ->
      case Integer.parse(String.trim(raw)) do
        {n, ""} -> n
        _ -> default
      end
  end
end

if non_empty_env.("PHX_SERVER") do
  config :xamt_bot, XamtBotWeb.Endpoint, server: true
end

# Default port 4003 so local Xamt (:4000) and xamt-bot can run side by side.
# Keep test.exs port (4002) intact — that env manages its own Endpoint http config.
if config_env() != :test do
  config :xamt_bot, XamtBotWeb.Endpoint, http: [port: parse_int_env.("PORT", 4003)]
end

if xamt_base_url = non_empty_env.("XAMT_BASE_URL") do
  config :xamt_bot, XamtBot.Clients.XamtClient, base_url: xamt_base_url
end

if non_empty_env.("WEBHOOK_TIMESTAMP_TOLERANCE") do
  config :xamt_bot, XamtBot.Events.Signature,
    timestamp_tolerance_seconds: parse_int_env.("WEBHOOK_TIMESTAMP_TOLERANCE", 300)
end

if non_empty_env.("OBAN_QUEUE_CONCURRENCY") do
  config :xamt_bot, Oban, queues: [bot_events: parse_int_env.("OBAN_QUEUE_CONCURRENCY", 10)]
end

if ops_token = non_empty_env.("OPS_TOKEN") do
  config :xamt_bot, ops_token: ops_token
end

nomio_key_id = non_empty_env.("XAMT_SERVICE_KEY_ID")
nomio_secret = non_empty_env.("XAMT_SERVICE_SECRET")

# Optional multi-key map for zero-downtime rotation.
# Accepts JSON `{"nomio-v1":"sec1","nomio-v2":"sec2"}` or `key=value,key=value`.
nomio_keys =
  case non_empty_env.("XAMT_SERVICE_KEYS") do
    nil ->
      %{}

    raw ->
      case Jason.decode(raw) do
        {:ok, map} when is_map(map) ->
          Map.new(map, fn {k, v} -> {to_string(k), to_string(v)} end)

        _ ->
          raw
          |> String.split(",", trim: true)
          |> Enum.reduce(%{}, fn pair, acc ->
            case String.split(pair, "=", parts: 2) do
              [k, v] -> Map.put(acc, String.trim(k), String.trim(v))
              _ -> acc
            end
          end)
      end
  end

if nomio_key_id || nomio_secret || map_size(nomio_keys) > 0 do
  config :xamt_bot, XamtBot.Nomio,
    service_key_id: nomio_key_id || "nomio-v1",
    service_secret: nomio_secret,
    service_keys: nomio_keys
end

if config_env() == :prod do
  database_url =
    non_empty_env.("DATABASE_URL") ||
      raise """
      environment variable DATABASE_URL is missing.
      For example: ecto://USER:PASS@HOST/DATABASE
      """

  maybe_ipv6 = if System.get_env("ECTO_IPV6") in ~w(true 1), do: [:inet6], else: []

  config :xamt_bot, XamtBot.Repo,
    # ssl: true,
    url: database_url,
    pool_size: parse_int_env.("POOL_SIZE", 10),
    # For machines with several cores, consider starting multiple pools of `pool_size`
    # pool_count: 4,
    socket_options: maybe_ipv6

  # The secret key base is used to sign/encrypt cookies and other secrets.
  # A default value is used in config/dev.exs and config/test.exs but you
  # want to use a different value for prod and you most likely don't want
  # to check this value into version control, so we use an environment
  # variable instead.
  secret_key_base =
    non_empty_env.("SECRET_KEY_BASE") ||
      raise """
      environment variable SECRET_KEY_BASE is missing.
      You can generate one by calling: mix phx.gen.secret
      """

  host = non_empty_env.("PHX_HOST") || "example.com"

  config :xamt_bot, :dns_cluster_query, non_empty_env.("DNS_CLUSTER_QUERY")

  config :xamt_bot, XamtBotWeb.Endpoint,
    url: [host: host, port: 443, scheme: "https"],
    http: [
      # Enable IPv6 and bind on all interfaces.
      # Set it to  {0, 0, 0, 0, 0, 0, 0, 1} for local network only access.
      # See the documentation on https://hexdocs.pm/bandit/Bandit.html#t:options/0
      # for details about using IPv6 vs IPv4 and loopback vs public addresses.
      ip: {0, 0, 0, 0, 0, 0, 0, 0},
      port: parse_int_env.("PORT", 4003)
    ],
    secret_key_base: secret_key_base

  # ## SSL Support
  #
  # To get SSL working, you will need to add the `https` key
  # to your endpoint configuration:
  #
  #     config :xamt_bot, XamtBotWeb.Endpoint,
  #       https: [
  #         ...,
  #         port: 443,
  #         cipher_suite: :strong,
  #         keyfile: System.get_env("SOME_APP_SSL_KEY_PATH"),
  #         certfile: System.get_env("SOME_APP_SSL_CERT_PATH")
  #       ]
  #
  # The `cipher_suite` is set to `:strong` to support only the
  # latest and more secure SSL ciphers. This means old browsers
  # and clients may not be supported. You can set it to
  # `:compatible` for wider support.
  #
  # `:keyfile` and `:certfile` expect an absolute path to the key
  # and cert in disk or a relative path inside priv, for example
  # "priv/ssl/server.key". For all supported SSL configuration
  # options, see https://hexdocs.pm/plug/Plug.SSL.html#configure/1
  #
  # We also recommend setting `force_ssl` in your config/prod.exs,
  # ensuring no data is ever sent via http, always redirecting to https:
  #
  #     config :xamt_bot, XamtBotWeb.Endpoint,
  #       force_ssl: [hsts: true]
  #
  # Check `Plug.SSL` for all available options in `force_ssl`.
end
