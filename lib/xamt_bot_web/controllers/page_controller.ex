defmodule XamtBotWeb.PageController do
  use XamtBotWeb, :controller

  def home(conn, _params) do
    json(conn, %{ok: true, service: "xamt-bot"})
  end
end
