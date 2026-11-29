"""Round-trip workflow packs, publication controls, debug streaming, and history."""

import base64
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import urllib.error
import urllib.request

exe = str(Path(sys.argv[1]).resolve())


def cli(path, *args, data=None, ok=True):
    result = subprocess.run([exe, "--config", str(path), *args], input=data, capture_output=True,
                            text=True, encoding="utf-8", timeout=25)
    assert (result.returncode == 0) == ok, (args, result.returncode, result.stdout, result.stderr)
    return result.stdout


def dashboard(path, checks):
    process = subprocess.Popen([exe, "--config", str(path), "ui", "--no-open"],
                               stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, encoding="utf-8")
    try:
        url = process.stdout.readline().strip()
        origin, key = url.split("/#key=")

        def request(route, data=None, status=200):
            body = json.dumps(data).encode() if data is not None else None
            req = urllib.request.Request(origin + "/api/" + route, data=body, headers={
                "X-Local-MCP-Key": key, "Content-Type": "application/json",
            })
            try:
                with urllib.request.urlopen(req, timeout=15) as response:
                    assert response.status == status
                    text = response.read().decode()
                    if response.headers.get("Content-Type", "").startswith("application/x-ndjson"):
                        return [json.loads(line) for line in text.splitlines()]
                    return json.loads(text)
            except urllib.error.HTTPError as err:
                assert err.code == status, (route, err.code, err.read())
                return None
        checks(request)
    finally:
        process.terminate()
        process.communicate(timeout=10)


with tempfile.TemporaryDirectory(prefix="mcp-pack-") as tmp:
    base = Path(tmp)
    source = base / "source" / "catalog.json"
    target = base / "target" / "local-mcp-workspace.json"
    pack = json.loads(cli(source, "pack", "sample"))
    input_data = pack["catalog"]["flows"][0]["example"]

    def checks(request):
        before = request("catalog")
        data = {"pack": pack, "revision": before["revision"]}
        plan = request("packs/preview", data)
        assert plan["flow"] == "order_reconcile_demo" and len(plan["tools"]) == 3
        assert all(not item.get("problem") for item in plan["tools"])
        assert not source.exists(), "preview mutated catalog"
        imported = request("packs/import", data)
        assert imported["flow"] == "order_reconcile_demo"
        request("packs/import", data, 409)
        request("packs/import", {**data, "revision": imported["revision"]})
        args = {"config": imported["config"], "name": imported["flow"], "arguments": input_data, "debug": True}
        events = request("run", args)
        assert [(event["step"]["id"], event["step"]["status"]) for event in events[:-1]] == [
            ("parse_statement", "success"), ("read_ledger", "success"), ("build_report", "success"),
        ]
        rows = json.loads(events[-1]["result"]["stdout"])["differences"]
        assert [r["status"] for r in rows] == ["amount_mismatch", "missing"]
        assert "/order_id" not in events[1]["step"]["input"]  # includes resolved item values
        assert json.loads(events[1]["step"]["input"])["items"] == ["1001", "1002", "1003"]
        history = request("history")
        assert history[0]["source"] == "workbench"
        assert not any(field in history[0] for field in ("arguments", "output", "trace", "errorOutput"))
        args["config"]["flows"][0]["saveDetails"] = True
        request("run", args)
        assert len(request("history")[0]["trace"]) == 3
        args["arguments"] = {"statement": "not a CSV"}
        events = request("run", args)
        assert events[0]["step"]["status"] == "failed"
        assert events[-1]["result"]["failedStep"] == "parse_statement"

    dashboard(source, checks)
    exported = json.loads(cli(source, "pack", "export", "order_reconcile_demo"))
    assert exported == pack
    cli(target, "pack", "import", "-", data=json.dumps(exported))
    result = json.loads(cli(target, "run", "order_reconcile_demo", "--input", "-", data=json.dumps(input_data)))
    assert json.loads(result["stdout"])["matched"] == 1
    assert len(json.loads(cli(target, "dependencies"))) == 3

    messages = [
        {"jsonrpc":"2.0","id":1,"method":"initialize","params":{
            "protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"pack-smoke","version":"1"}}},
        {"jsonrpc":"2.0","method":"notifications/initialized"},
        {"jsonrpc":"2.0","id":2,"method":"tools/list"},
        {"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"reconcile_fixture_lookup","arguments":{"order_id":"1001"}}},
        {"jsonrpc":"2.0","id":4,"method":"prompts/list"},
    ]
    output = cli(target, "serve", data="".join(json.dumps(m) + "\n" for m in messages))
    reply = {item["id"]:item for item in map(json.loads, output.splitlines())}
    assert [item["name"] for item in reply[2]["result"]["tools"]] == ["order_reconcile_demo"]
    assert reply[3]["error"]["code"] == -32602
    assert reply[4]["result"]["prompts"][0]["name"] == "order_reconcile_demo"

    # A script and its adjacent data survive export, import and a directory move.
    script = source.parent / "对账 测试.py"
    script.write_text("from pathlib import Path\nprint(Path('fixture.txt').read_text())", encoding="utf-8")
    fixture = source.parent / "fixture.txt"
    fixture.write_text("pack fixture", encoding="utf-8")
    runtime = "python.exe" if os.name == "nt" else "python3"
    cli(source, "add", "pack_script", "--kind", "python", "--runtime", runtime, "--description", "Fixture script", "--title", "中文脚本", "--save-details", "--", str(script))
    flow = source.parent / "flow.json"
    flow.write_text(json.dumps({"name":"file_flow","description":"Portable files","steps":[{"id":"read","tool":"pack_script"}]}), encoding="utf-8")
    cli(source, "flow", "add", str(flow))
    file_pack = cli(source, "pack", "export", "file_flow", str(fixture))
    assert len(json.loads(file_pack)["files"]) == 2
    packed_tool = json.loads(file_pack)["catalog"]["tools"][0]
    assert packed_tool["title"] == "中文脚本" and "saveDetails" not in packed_tool
    cli(target, "pack", "import", "-", data=file_pack)
    copied = base / "copied"
    cli(target, "workspace", "create", str(copied))
    moved = target.parent.rename(base / "moved") / target.name
    assert json.loads(cli(moved, "run", "file_flow"))["stdout"].strip() == "pack fixture"
    assert json.loads(cli(copied / target.name, "run", "file_flow"))["stdout"].strip() == "pack fixture"
    assert not any(item.get("problem") for item in json.loads(cli(moved, "dependencies")))

    broken = json.loads(file_pack)
    broken["files"]["../outside.txt"] = base64.b64encode(b"bad").decode()
    cli(moved, "pack", "import", "-", data=json.dumps(broken), ok=False)
    assert not (base / "outside.txt").exists()

print("Offline reconciliation, pack round-trip, assets and relocation, debug events, local publication, and history privacy passed.")
