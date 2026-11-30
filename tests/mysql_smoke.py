"""Smoke test against the disposable MySQL database from the CI job."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

exe = str(Path(sys.argv[1]).resolve())
port = int(sys.argv[2])
config = {
    "version": 1,
    "mysql": [{
        "name": "orders_test", "host": "127.0.0.1", "port": port,
        "database": "orders_test", "user": "fixture_reader",
        "passwordEnv": "MCP_KIT_MYSQL_TEST_PASSWORD", "localNoTls": True,
    }],
    "tools": [{
        "name": "read_order", "kind": "mysql", "description": "Read a test order",
        "connection": "orders_test", "inputs": {"order_id": {"type": "integer"}},
        "sql": "SELECT total_cents, CAST(total_cents / 100 AS DECIMAL(8,2)) AS amount, '中文' AS label FROM orders WHERE id = ?",
        "bind": ["order_id"],
    }, *[{
        "name": name, "kind": "cli", "description": "Build a result for " + name,
        "target": exe, "args": ["demo", "normalize"], "stdin": name,
    } for name in ("over_threshold", "within_threshold")]],
    "flows": [{
        "name": "check_order", "description": "Compare the database amount to a threshold",
        "inputs": {"order_id": {"type": "integer"}},
        "steps": [
            {"id": "read", "tool": "read_order", "with": {"order_id": {"input": "order_id"}}},
            {"id": "compare", "condition": {"type": "number", "op": "gt", "left": {
                "step": "read", "output": "json", "pointer": "/first/amount",
            }, "right": 10.00}},
            {"id": "large", "tool": "over_threshold", "when": {"step": "compare", "pass": True}},
            {"id": "small", "tool": "within_threshold", "when": {"step": "compare", "pass": False}},
        ],
    }],
}
config["tools"].extend([
    {"name": "optional_order", "kind": "mysql", "connection": "orders_test", "description": "Optional order filter",
     "sql": "SELECT id FROM orders WHERE (? IS NULL OR id = ?) ORDER BY id LIMIT ?",
     "inputs": {"id": {"type": "integer", "optional": True}, "count": {"type": "integer", "optional": True, "default": 2}},
     "bind": ["id", "id", "count"]},
    {"name": "large_result", "kind": "mysql", "connection": "orders_test", "description": "Large query result",
     "sql": "WITH RECURSIVE n AS (SELECT 1 AS id UNION ALL SELECT id + 1 FROM n WHERE id < 201) "
            "SELECT id, REPEAT('x', 400) AS payload FROM n ORDER BY id"},
])

with tempfile.TemporaryDirectory() as tmp:
    path = Path(tmp) / "config.json"
    path.write_text(json.dumps(config), encoding="utf-8")

    def run(name, order_id=None, success=True, env=None, args=None):
        if args is None:
            args = {"order_id": order_id} if order_id is not None else {}
        result = subprocess.run(
            [exe, "--config", str(path), "run", name, "--input", "-"],
            input=json.dumps(args), capture_output=True, text=True, encoding="utf-8", timeout=20, env=env,
        )
        assert (result.returncode == 0) == success, (result.stdout, result.stderr)
        return json.loads(result.stdout)

    found = json.loads(run("read_order", 1)["stdout"])
    assert found == {"rows": [{"amount": 12.99, "total_cents": 1299, "label": "中文"}], "row_count": 1, "first": {"amount": 12.99, "total_cents": 1299, "label": "中文"}}, found
    # Changing the connection to the new TLS option keeps the same query path.
    connection = config["mysql"][0]
    del connection["localNoTls"]
    connection["tlsMode"] = "disabled"
    path.write_text(json.dumps(config), encoding="utf-8")
    assert json.loads(run("read_order", 1)["stdout"]) == found
    private_host = os.environ.get("MCP_KIT_MYSQL_TEST_PRIVATE_HOST")
    if private_host:
        connection.update(host=private_host, port=3306)
        path.write_text(json.dumps(config), encoding="utf-8")
        assert json.loads(run("read_order", 1)["stdout"]) == found
        connection.update(host="127.0.0.1", port=port)
        path.write_text(json.dumps(config), encoding="utf-8")
    assert json.loads(run("read_order", 999)["stdout"]) == {"rows": [], "row_count": 0, "first": None}
    assert json.loads(run("optional_order")["stdout"])["rows"] == [{"id": 1}, {"id": 2}]
    assert json.loads(run("optional_order", args={"id": 2})["stdout"])["rows"] == [{"id": 2}]
    assert json.loads(run("optional_order", args={"count": 0})["stdout"])["rows"] == []
    query = next(tool for tool in config["tools"] if tool["name"] == "large_result")
    assert "65536 bytes" in run("large_result", success=False)["error"]
    query.update(maxRows=200, maxResultBytes=0)
    path.write_text(json.dumps(config), encoding="utf-8")
    assert "200 rows" in run("large_result", success=False)["error"]
    query.update(maxRows=0)
    path.write_text(json.dumps(config), encoding="utf-8")
    large = run("large_result")["stdout"]
    assert len(large.encode("utf-8")) > 65536 and json.loads(large)["row_count"] == 201
    query.update(maxRows=201, maxResultBytes=len(large.encode("utf-8")))
    path.write_text(json.dumps(config), encoding="utf-8")
    assert run("large_result")["stdout"] == large
    high = run("check_order", 1)
    low = run("check_order", 2)
    assert json.loads(high["stdout"]) == {"normalized": "over_threshold"} and high["skippedSteps"] == ["small"], high
    assert json.loads(low["stdout"]) == {"normalized": "within_threshold"} and low["skippedSteps"] == ["large"], low
    config["flows"].append({
        "name": "return_order", "description": "Return the final MySQL query",
        "steps": [{"id": "read", "tool": "read_order", "with": {"order_id": 1}}],
    })
    config["flows"].append({
        "name": "format_order", "description": "Combine two MySQL results",
        "steps": [
            {"id": "read", "tool": "read_order", "with": {"order_id": 1}},
            {"id": "related", "tool": "optional_order", "with": {
                "id": {"step": "read", "output": "json", "pointer": "/first/total_cents"},
            }},
        ],
        "output": [
            {"name": "订单", "from": {"step": "read", "output": "json", "pointer": "/first"}},
            {"name": "related", "from": {"step": "related", "output": "json", "pointer": "/rows"}},
            {"name": "metadata", "value": {"verified": False, "items": [None, 1]}},
        ],
    })
    formatted = {"订单": found["first"], "related": [], "metadata": {"verified": False, "items": [None, 1]}}
    path.write_text(json.dumps(config), encoding="utf-8")
    local = run("format_order")
    assert local["completedSteps"] == ["read", "related"] and json.loads(local["stdout"]) == formatted
    # A published visual workflow is one MCP tool. A local-only query can
    # still be used as an internal step and stays out of the tool list.
    config["tools"][0]["localOnly"] = True
    path.write_text(json.dumps(config), encoding="utf-8")
    process = subprocess.Popen([exe, "--config", str(path), "serve"], text=True, encoding="utf-8",
                               stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    try:
        def mcp(id, method, params):
            request = {"jsonrpc": "2.0", "id": id, "method": method, "params": params}
            process.stdin.write(json.dumps(request) + "\n")
            process.stdin.flush()
            response = json.loads(process.stdout.readline())
            assert response["id"] == id and "error" not in response, response
            return response["result"]

        meta = {"io.modelcontextprotocol/protocolVersion": "2026-07-28"}
        definitions = {item["name"]: item for item in mcp(1, "tools/list", {"_meta": meta})["tools"]}
        assert "read_order" not in definitions and "check_order" in definitions
        assert definitions["check_order"]["inputSchema"]["required"] == ["order_id"]
        response = mcp(2, "tools/call", {"_meta": meta, "name": "check_order", "arguments": {"order_id": 1}})
        assert not response["isError"], response
        assert json.loads(response["structuredContent"]["stdout"]) == {"normalized": "over_threshold"}, response
        expected = {"rows": found["rows"], "row_count": found["row_count"]}

        def query_result(request_id, params, expected):
            response = mcp(request_id, "tools/call", params)
            assert response["isError"] is False and "structuredContent" not in response, response
            content, = response["content"]
            assert content["type"] == "text" and json.loads(content["text"]) == expected, content

        query_result(3, {"_meta": meta, "name": "return_order"}, expected)
        query_result("formatted", {"_meta": meta, "name": "format_order"}, formatted)
        config["tools"][0]["localOnly"] = False
        path.write_text(json.dumps(config), encoding="utf-8")
        query_result(4, {"_meta": meta, "name": "read_order", "arguments": {"order_id": 1}}, expected)
        query_result(5, {"_meta": meta, "name": "read_order", "arguments": {"order_id": 999}}, {"rows": [], "row_count": 0})
        legacy = mcp(6, "initialize", {"protocolVersion": "2025-11-25", "capabilities": {}, "clientInfo": {"name": "smoke", "version": "1"}})
        assert legacy["protocolVersion"] == "2025-11-25"
        process.stdin.write('{"jsonrpc":"2.0","method":"notifications/initialized"}\n')
        process.stdin.flush()
        query_result(7, {"name": "read_order", "arguments": {"order_id": 1}}, expected)
    finally:
        process.stdin.close()
        process.wait(timeout=10)
        result_error = process.stderr.read()
        process.stdout.close()
        process.stderr.close()
        assert process.returncode == 0, result_error
    config["tools"][0].pop("localOnly")
    path.write_text(json.dumps(config), encoding="utf-8")
    assert "expected integer" in run("read_order", "abc", success=False)["error"]
    env = dict(os.environ)
    env.pop("MCP_KIT_MYSQL_TEST_PASSWORD", None)
    assert "missing password environment variable" in run("read_order", 1, success=False, env=env)["error"]
    package = subprocess.check_output([exe, "pack", "sample", "mysql"], text=True, encoding="utf-8")
    assert "passwordEnv" not in package
    subprocess.run([exe, "--config", str(path), "pack", "import", "-", "orders=orders_test"],
                   input=package, stdout=subprocess.PIPE, check=True, text=True, encoding="utf-8")
    sample = subprocess.check_output([exe, "--config", str(path), "run", "order_reconcile_mysql", "--input", "-"],
                                     input=json.dumps({"statement": "order_id,amount_cents\n1,1299\n2,1099\n999,400\n"}),
                                     text=True, encoding="utf-8", timeout=20)
    report = json.loads(json.loads(sample)["stdout"])
    assert report["matched"] == 1
    assert [item["status"] for item in report["differences"]] == ["amount_mismatch", "missing"]
    config["tools"][0]["sql"] = "WITH ids AS (SELECT 1 AS id) UPDATE orders SET total_cents = 1 WHERE id = (SELECT id FROM ids)"
    config["tools"][0].pop("inputs")
    config["tools"][0].pop("bind")
    config["flows"] = []
    path.write_text(json.dumps(config), encoding="utf-8")
    result = subprocess.run([exe, "--config", str(path), "run", "read_order"], capture_output=True, text=True, timeout=20)
    assert result.returncode != 0 and json.loads(result.stdout)["error"]

print("Real MySQL: prepared queries, optional bindings, configurable limits, compact MCP results, flow conditions, and read-only enforcement passed.")
