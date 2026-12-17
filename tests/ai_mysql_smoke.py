"""Drive the same MCP tool lifecycle an AI client uses, against CI MySQL."""
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import urllib.error
import urllib.parse
import urllib.request


exe = str(Path(sys.argv[1]).resolve())
port = int(sys.argv[2])
meta = {"io.modelcontextprotocol/protocolVersion": "2026-07-28"}
config = {
    "version": 1,
    "mysql": [{
        "name": "orders", "host": "127.0.0.1", "port": port, "tlsMode": "disabled",
        "database": "orders_test", "user": "ai_fixture_reader",
        "passwordEnv": "MCP_KIT_MYSQL_TEST_PASSWORD",
        "aiReadOnly": True,
    }],
    "tools": [],
    "flows": [],
}

with tempfile.TemporaryDirectory() as tmp:
    path = Path(tmp) / "config.json"
    path.write_text(json.dumps(config), encoding="utf-8")
    common = [exe, "--config", str(path)]
    process = subprocess.Popen(common + ["serve"], text=True, encoding="utf-8",
                               stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    ui = subprocess.Popen(common + ["ui", "--no-open"], text=True, encoding="utf-8",
                          stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    try:
        link = urllib.parse.urlparse(ui.stdout.readline().strip())
        key, = urllib.parse.parse_qs(link.fragment)["key"]
        origin = f"{link.scheme}://{link.netloc}"

        def api(route, data=None, method=None):
            req = urllib.request.Request(origin + "/api/" + route,
                                         data=json.dumps(data).encode() if data is not None else None,
                                         headers={"X-Local-MCP-Key": key, "Content-Type": "application/json"},
                                         method=method)
            with urllib.request.urlopen(req, timeout=20) as result:
                return json.load(result)

        counter = 0

        def rpc(method, **params):
            global counter
            counter += 1
            request = {"jsonrpc": "2.0", "id": counter, "method": method, "params": {"_meta": meta, **params}}
            process.stdin.write(json.dumps(request) + "\n")
            process.stdin.flush()
            reply = json.loads(process.stdout.readline())
            assert reply["id"] == counter and "error" not in reply, reply
            return reply["result"]

        def call(tool_name, /, fail=False, **args):
            reply = rpc("tools/call", name=tool_name, arguments=args)
            assert reply["isError"] == fail, reply
            assert "first" not in json.loads(reply["content"][0]["text"]), reply
            return json.loads(reply["content"][0]["text"])

        def names():
            return {tool["name"] for tool in rpc("tools/list")["tools"]}

        api("mcp-log", {"mode": "payloads"}, "PUT")
        assert "query_readonly" in names()
        assert call("describe_database")["connections"] == [{"name": "orders", "database": "orders_test"}]
        structure = call("describe_database", connection="orders")
        assert {col["table"] for col in structure["columns"]} == {"orders", "internal_notes"}, structure
        assert {"id", "total_cents"} <= {col["name"] for col in structure["columns"]}, structure
        assert call("query_readonly", connection="orders", sql="SELECT id FROM orders WHERE id = ?", parameters=[2]) == {
            "rows": [{"id": 2}], "row_count": 1,
        }
        assert call("query_readonly", connection="orders", sql="SELECT id FROM internal_notes")["rows"] == [{"id": 1}]
        call("query_readonly", fail=True, connection="orders", sql="SELECT id FROM unrelated.hidden")
        call("query_readonly", fail=True, connection="orders", sql="SELECT id FROM orders WHERE id IN (SELECT id FROM unrelated.hidden)")
        call("query_readonly", fail=True, connection="orders", sql="UPDATE orders SET total_cents = 0")
        call("query_readonly", fail=True, connection="orders",
             sql="WITH ids AS (SELECT 1 AS id) UPDATE orders SET total_cents = 0 WHERE id IN (SELECT id FROM ids)")
        call("query_readonly", fail=True, connection="orders", sql="SELECT 1; SELECT 2")
        assert call("query_readonly", connection="orders", sql="SELECT @@SESSION.max_execution_time AS deadline")["rows"] == [{"deadline": 0}]
        result = call("query_readonly", connection="orders",
                      sql="WITH RECURSIVE n AS (SELECT 1 AS id UNION ALL SELECT id + 1 FROM n WHERE id < 201) "
                          "SELECT id, REPEAT('x', 400) AS payload FROM n")
        assert result["row_count"] == 201
        assert len(json.dumps(result).encode()) > 65536
        bad = api("catalog")
        bad["config"]["mysql"][0]["user"] = "fixture_reader"
        api("catalog", {"config": bad["config"], "revision": bad["revision"]}, "PUT")
        denied = call("query_readonly", fail=True, connection="orders", sql="SELECT id FROM orders")
        assert "专用 MySQL 账号" in denied["error"], denied
        fixed = api("catalog")
        fixed["config"]["mysql"][0]["user"] = "ai_fixture_reader"
        api("catalog", {"config": fixed["config"], "revision": fixed["revision"]}, "PUT")


        tool = {"name": "find_order", "connection": "orders", "description": "Find orders",
                "sql": "SELECT total_cents FROM orders WHERE id = ?",
                "inputs": {"id": {"type": "integer"}}, "bind": ["id"]}
        draft = call("save_query_tool", tool=tool)
        assert tool["name"] not in names()
        assert call("list_query_tools", name=tool["name"])["draft_revision"] == draft["revision"]
        tested = call("test_query_tool", name=tool["name"], revision=draft["revision"], arguments={"id": 1})
        assert tested["result"]["rows"] == [{"total_cents": 1299}], tested
        assert tested["columns"][0]["name"] == "total_cents"
        before = call("publish_query_tool", name=tool["name"], revision=tested["revision"])
        assert tool["name"] in names()
        assert call(tool["name"], id=2)["rows"] == [{"total_cents": 999}]
        call("save_query_tool", fail=True, tool=tool, tool_revision="obsolete")
        tool["sql"] = "SELECT total_cents FROM orders WHERE id <= ? ORDER BY id"
        draft = call("save_query_tool", tool=tool, tool_revision=before["revision"])
        tested = call("test_query_tool", name=tool["name"], revision=draft["revision"], arguments={"id": 2})
        assert tested["result"]["row_count"] == 2
        new = call("publish_query_tool", name=tool["name"], revision=tested["revision"])
        assert call(tool["name"], id=2)["row_count"] == 2

        tool["sql"] = "SELECT total_cents AS amount FROM orders WHERE id = ?"
        draft = call("save_query_tool", tool=tool, tool_revision=new["revision"])
        tested = call("test_query_tool", name=tool["name"], revision=draft["revision"], arguments={"id": 2})
        call("publish_query_tool", fail=True, name=tool["name"], revision=tested["revision"])
        version = api("ai-queries")["versions"][0]
        api("ai-query-drafts/rollback", {"name": tool["name"], "revision": new["revision"], "version": version["id"]})
        assert call(tool["name"], id=2)["rows"] == [{"total_cents": 999}]

        for entry in api("mcp-log")["entries"]:
            if entry.get("target") in {"query_readonly", "test_query_tool", tool["name"]}:
                assert "request" not in entry and "response" not in entry, entry
        assert any(entry.get("rowCount") == 2 for entry in api("mcp-log")["entries"])

        snapshot = api("catalog")
        del snapshot["config"]["mysql"][0]["aiReadOnly"]
        api("catalog", {"config": snapshot["config"], "revision": snapshot["revision"]}, "PUT")
        assert not {"query_readonly", tool["name"]} & names()
        sql_logs = api("sql-log")["entries"]
        assert any(item["rowCount"] == 201 for item in sql_logs if "rowCount" in item), sql_logs
        assert any("WHERE id = ?" in item["sql"] and item["connection"] == "orders" for item in sql_logs)
        assert any(item.get("error") for item in sql_logs)
        assert api("log-retention") == {"days": 30}
        assert api("log-retention", {"days": 7}, "PUT") == {"days": 7}
        assert api("logs/delete", {"kind": "sql", "days": 1}) == {"ok": True}
        assert api("sql-log")["entries"]
        assert api("logs/delete", {"kind": "all", "all": True}) == {"ok": True}
        assert api("sql-log")["entries"] == []
        assert api("mcp-log")["entries"] == []

    finally:
        process.stdin.close()
        process.wait(timeout=10)
        assert process.returncode == 0, process.stderr.read()
        ui.terminate()
        ui.wait(timeout=10)

print("Lean AI MySQL discovery, database grants, unlimited results, automatic publication, rollback and rotating logs passed.")
