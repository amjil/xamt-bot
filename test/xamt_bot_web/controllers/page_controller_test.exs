defmodule XamtBotWeb.PageControllerTest do
  use XamtBotWeb.ConnCase

  test "GET /", %{conn: conn} do
    conn = get(conn, ~p"/")
    assert %{"ok" => true, "service" => "xamt-bot"} = json_response(conn, 200)
  end
end
