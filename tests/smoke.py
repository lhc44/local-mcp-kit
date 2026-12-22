"""Exercise the built executable, real Python and Java, and both MCP lifecycles."""

import json
import os
from pathlib import Path
import queue
import subprocess
import sys
import tempfile
import threading
import time

ROOT = Path(__file__).resolve().parents[1]
EXE = Path(sys.argv[1]).resolve()
JAR = Path(sys.argv[2]).resolve()
PHRASE = '中文 "a b" A&B C:\\temp\\end\\'
META = {
    "io.modelcontextprotocol/protocolVersion": "2026-07-28",
    "io.modelcontextprotocol/clientInfo": {"name": "smoke", "version": "1"},
    "io.modelcontextprotocol/clientCapabilities": {},
}


def run(*args, data=None, ok=True):
    result = subprocess.run(
        [str(EXE), "--config", str(CONFIG), *map(str, args)],
        input=data,
        encoding="utf-8",
        capture_output=True,
        timeout=25,
    )
    if (result.returncode == 0) != ok:
        raise AssertionError((args, result.returncode, result.stdout, result.stderr))
    return result.stdout


class Client:
    def __enter__(self):
        self.process = subprocess.Popen(
            [str(EXE), "--config", str(CONFIG), "serve"],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            encoding="utf-8",
        )
        self.replies = queue.Queue()
        self.notifications = queue.Queue()
        self.reader = threading.Thread(target=self.read, daemon=True)
        self.reader.start()
        return self

    def read(self):
        for line in self.process.stdout:
            message = json.loads(line)
            target = self.notifications if "method" in message and "id" not in message else self.replies
            target.put(message)

    def __exit__(self, *_):
        self.process.stdin.close()
        try:
            self.process.wait(timeout=10)
        except subprocess.TimeoutExpired:
            self.process.kill()
            self.process.wait()
            raise
        self.reader.join(timeout=5)
        diagnostic = self.process.stderr.read()
        self.process.stderr.close()
        self.process.stdout.close()
        assert self.process.returncode == 0, diagnostic

    def send(self, method, params=None, id=None):
        data = {"jsonrpc": "2.0", "method": method}
        if id is not None:
            data["id"] = id
        if params is not None:
            data["params"] = params
        self.process.stdin.write(json.dumps(data) + "\n")
        self.process.stdin.flush()

    def request(self, id, method, params=None):
        self.send(method, params, id)
        reply = self.replies.get(timeout=15)
        assert reply["id"] == id, reply
        return reply


with tempfile.TemporaryDirectory(prefix="Local MCP 测试 ") as tmp:
    base = Path(tmp)
    CONFIG = base / "配置 目录" / "catalog.json"
    run("init")

    if os.name == "nt":
        cli = os.path.join(os.environ["SystemRoot"], "System32", "where.exe")
        run("add", "local_cli", "--description", "Locate cmd.exe", "--", cli, "cmd.exe")
    else:
        run("add", "local_cli", "--description", "Print the release version", "--", EXE, "version")

    script = base / "带 空格.py"
    script.write_bytes((ROOT / "examples" / "normalize_text.py").read_bytes())
    run("add", "normalize_text", "--kind", "python", "--runtime", sys.executable,
        "--description", "Normalize text", "--param", "text:string:raw text",
        "--", script, "{{input.text}}")
    jar = base / "词数 工具.jar"
    jar.write_bytes(JAR.read_bytes())
    run("add", "word_count", "--kind", "jar", "--description", "Count words",
        "--param", "text:string", "--stdin", "{{input.text}}", "--", jar)
    flow = ROOT / "examples" / "text_pipeline.json"
    run("flow", "add", flow)
    run("check")
    assert len(run("list").splitlines()) == 4
    run("remove", "word_count", ok=False)

    probe = base / "probe.py"
    probe.write_text(
        "import sys,time\n"
        "mode = sys.argv[1]\n"
        "if mode == 'slow': time.sleep(10)\n"
        "if mode == 'bad': print('diagnostic', file=sys.stderr); sys.exit(7)\n"
        "if mode == 'big': print('x' * 100000)\n"
        "if mode == 'gbk': sys.stdout.buffer.write('中文'.encode('gbk'))\n"
        "if mode == 'stdin': print(sys.stdin.read(), end='')\n",
        encoding="utf-8",
    )
    for mode in ["bad", "big", "slow", "gbk", "stdin"]:
        flags = {"gbk": ["--encoding", "gbk"], "stdin": ["--param", "text:string", "--stdin", "{{input.text}}"]}.get(mode, [])
        run("add", mode, "--kind", "python", "--runtime", sys.executable,
            "--description", f"Probe {mode}", "--timeout", "2" if mode == "slow" else "30",
            *flags, "--", probe, mode)
    args = json.dumps({"text": PHRASE})
    direct = json.loads(run("run", "text_pipeline", "--input", "-", data=args))
    assert direct["completedSteps"] == ["normalize", "count"], direct
    assert json.loads(direct["stdout"]) == {"words": 5}, direct
    assert json.loads(run("run", "stdin", "--input", "-", data=args))["stdout"] == PHRASE
    assert json.loads(run("run", "gbk"))["stdout"] == "中文"
    assert json.loads(run("run", "bad", ok=False))["exitCode"] == 7
    assert json.loads(run("run", "big"))["truncated"]
    assert "deadline exceeded" in json.loads(run("run", "slow", ok=False))["error"]

    failing_flow = base / "failure.json"
    failing_flow.write_text(json.dumps({
        "name": "failure",
        "description": "Stop at a failing step",
        "steps": [{"id": "first", "tool": "bad"}, {"id": "second", "tool": "local_cli"}],
    }), encoding="utf-8")
    run("flow", "add", failing_flow)
    error = json.loads(run("run", "failure", ok=False))
    assert error["failedStep"] == "first" and error["exitCode"] == 7, error

    config = json.loads(run("client", "codebuddy"))
    assert Path(config["mcpServers"]["local_mcp_kit"]["command"]).resolve() == EXE
    assert run("client", "codex").startswith("[mcp_servers.local_mcp_kit]")

    catalog = json.loads(CONFIG.read_text(encoding="utf-8"))
    catalog["prompts"] = [{
        "name": "count_text", "description": "Count words", "template": "Count {{input.text}}",
        "inputs": {"text": "Prompt text"},
    }]
    catalog["resources"] = [{
        "name": "example", "description": "Sample Unicode notes",
        "mimeType": "text/plain", "text": "中文示例",
    }]
    catalog["flows"].append({
        "name": "batch_normalize", "description": "Normalize each text",
        "inputs": {"list": {"type": "string"}}, "resources": ["example"],
        "variables": {"queue": {"type": "string"}},
        "steps": [
            {"id": "array", "tool": "stdin", "with": {"text": {"input": "list"}}},
            {"id": "store", "assign": {"variable": "queue", "value": {"step": "array", "output": "stdout"}}},
            {"id": "each", "tool": "normalize_text", "position": {"x": 90, "y": 240},
             "loop": {"input": "text", "items": {"variable": "queue"}, "itemPointer": "/value"}},
        ],
    })
    catalog["prompts"].append({
        "name": "normalize_batch", "description": "Normalize a batch", "template": "Normalize these texts",
        "tool": "batch_normalize",
    })
    catalog["tools"].append({
        "name": "optional_values", "kind": "cli", "description": "Echo typed MCP inputs",
        "target": str(EXE), "args": ["demo", "normalize"],
        "stdin": "{{input.prefix}}|{{input.count}}|{{input.enabled}}|{{input.label}}",
        "inputs": {"prefix": {"type": "string"},
                   "count": {"type": "integer", "optional": True, "default": 25},
                   "enabled": {"type": "boolean", "optional": True, "default": False},
                   "label": {"type": "string", "optional": True}},
    })
    catalog["flows"].append({
        "name": "optional_flow", "description": "Pass optional inputs to a tool",
        "inputs": {"count": {"type": "integer", "optional": True, "default": 42},
                   "label": {"type": "string", "optional": True}},
        "steps": [{"id": "echo", "tool": "optional_values", "with": {"prefix": "流程",
                  "count": {"input": "count"}, "label": {"input": "label"}}}],
    })
    run("catalog", "apply", "-", data=json.dumps(catalog))
    assert json.loads(run("catalog", "export"))["flows"][-2:] == catalog["flows"][-2:]
    batch_args = {"list": json.dumps([{"value": "  中文  示例  "}, {"value": "two   words"}])}
    batch = json.loads(run("/batch_normalize", "--input", "-", data=json.dumps(batch_args)))
    assert batch["completedSteps"] == ["array", "store", "each"]
    assert [item["json"] for item in json.loads(batch["stdout"])] == [
        {"normalized": "中文 示例"}, {"normalized": "two words"},
    ]
    invalid = json.loads(run("/batch_normalize", "--input", "-", ok=False,
                             data=json.dumps({"list": '[{"value":"ok"},{"value":123}]'})))
    assert invalid["failedStep"] == "each" and "loop item 2" in invalid["error"]
    oversize = json.loads(run("/batch_normalize", "--input", "-", ok=False,
                              data=json.dumps({"list": json.dumps([{"value": "ok"}] * 51)})))
    assert "limit of 50" in oversize["error"]
    direct_fixed = json.loads(run("/text_pipeline", "--input", "-", data=args))
    assert json.loads(direct_fixed["stdout"]) == {"words": 5}

    with Client() as c:
        initialized = c.request(1, "initialize", {
            "protocolVersion": "2025-11-25",
            "clientInfo": {"name": "smoke", "version": "1"},
            "capabilities": {},
        })
        assert initialized["result"]["protocolVersion"] == "2025-11-25"
        assert set(initialized["result"]["capabilities"]) == {"tools", "prompts", "resources"}
        c.send("notifications/initialized")
        legacy_list = c.request(2, "tools/list")["result"]
        assert "ttlMs" not in legacy_list and "cacheScope" not in legacy_list, legacy_list
        listed = legacy_list["tools"]
        assert {"local_cli", "normalize_text", "word_count", "text_pipeline"} <= {t["name"] for t in listed}
        definitions = {tool["name"]: tool["inputSchema"] for tool in listed}
        optional = definitions["optional_values"]
        assert optional["required"] == ["prefix"]
        assert optional["properties"]["enabled"] == {"type": "boolean", "default": False}
        assert optional["properties"]["label"] == {"type": "string"}
        assert "required" not in definitions["optional_flow"]
        for name, arguments, expected in [
            ("optional_values", {"prefix": "直接"}, "直接|25|false|"),
            ("optional_values", {"prefix": "直接", "count": 0, "enabled": True, "label": "中文"}, "直接|0|true|中文"),
            ("optional_flow", {}, "流程|42|false|"),
            ("optional_flow", {"count": 0, "label": "覆盖"}, "流程|0|false|覆盖"),
        ]:
            response = c.request("optional", "tools/call", {"name": name, "arguments": arguments})["result"]
            assert not response["isError"], response
            assert json.loads(response["structuredContent"]["stdout"]) == {"normalized": expected}
        missing = c.request("required", "tools/call", {"name": "optional_values"})["result"]
        assert missing["isError"] and "missing required argument" in missing["structuredContent"]["error"]
        result = c.request(3, "tools/call", {"name": "normalize_text", "arguments": {"text": PHRASE}})
        assert json.loads(result["result"]["structuredContent"]["stdout"]) == {"normalized": PHRASE}
        failed = c.request(4, "tools/call", {"name": "word_count", "arguments": {"text": False}})
        assert failed["result"]["isError"]
        cli_result = c.request(5, "tools/call", {"name": "local_cli"})["result"]
        assert not cli_result["isError"] and cli_result["structuredContent"]["stdout"].strip(), cli_result
        c.send("tools/call", {"name": "slow"}, id="cancel me")
        c.send("notifications/cancelled", {"requestId": "cancel me"})
        time.sleep(2.2)
        c.request("pong", "ping")
        assert c.request(10, "prompts/list")["result"]["prompts"][0]["name"] == "count_text"
        c_prompt = c.request(11, "prompts/get", {"name": "count_text", "arguments": {"text": PHRASE}})
        assert c_prompt["result"]["messages"][0]["content"]["text"] == "Count " + PHRASE
        c_resource = c.request(12, "resources/list")["result"]["resources"][0]
        uri = c_resource["uri"]
        assert c.request(13, "resources/read", {"uri": uri})["result"]["contents"][0]["text"] == "中文示例"
        assert c.request(14, "resources/read", {"uri": "file:///unregistered.txt"})["error"]["code"] == -32002
        assert c.request(15, "resources/templates/list")["result"]["resourceTemplates"] == []
        linked = c.request("linked", "prompts/get", {"name": "normalize_batch"})["result"]["messages"]
        assert "batch_normalize" in linked[0]["content"]["text"]
        assert linked[1]["content"] == {"type": "resource", "resource": {
            "uri": uri, "mimeType": "text/plain", "text": "中文示例",
        }}
        result = c.request("batch", "tools/call", {"name": "batch_normalize", "arguments": batch_args})["result"]
        assert not result["isError"] and result["structuredContent"]["stdout"] == batch["stdout"]

        run("add", "new_initializer", "--description", "Added in an ongoing session", "--", EXE, "version")
        assert any(tool["name"] == "new_initializer" for tool in c.request(16, "tools/list")["result"]["tools"])
        assert not c.request(17, "tools/call", {"name": "new_initializer"})["result"]["isError"]
        original = CONFIG.read_bytes()
        CONFIG.write_text('{"incomplete":', encoding="utf-8")
        assert c.request(18, "tools/call", {"name": "new_initializer"})["error"]["code"] == -32603
        CONFIG.write_bytes(original)
        run("remove", "new_initializer")
        assert c.request(19, "tools/call", {"name": "new_initializer"})["error"]["code"] == -32602

    with Client() as c:
        discover = c.request("discover", "server/discover")["result"]
        assert "2026-07-28" in discover["supportedVersions"]
        assert discover["resultType"] == "complete"
        assert type(discover["ttlMs"]) is int and discover["ttlMs"] == 0
        assert discover["cacheScope"] == "private"
        wrong = dict(META)
        wrong["io.modelcontextprotocol/protocolVersion"] = "1900-01-01"
        assert c.request(6, "tools/list", {"_meta": wrong})["error"]["code"] == -32022
        for method, args, field in [
            ("tools/list", {}, "tools"),
            ("prompts/list", {}, "prompts"),
            ("resources/list", {}, "resources"),
            ("resources/templates/list", {}, "resourceTemplates"),
            ("resources/read", {"uri": uri}, "contents"),
        ]:
            response = c.request(method, method, {"_meta": META, **args})["result"]
            assert response["resultType"] == "complete" and field in response, response
            assert type(response["ttlMs"]) is int and response["ttlMs"] == 0, response
            assert response["cacheScope"] == "private", response
        result = c.request(8, "tools/call", {
            "_meta": META, "name": "text_pipeline", "arguments": {"text": PHRASE},
        })["result"]
        assert not result["isError"] and json.loads(result["structuredContent"]["stdout"]) == {"words": 5}
        assert "ttlMs" not in result and "cacheScope" not in result, result
        c_prompt = c.request(20, "prompts/get", {"_meta": META, "name": "count_text", "arguments": {"text": "中文"}})["result"]
        assert c_prompt["resultType"] == "complete" and c_prompt["messages"][0]["content"]["text"] == "Count 中文"
        assert c.request(22, "resources/read", {"_meta": META, "uri": "file:///unregistered.txt"})["error"]["code"] == -32602

    with Client() as legacy, Client() as modern:
        capability = legacy.request(1, "initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                                    "clientInfo": {"name": "smoke", "version": "1"}})["result"]["capabilities"]
        assert capability["tools"]["listChanged"] is True
        legacy.send("notifications/initialized")
        legacy.request(2, "ping")
        modern.send("subscriptions/listen", {"_meta": META,
                    "notifications": {"toolsListChanged": True, "promptsListChanged": True}}, id="watch")
        ack = modern.notifications.get(timeout=8)
        subscription = {"io.modelcontextprotocol/subscriptionId": "watch"}
        assert ack == {"jsonrpc": "2.0", "method": "notifications/subscriptions/acknowledged",
                       "params": {"_meta": subscription, "notifications": {"toolsListChanged": True}}}, ack
        change = {"jsonrpc": "2.0", "method": "notifications/tools/list_changed"}
        run("add", "refresh_probe", "--description", "Added while connected", "--", EXE, "version")
        assert legacy.notifications.get(timeout=8) == change
        assert modern.notifications.get(timeout=8) == {**change, "params": {"_meta": subscription}}
        tools_now = modern.request(3, "tools/list", {"_meta": META})["result"]["tools"]
        assert any(tool["name"] == "refresh_probe" for tool in tools_now)
        catalog_with_alias = json.loads(run("catalog", "export"))
        probe = next(tool for tool in catalog_with_alias["tools"] if tool["name"] == "refresh_probe")
        probe["title"] = "刷新测试别名"
        run("catalog", "apply", "-", data=json.dumps(catalog_with_alias))
        assert modern.request("after-alias", "tools/list", {"_meta": META})["result"]["tools"] == tools_now
        try:
            unexpected = legacy.notifications.get(timeout=1.1)
        except queue.Empty:
            pass
        else:
            raise AssertionError(f"A local alias generated a tool-list change: {unexpected}")
        modern.send("notifications/cancelled", {"requestId": "watch"})
        modern.request(4, "ping", {"_meta": META})
        run("remove", "refresh_probe")
        assert legacy.notifications.get(timeout=8) == change
        try:
            unexpected = modern.notifications.get(timeout=1.1)
        except queue.Empty:
            pass
        else:
            raise AssertionError(f"Cancelled subscription delivered a change: {unexpected}")

    stats = json.loads(run("stats"))
    assert stats["items"]["text_pipeline"]["succeeded"] == 3
    assert stats["items"]["bad"]["failed"] == 1
    assert stats["items"]["new_initializer"]["calls"] == 1

print("CLI, Python, JAR, workflow, UTF-8/GBK, timeout, cancellation and both MCP lifecycles passed.")

# The dashboard uses the same catalog and runner as the CLI and MCP server.
import urllib.error
import urllib.parse
import urllib.request

with tempfile.TemporaryDirectory(prefix="MCP Dashboard ") as tmp:
    path = Path(tmp) / "config.json"
    with subprocess.Popen(
        [str(EXE), "--config", str(path), "ui", "--no-open"],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        encoding="utf-8",
        env=dict(os.environ, APPDATA=tmp, XDG_CONFIG_HOME=tmp),
    ) as dashboard:
        try:
            url = urllib.parse.urlsplit(dashboard.stdout.readline().strip())
            origin = f"{url.scheme}://{url.netloc}"
            token = urllib.parse.parse_qs(url.fragment)["key"][0]

            def dashboard_call(route, method="GET", data=None):
                request = urllib.request.Request(
                    origin + route,
                    data=None if data is None else json.dumps(data).encode("utf-8"),
                    headers={"X-Local-MCP-Key": token, "Content-Type": "application/json"},
                    method=method,
                )
                with urllib.request.urlopen(request, timeout=20) as response:
                    return json.load(response)

            CONFIG = path
            before = dashboard_call("/api/catalog")
            sample = dashboard_call("/api/sample")
            tested = dashboard_call("/api/run", "POST", {
                "config": sample, "name": "text_pipeline", "arguments": {"text": PHRASE},
            })
            assert tested["result"]["completedSteps"] == ["normalize", "count"], tested
            assert json.loads(tested["result"]["stdout"]) == {"words": 5}, tested
            saved = dashboard_call("/api/catalog", "PUT", {"config": sample, "revision": before["revision"]})
            assert saved["revision"] != before["revision"]
            assert dashboard_call("/api/clients")["codex"].startswith("[mcp_servers.local_mcp_kit]")
            assert path.is_file()
            assert saved["config"]["resources"][0]["name"] == "text_pipeline_help"
            assert saved["config"]["prompts"][0]["name"] == "text_count"
            assert dashboard_call("/api/stats")["items"]["text_pipeline"]["calls"] == 1

            checked = dashboard_call("/api/check-tool", "POST", sample["tools"][0])
            assert Path(checked["executable"]).resolve() == EXE
            assert checked["arguments"] == ["demo", "normalize"]
            assert Path(checked["cwd"]).resolve() == path.parent.resolve()

            preview_tool = {
                "name": "Test.Preview-v2", "description": "Preview quoting", "kind": "cli",
                "target": str(EXE), "localOnly": True,
                "inputs": {"text": {"type": "string"}}, "args": ["demo", "normalize", "{{input.text}}"],
            }
            imported = dashboard_call("/api/validate-tool", "POST", preview_tool)
            assert imported == preview_tool
            workflow = {
                "name": "Query.Summary-v2", "description": "Format the result from a tool", "localOnly": True,
                "inputs": {"text": {"type": "string"}},
                "steps": [{"id": "read", "tool": sample["tools"][0]["name"], "with": {"text": {"input": "text"}}}],
                "output": [{"name": "result", "from": {"step": "read", "output": "json", "pointer": "/normalized"}}],
            }
            assert dashboard_call("/api/validate-flow", "POST", {"flow": workflow}) == workflow
            replacement = sample["flows"][0]
            assert dashboard_call("/api/validate-flow", "POST", {"flow": replacement, "replace": replacement["name"]}) == replacement
            for invalid_flow in (
                {"flow": {**workflow, "name": "查询工作流"}},
                {"flow": replacement},
                {"flow": workflow, "replace": replacement["name"]},
                {"flow": {**workflow, "steps": [{"id": "read", "tool": "Missing.Tool"}]}},
            ):
                try:
                    dashboard_call("/api/validate-flow", "POST", invalid_flow)
                except urllib.error.HTTPError as error:
                    assert error.code == 422, error
                else:
                    raise AssertionError("invalid workflow draft was accepted")
            assert dashboard_call("/api/catalog")["revision"] == saved["revision"]
            draft_config = {**saved["config"], "flows": [*saved["config"]["flows"], workflow]}
            result = dashboard_call("/api/run", "POST", {"config": draft_config, "name": workflow["name"], "arguments": {"text": "中文   结果"}})
            assert json.loads(result["result"]["stdout"]) == {"result": "中文 结果"}, result
            actual = 'one "two" C:\\somewhere\\'
            preview = dashboard_call("/api/command-preview", "POST", {
                "tool": preview_tool, "arguments": {"text": actual},
            })
            assert preview["arguments"][-1] == actual and "{{input.text}}" not in preview["line"], preview
            settings = dashboard_call("/api/settings")
            assert settings["closeAction"] == "ask" and settings["defaultMode"] == "cli"
            choices = {"closeAction": "tray", "defaultMode": "pwsh", "encoding": "gbk"}
            dashboard_call("/api/settings", "PUT", choices)
            assert all(dashboard_call("/api/settings")[key] == value for key, value in choices.items())
            mysql_tool = {
                "name": "lookup_order", "title": "查询订单", "description": "Read one existing order",
                "kind": "mysql", "connection": "test_query_db", "localOnly": True,
                "inputs": {"order_id": {"type": "integer"}},
                "sql": "SELECT id FROM orders WHERE id = ? LIMIT 1", "bind": ["order_id"],
            }
            # Saving a connection and importing a definition performs no network I/O.
            with_connection = saved["config"].copy()
            with_connection["mysql"] = [{"name": "test_query_db", "host": "127.0.0.1",
                                         "database": "orders", "user": "reader"}]
            with_db = dashboard_call("/api/catalog", "PUT", {"config": with_connection, "revision": saved["revision"]})
            for invalid in ({**mysql_tool, "connection": "missing"}, {**mysql_tool, "bind": ["missing"]},
                            {**mysql_tool, "sql": "DELETE FROM orders"}):
                try:
                    dashboard_call("/api/validate-tool", "POST", invalid)
                except urllib.error.HTTPError as error:
                    assert error.code == 422, error
                else:
                    raise AssertionError("invalid query definition was accepted")
            assert dashboard_call("/api/validate-tool", "POST", mysql_tool) == mysql_tool
            assert dashboard_call("/api/catalog")["revision"] == with_db["revision"]
            saved = dashboard_call("/api/catalog", "PUT", {"config": saved["config"], "revision": with_db["revision"]})
            input_text = "中文路径与参数"
            file_tool = {**preview_tool, "title": "测试中文工具", "args": ["demo", "normalize"],
                         "stdin": "{{input.text}}"}
            run_request = {"config": {"version": 1, "tools": [file_tool], "flows": []},
                           "name": file_tool["name"], "arguments": {"text": input_text}}
            dashboard_call("/api/run", "POST", run_request)
            summary = dashboard_call("/api/history")[0]
            assert summary["kind"] == "tool" and summary["title"] == file_tool["title"]
            assert summary["status"] == "success" and summary["exitCode"] == 0, summary
            assert "arguments" not in summary and "output" not in summary, summary
            file_tool["saveDetails"] = True
            dashboard_call("/api/run", "POST", run_request)
            details = dashboard_call("/api/history")[0]
            assert json.loads(details["arguments"]) == {"text": input_text}, details
            assert input_text in details["output"]
            run_request["arguments"] = {"text": "中" * 4000}
            dashboard_call("/api/run", "POST", run_request)
            large = dashboard_call("/api/history")[0]
            assert large["argumentsOmitted"] and "arguments" not in large, large

            if os.name == "nt":
                executables = dashboard_call("/api/executables?q=powershell")
                assert any(item["name"].lower() == "powershell.exe" and Path(item["path"]).is_file()
                           for item in executables), executables
                folder = path.parent / "中文目录"
                folder.mkdir()
                (folder / "中文文件.txt").write_text("sample", encoding="utf-8")
                commands = [
                    ("cmd", 'echo Alpha beta | findstr /C:"Alpha beta"', "Alpha beta", ""),
                    ("cmd", "echo 中文输出", "中文输出", ""),
                    ("cmd", "dir /b", "中文文件.txt", ""),
                    ("powershell", "param()\nGet-ChildItem -Name; [Console]::Error.WriteLine('中文错误')",
                     "中文文件.txt", "中文错误"),
                    ("powershell", """Write-Output 'Alpha "beta"'; Write-Output '中文' | Out-String""", "中文", ""),
                ]
                for shell, command, expected, expected_stderr in commands:
                    entry = {"name": "shell_demo", "description": "Shell demo", "kind": "cli",
                             "shell": shell, "command": command, "cwd": str(folder)}
                    preview = dashboard_call("/api/command-preview", "POST", {"tool": entry})
                    assert preview["script"] == command and preview["privilege"], preview
                    tested = dashboard_call("/api/run", "POST", {
                        "config": {"version": 1, "tools": [entry], "flows": []},
                        "name": entry["name"], "arguments": {},
                    })["result"]
                    assert tested["exitCode"] == 0 and expected in tested["stdout"], tested
                    assert expected_stderr in tested["stderr"], tested

            remaining = saved["config"]
            remaining["flows"] = []
            removed = dashboard_call("/api/catalog", "PUT", {"config": remaining, "revision": saved["revision"]})
            restored = dashboard_call("/api/sample", "POST", {"revision": removed["revision"]})
            assert restored["flow"] == "text_pipeline"
            assert len(restored["config"]["tools"]) == 2
            repeated = dashboard_call("/api/sample", "POST", {"revision": restored["revision"]})
            assert repeated["config"] == restored["config"]
            assert len(repeated["config"]["prompts"]) == len(repeated["config"]["resources"]) == 1

            modified = repeated["config"]
            modified["tools"][0]["description"] = "Keep my customized tool"
            customized = dashboard_call("/api/catalog", "PUT", {"config": modified, "revision": repeated["revision"]})
            separate = dashboard_call("/api/sample", "POST", {"revision": customized["revision"]})
            restored_config = separate["config"]
            assert restored_config["tools"][0]["description"] == "Keep my customized tool"
            assert separate["flow"] == "text_pipeline_demo"
            demo = next(flow for flow in restored_config["flows"] if flow["name"] == separate["flow"])
            assert demo["steps"][0]["tool"] == "normalize_text_demo"
            assert any("text_pipeline_demo" in item["template"] for item in restored_config["prompts"])
            repeated = dashboard_call("/api/sample", "POST", {"revision": separate["revision"]})
            assert repeated["config"] == restored_config
            repaired = dashboard_call("/api/run", "POST", {
                "config": restored_config, "name": separate["flow"], "arguments": {"text": PHRASE},
            })
            assert json.loads(repaired["result"]["stdout"]) == {"words": 5}, repaired
            initial = dashboard_call("/api/mcp-log")
            assert initial == {"mode": "summary", "entries": []}, initial
            with Client() as client:
                assert "tools" in client.request(1, "tools/list", {"_meta": META})["result"]
                client.send("notifications/initialized")
            entries = dashboard_call("/api/mcp-log")["entries"]
            assert [e["method"] for e in entries] == ["notifications/initialized", "tools/list"], entries
            assert entries[0]["status"] == "notification"
            assert all("request" not in item and "response" not in item for item in entries)

            with Client() as client:
                dashboard_call("/api/mcp-log", "PUT", {"mode": "payloads"})
                result = client.request("中文请求", "tools/call", {
                    "_meta": META, "name": "normalize_text",
                    "arguments": {"text": "中文输出"},
                    "headers": {"Authorization": "fixture auth", "API_Key": "fixture key"},
                })
                assert not result["result"]["isError"], result
                assert "error" in client.request(5, "missing/method", {"_meta": META})
                assert "prompts" in client.request(6, "prompts/list", {"_meta": META})["result"]
                assert "resources" in client.request(7, "resources/list", {"_meta": META})["result"]
            entries = dashboard_call("/api/mcp-log")["entries"]
            recorded = next(e for e in entries if e["method"] == "tools/call")
            assert recorded["target"] == "normalize_text" and recorded["id"] == "中文请求", recorded
            request = json.loads(recorded["request"])
            assert request["params"]["headers"] == {"Authorization": "••••", "API_Key": "••••"}
            assert request["params"]["arguments"]["text"] == "中文输出"
            assert json.loads(recorded["response"]) == result
            assert next(e for e in entries if e["method"] == "missing/method")["rpcCode"] == -32601
            assert {e["method"] for e in entries} >= {"prompts/list", "resources/list"}
            storage = dashboard_call("/api/record-storage")
            assert storage["mcpLog"]["bytes"] == sum(p.stat().st_size for p in Path(storage["mcpLog"]["path"]).glob("*/*.jsonl")) > 0
            assert storage["history"]["bytes"] == Path(storage["history"]["path"]).stat().st_size > 0

            old_runs = {"runs": dashboard_call("/api/history")}
            dashboard_call("/api/history", "DELETE")
            assert dashboard_call("/api/history") == []
            assert dashboard_call("/api/record-storage")["history"]["bytes"] == 0
            for _ in range(2):
                assert dashboard_call("/api/record-storage/import/history", "POST", old_runs) == {"ok": True}
            assert dashboard_call("/api/history") == old_runs["runs"]

            cleared = dashboard_call("/api/mcp-log", "PUT", {"mode": "off", "clear": True})
            assert cleared == {"mode": "off", "entries": []}
            with Client() as client:
                assert "result" in client.request(8, "ping")
            assert dashboard_call("/api/mcp-log") == cleared
            assert dashboard_call("/api/record-storage")["mcpLog"]["bytes"] == 0
            old_log = {"entries": entries}
            for _ in range(2):
                assert dashboard_call("/api/record-storage/import/mcpLog", "POST", old_log) == {"ok": True}
            restored = dashboard_call("/api/mcp-log")
            assert restored["mode"] == "off"
            assert sorted(map(json.dumps, restored["entries"])) == sorted(map(json.dumps, entries))
            with urllib.request.urlopen(origin + "/guide.html", timeout=10) as guide:
                assert "Local MCP Kit 使用手册" in guide.read().decode("utf-8")
        finally:
            dashboard.terminate()
            dashboard.wait(timeout=10)

print("Dashboard, sample reload and collisions, command preview, offline manual, client setup, and MCP protocol logs passed.")


# Move a workspace between directories using the built executable and verify the
# tool registered against the previous absolute path still runs.
import shutil

with tempfile.TemporaryDirectory(prefix="MCP Portable ") as tmp:
    original = Path(tmp) / "original"
    original.mkdir()
    binary = original / EXE.name
    shutil.copy2(EXE, binary)
    config_path = original / "local-mcp-workspace.json"
    config_path.write_text('{"version":1,"tools":[],"flows":[]}', encoding="utf-8")
    env = dict(os.environ)
    env.pop("LOCAL_MCP_KIT_CONFIG", None)
    subprocess.run(
        [str(binary), "add", "version_tool", "--description", "Portable command", "--", str(binary), "version"],
        check=True, capture_output=True, env=env,
    )
    saved = json.loads(config_path.read_text(encoding="utf-8"))
    assert not Path(saved["tools"][0]["target"]).is_absolute(), saved
    moved = original.rename(Path(tmp) / "moved")
    moved_binary = moved / EXE.name
    result = subprocess.check_output([str(moved_binary), "run", "version_tool"], env=env)
    assert json.loads(result)["stdout"].strip() == (ROOT / "VERSION").read_text().strip()

print("Portable workspace automatically loaded after moving the whole directory.")
