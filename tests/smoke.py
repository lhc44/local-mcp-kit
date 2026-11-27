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
        self.reader = threading.Thread(target=self.read, daemon=True)
        self.reader.start()
        return self

    def read(self):
        for line in self.process.stdout:
            self.replies.put(json.loads(line))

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

    with Client() as c:
        initialized = c.request(1, "initialize", {
            "protocolVersion": "2025-11-25",
            "clientInfo": {"name": "smoke", "version": "1"},
            "capabilities": {},
        })
        assert initialized["result"]["protocolVersion"] == "2025-11-25"
        c.send("notifications/initialized")
        listed = c.request(2, "tools/list")["result"]["tools"]
        assert {"local_cli", "normalize_text", "word_count", "text_pipeline"} <= {t["name"] for t in listed}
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

    with Client() as c:
        discover = c.request("discover", "server/discover", {"_meta": META})
        assert "2026-07-28" in discover["result"]["supportedVersions"]
        wrong = dict(META)
        wrong["io.modelcontextprotocol/protocolVersion"] = "1900-01-01"
        assert c.request(6, "tools/list", {"_meta": wrong})["error"]["code"] == -32022
        listed = c.request(7, "tools/list", {"_meta": META})["result"]
        assert listed["resultType"] == "complete"
        result = c.request(8, "tools/call", {
            "_meta": META, "name": "text_pipeline", "arguments": {"text": PHRASE},
        })["result"]
        assert not result["isError"] and json.loads(result["structuredContent"]["stdout"]) == {"words": 5}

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
        finally:
            dashboard.terminate()
            dashboard.wait(timeout=10)

print("Embedded dashboard, built-in workflow, configuration save, and client setup passed.")
