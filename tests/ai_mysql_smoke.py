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
        call("describe_database", fail=True, connection="orders", list_databases=True)
        call("describe_database", fail=True, connection="orders", database="unrelated")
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
        def set_scope(user, cross_database):
            snapshot = api("catalog")
            connection = snapshot["config"]["mysql"][0]
            connection.update(user=user, aiCrossDatabase=cross_database)
            api("catalog", {"config": snapshot["config"], "revision": snapshot["revision"]}, "PUT")
            return connection

        connection = set_scope("fixture_reader", True)
        api("mysql/ping", {"connection": connection}, "POST")
        assert call("describe_database")["connections"] == [
            {"name": "orders", "database": "orders_test", "cross_database": True},
        ]
        databases = call("describe_database", connection="orders", list_databases=True)["databases"]
        assert {"orders_test", "unrelated"} <= set(databases), databases
        assert "mysql" in databases, databases
        call("describe_database", fail=True, list_databases=True)
        call("describe_database", fail=True, connection="orders", database="unrelated", list_databases=True)
        structure = call("describe_database", connection="orders", database="unrelated", table="hidden")
        assert structure["database"] == "unrelated", structure
        assert [col["name"] for col in structure["columns"]] == ["id"], structure
        join = "SELECT o.total_cents FROM orders o JOIN unrelated.hidden h ON h.id = o.id WHERE o.id = ?"
        assert call("query_readonly", connection="orders", sql=join, parameters=[1])["rows"] == [{"total_cents": 1299}]
        call("query_readonly", fail=True, connection="orders", sql="SELECT User FROM mysql.user")
        cross_tool = {"name": "find_cross_order", "connection": "orders", "description": "Cross-database lookup",
                      "sql": join, "inputs": {"id": {"type": "integer"}}, "bind": ["id"]}
        cross_draft = call("save_query_tool", tool=cross_tool)
        cross_test = call("test_query_tool", name=cross_tool["name"], revision=cross_draft["revision"], arguments={"id": 1})
        call("publish_query_tool", name=cross_tool["name"], revision=cross_test["revision"])
        assert call(cross_tool["name"], id=1)["rows"] == [{"total_cents": 1299}]

        role_connection = set_scope("fixture_role_reader", True)
        api("mysql/ping", {"connection": role_connection}, "POST")
        role_databases = call("describe_database", connection="orders", list_databases=True)["databases"]
        assert {"orders_test", "unrelated"} <= set(role_databases), role_databases
        assert "mysql" not in role_databases, role_databases
        role_structure = call("describe_database", connection="orders", database="unrelated", table="hidden")
        assert [col["name"] for col in role_structure["columns"]] == ["id"], role_structure
        assert call(cross_tool["name"], id=1)["rows"] == [{"total_cents": 1299}]

        set_scope("fixture_role_writer", True)
        assert call(cross_tool["name"], id=1)["rows"] == [{"total_cents": 1299}]

        set_scope("global_fixture_reader", True)
        assert "mysql" in call("describe_database", connection="orders", list_databases=True)["databases"]
        assert call("query_readonly", connection="orders",
                    sql="SELECT User FROM mysql.user WHERE User = ?", parameters=["global_fixture_reader"])["rows"] == [
            {"User": "global_fixture_reader"},
        ]
        broad_connection = set_scope("fixture_writer", True)
        api("mysql/ping", {"connection": broad_connection}, "POST")
        visible = call("describe_database", connection="orders", list_databases=True)["databases"]
        assert {"orders_test", "unrelated"} <= set(visible), visible
        columns = call("describe_database", connection="orders", database="unrelated", table="hidden")["columns"]
        assert [col["name"] for col in columns] == ["id"], columns
        assert call("query_readonly", connection="orders",
                    sql="SELECT id FROM unrelated.hidden")["rows"] == [{"id": 1}]
        assert call(cross_tool["name"], id=1)["rows"] == [{"total_cents": 1299}]
        call("query_readonly", fail=True, connection="orders", sql="UPDATE orders SET total_cents = 0")
        denied_update = call("query_readonly", fail=True, connection="orders",
                             sql="WITH ids AS (SELECT 1 AS id) UPDATE orders SET total_cents = 0 WHERE id IN (SELECT id FROM ids)")
        assert "read only" in denied_update["error"].lower(), denied_update
        denied_export = call("query_readonly", fail=True, connection="orders",
                             sql="SELECT id FROM orders INTO OUTFILE '/var/lib/mysql-files/local-mcp-fixture.txt'")
        assert "SELECT INTO" in denied_export["error"], denied_export
        denied_file = call("query_readonly", fail=True, connection="orders",
                           sql="SELECT LOAD_FILE('/var/lib/mysql-files/local-mcp-fixture.txt')")
        assert "LOAD_FILE" in denied_file["error"], denied_file
        assert call(cross_tool["name"], id=1)["rows"] == [{"total_cents": 1299}]
        set_scope("ai_fixture_reader", False)
        call(cross_tool["name"], fail=True, id=1)

        param_count = 129
        long_sql = "SELECT " + " " * (70 * 1024) + "total_cents FROM orders WHERE id IN (" + ",".join(["?"] * param_count) + ")"
        assert call("query_readonly", connection="orders", sql=long_sql, parameters=[1] * param_count)["rows"] == [{"total_cents": 1299}]
        long_tool = {"name": "find_order_large", "connection": "orders", "description": "Large query and binding count",
                     "sql": long_sql, "inputs": {"id": {"type": "integer"}}, "bind": ["id"] * param_count}
        large_draft = call("save_query_tool", tool=long_tool)
        large_test = call("test_query_tool", name=long_tool["name"], revision=large_draft["revision"], arguments={"id": 1})
        call("publish_query_tool", name=long_tool["name"], revision=large_test["revision"])
        assert call(long_tool["name"], id=2)["rows"] == [{"total_cents": 999}]

        limited = api("catalog")
        limited["config"]["mysql"][0]["aiQueryLimits"] = {
            "timeoutSeconds": 1, "maxRows": 1, "maxResultBytes": 1024, "maxSQLBytes": 128, "maxParameters": 2,
        }
        api("catalog", {"config": limited["config"], "revision": limited["revision"]}, "PUT")
        assert "128 字节" in call("query_readonly", fail=True, connection="orders", sql=long_sql, parameters=[1] * param_count)["error"]
        assert "128 字节" in call(long_tool["name"], fail=True, id=1)["error"]
        too_many = call("query_readonly", fail=True, connection="orders",
                        sql="SELECT id FROM orders WHERE id IN (?,?,?)", parameters=[1, 2, 3])
        assert "2 个上限" in too_many["error"], too_many
        masked_tool = dict(long_tool, name="limited_draft", sql="SELECT id FROM orders WHERE id IN (?,?,?)", bind=["id"] * 3)
        assert "2 个上限" in call("save_query_tool", fail=True, tool=masked_tool)["error"]
        assert "1 rows" in call("query_readonly", fail=True, connection="orders", sql="SELECT id FROM orders")["error"]
        assert "1024 bytes" in call("query_readonly", fail=True, connection="orders", sql="SELECT REPEAT('x',4096) AS payload")["error"]
        timeout = call("query_readonly", fail=True, connection="orders", sql="SELECT SLEEP(3)")
        assert "deadline" in timeout["error"].lower(), timeout

        unlimited = api("catalog")
        unlimited["config"]["mysql"][0]["aiQueryLimits"] = {
            "timeoutSeconds": 0, "maxRows": 0, "maxResultBytes": 0, "maxSQLBytes": 0, "maxParameters": 0,
        }
        api("catalog", {"config": unlimited["config"], "revision": unlimited["revision"]}, "PUT")
        assert call(long_tool["name"], id=1)["rows"] == [{"total_cents": 1299}]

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
        assert not {"query_readonly", tool["name"], long_tool["name"]} & names()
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

print("AI MySQL grants, cross-database queries, configurable limits, publication, rollback and rotating logs passed.")
