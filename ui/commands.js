"use strict";

const commandModes = [
  ["cli", "直接运行 EXE / CLI"],
  ["cmd", "CMD · 自由命令"],
  ["powershell", "Windows PowerShell 5.1 · 自由命令"],
  ["pwsh", "PowerShell 7+ · 自由命令"],
  ["python", "Python 脚本"],
  ["jar", "可执行 Java JAR"],
];
const shellModes = ["cmd", "powershell", "pwsh"];
const outputEncodings = [
  ["", "自动识别（默认）"], ["utf-8", "UTF-8"], ["gbk", "GBK"], ["gb18030", "GB18030"],
  ["utf-16le", "UTF-16 LE"], ["utf-16be", "UTF-16 BE"],
];

async function copyCommandText(text, label) {
  try {
    await navigator.clipboard.writeText(text);
    toast("已复制" + label + "。");
  } catch {
    toast("复制失败，可选中文字后按 Ctrl+C。");
  }
}

function executablePicker(control, initialQuery) {
  const search = input("", "按名称搜索，如 git、pwsh", "search");
  const results = node("div", "path-results");
  results.setAttribute("aria-live", "polite");
  const panel = node("div", "path-picker form-stack",
    field("查找已安装的程序", search), results);
  panel.hidden = true;
  let sequence = 0;
  let timer;

  async function find() {
    const ticket = ++sequence;
    results.replaceChildren(node("p", "caption", "正在查找…"));
    try {
      const matches = await api("executables?q=" + encodeURIComponent(search.value.trim()));
      if (ticket !== sequence || panel.hidden) return;
      results.replaceChildren(...matches.map(match => {
        const item = button(match.name, () => {
          control.value = match.path;
          panel.hidden = true;
          toggle.setAttribute("aria-expanded", "false");
          control.dispatchEvent(new Event("input", { bubbles: true }));
          control.focus();
        }, "path-option");
        item.append(node("small", "", match.source), node("code", "", match.path));
        item.title = match.path;
        return item;
      }));
      if (!matches.length) results.append(node("p", "caption", "未找到。换个关键词，或直接填写完整路径。"));
    } catch (err) {
      if (ticket === sequence) results.replaceChildren(node("p", "error", localError(err)));
    }
  }

  const toggle = button("查找路径", () => {
    panel.hidden = !panel.hidden;
    toggle.setAttribute("aria-expanded", String(!panel.hidden));
    if (panel.hidden) {
      ++sequence;
      clearTimeout(timer);
      return;
    }
    search.value = initialQuery();
    search.focus();
    void find();
  }, "small");
  toggle.setAttribute("aria-expanded", "false");
  search.addEventListener("input", event => {
    event.stopPropagation();
    ++sequence;
    clearTimeout(timer);
    timer = setTimeout(find, 200);
  });
  return node("div", "path-control", toggle, panel);
}

function commandPreviewPane() {
  const status = node("p", "caption", "填写运行方式与程序即可查看命令。");
  status.setAttribute("role", "status");
  const details = node("div", "form-stack");
  const element = node("aside", "command-preview", node("div", "form-stack", status, details));
  let sequence = 0;
  let timer;

  function queue(build, argumentsForRun, immediate = false) {
    clearTimeout(timer);
    const ticket = ++sequence;
    details.replaceChildren();
    status.className = "caption";
    status.textContent = "正在生成命令…";
    const refresh = async () => {
      try {
        const tool = build();
        if (!(tool.shell ? tool.command : tool.target)) {
          status.textContent = tool.shell ? "输入自由命令即可查看启动方式。" : "填写或查找程序路径即可查看命令。";
          return;
        }
        const args = argumentsForRun?.();
        const preview = await api("command-preview", "POST", { tool, arguments: args });
        if (ticket !== sequence || !element.isConnected) return;
        status.className = preview.problem ? "error" : "notice";
        status.textContent = (preview.problem || (immediate ? "启动配置检查通过" : "已解析启动配置")) +
          (preview.privilege ? " · " + preview.privilege : "");
        const dynamic = !argumentsForRun && Object.keys(tool.inputs || {}).length;
        const mainText = preview.script || preview.line;
        if (typeof mainText !== "string" || !mainText.trim()) {
          throw new Error("没有收到可显示的命令。请检查启动配置。");
        }
        const title = preview.script ? "Shell 命令" : dynamic ? "命令模板" : "最终命令";
        const commandInfo = node("div", "form-stack",
          node("div", "output-heading", node("h3", "", title),
            button("复制", () => copyCommandText(mainText, "命令"), "small")),
          node("pre", "", mainText));
        const extra = node("div", "form-stack",
          preview.script && preview.line && node("div", "form-stack",
            node("div", "output-heading", node("h3", "", "实际进程命令行"),
              button("复制", () => copyCommandText(preview.line, "进程命令"), "small")),
            node("pre", "", preview.line)),
          preview.stdin && node("div", "form-stack", node("h3", "", "标准输入"), node("pre", "", preview.stdin)));
        details.replaceChildren(node("div", "form-stack", commandInfo,
          preview.cwd && node("div", "", node("h3", "", "工作目录"), node("code", "command-cwd", preview.cwd)),
          extra.childElementCount > 0 && node("details", "", node("summary", "", "启动详情"), extra),
          dynamic ? node("p", "caption", "试运行时会用实际输入替换命令模板中的参数。") : null));

      } catch (err) {
        if (ticket !== sequence) return;
        status.className = "error";
        status.textContent = localError(err);
      }
    };
    if (immediate) void refresh();
    else timer = setTimeout(refresh, 220);
  }

  return { element, queue };
}

const agentToolExample = {
  name: "git_status", title: "查看 Git 工作区状态", description: "查看指定本地 Git 仓库的工作区状态",
  kind: "cli", target: "git", localOnly: true,
  inputs: { folder: { type: "string", description: "本地仓库目录的完整路径" } },
  args: ["-C", "{{input.folder}}", "status", "--short"], timeoutSeconds: 15,
};
const agentToolPrompt = `请按我的需求生成一个 Local MCP Kit 工具定义。只输出单个 JSON 对象，以下是可直接导入的示例：
${JSON.stringify(agentToolExample, null, 2)}

字段规则：
- 必填 name、description、kind。有可执行程序或脚本时填写 target。name 以小写英文字母开头，只含小写字母、数字、下划线或连字符。
- kind 可选 cli、python、jar。args 为字符串数组，每个元素是一个独立的参数。输入类型可选 string、integer、number、boolean，用 {{input.参数名}} 引用 inputs 中声明的值。参数默认为必填。选填时加 "optional": true，可设置同类型的 "default"。省略没有默认值的选填参数时，占位符展开为空字符串。
- 优先使用可执行程序及独立参数。Shell 内置命令或管道可用 kind: "cli"、shell: "cmd"、"powershell" 或 "pwsh"，将固定文本填入 command，省略 args。CMD 仅支持单行。输入值可通过 stdin 模板交给能读取标准输入的程序。
- 可选字段 title（可写中文的显示名称）、runtime（Python 或 Java 解释器）、cwd、stdin、timeoutSeconds、encoding、group、tags、localOnly。请保持 localOnly: true，并在 description 说明工具用途。使用可查找的程序名称或我提供的路径。不要填入敏感凭据。
需求：在这里写我想创建什么工具。`;

function mysqlAgentExample(connection) {
  return {
    name: "mysql_echo", title: "MySQL 参数验证", description: "连接数据库并返回传入的文本",
    kind: "mysql", connection: connection || "", localOnly: true,
    inputs: { text: { type: "string", description: "要返回的文本" } },
    sql: "SELECT ? AS sample_text", bind: ["text"], timeoutSeconds: 20,
  };
}

function mysqlAgentPrompt(connection) {
  return `根据我提供的 MySQL 表结构和需求，生成一个 Local MCP Kit 查询工具。只输出单个 JSON 对象。格式示例：
${pretty(mysqlAgentExample(connection))}

规则：
- kind 必须为 "mysql"。name 以小写英文字母开头，只含小写字母、数字、下划线或连字符。title 可写中文。
- 只写一条返回结果的 SELECT 或 WITH ... SELECT，使用我提供的表名和列名。按我的需求决定 LIMIT。应用默认限制为 200 行、65536 字节。可以通过 maxRows、maxResultBytes 分别设置上限，值为 0 时关闭相应上限。
- 使用 ? 作为运行时值的占位符。按 SQL 中 ? 的出现顺序列出 bind，重复用到的参数名重复填写。inputs 声明所有参数，类型为 string、integer、number 或 boolean。选填参数加 "optional": true，可设置同类型的 "default"。省略且没有默认值时绑定为 SQL NULL，例如 WHERE (? IS NULL OR id = ?) 对应 bind: ["order_id", "order_id"]。
- connection 只填已保存的连接标识，可以留空由我导入时选择。保持 localOnly 为 true。无需主机、账号、密码或其他凭据。
- 如果缺少关键表结构，列出缺失项，等我补齐后再生成。

表结构：粘贴有关表的建表语句，或表名、列名、类型与关联关系。
需求：写明要查询的业务数据和返回字段。`;
}

function parseAgentToolJSON(text) {
  const parsed = json(text.trim().replace(/^```(?:json)?\s*([\s\S]*?)\s*```$/i, "$1"));
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) throw new Error("请导入单个工具 JSON 对象。");
  return parsed;
}

function importAgentTool() {
  openDialog("导入工具 JSON", () => {
    const connections = state.config.mysql || [];
    const promptKind = select([["command", "本地命令"], ["mysql", "MySQL 查询"]], "command");
    const connection = select([["", "请选择已保存的连接"],
      ...connections.map(item => [item.name, item.name + " · " + item.database])], "");
    const binding = field("绑定 MySQL 连接", connection,
      connections.length ? "只在本机绑定，使用这条连接已保存的凭据。" : "请先在「开发连接」中保存一条 MySQL 连接。");
    const raw = textarea("", "粘贴 AI 生成的单个工具 JSON", 14, "code");
    const rawField = field("工具 JSON", raw, "", true);
    const file = input("", "", "file");
    file.accept = ".json,application/json";
    file.hidden = true;
    const error = errorBox();
    let previousConnection;
    function refreshBinding() {
      let source;
      if (raw.value.trim()) {
        try { source = parseAgentToolJSON(raw.value); } catch { /* Input may be incomplete. */ }
      }
      if (source?.kind === "mysql" && source.connection !== previousConnection) {
        previousConnection = source.connection;
        if (connections.some(item => item.name === source.connection)) {
          connection.value = source.connection;
          connection.dispatchEvent(new Event("change"));
        } else if (source.connection) {
          connection.value = "";
        }
      }
      binding.hidden = promptKind.value !== "mysql" && source?.kind !== "mysql";
      setFieldRequired(binding, connection, !binding.hidden && connections.length > 0);
    }
    promptKind.addEventListener("change", refreshBinding);
    raw.addEventListener("input", refreshBinding);
    refreshBinding();
    file.addEventListener("change", async () => {
      const selected = file.files[0];
      if (!selected) return;
      try {
        if (selected.size > 128 * 1024) throw new Error("工具文件不能超过 128 KiB。");
        raw.value = (await selected.text()).replace(/^\uFEFF/, "");
        raw.dispatchEvent(new Event("input", { bubbles: true }));
        showError(error);
      } catch (err) {
        showError(error, localError(err));
      } finally {
        file.value = "";
      }
    });
    const next = button("校验并打开草稿", async () => {
      if (!checkRequired(rawField)) return;
      next.disabled = true;
      showError(error);
      try {
        const source = parseAgentToolJSON(raw.value);
        if (source.kind === "mysql") {
          if (!connections.length) throw new Error("请先在「开发连接」中保存一条 MySQL 连接。");
          if (!connection.value) {
            reportFieldError(connection, "请选择要查询的 MySQL 连接。");
            return;
          }
          source.connection = connection.value;
        }
        const tool = await api("validate-tool", "POST", { ...source, localOnly: true });
        if (!raw.isConnected || !dialog.open) return;
        if (tool.kind === "mysql") editQuery(null, tool.connection, tool);
        else editTool(null, tool);
      } catch (err) {
        if (raw.isConnected) showError(error, localError(err));
      } finally {
        next.disabled = false;
      }
    }, "primary");
    return node("div", "form-stack",
      node("p", "", "复制提示词给 AI，描述你的需求，再把生成的 JSON 导入草稿。"),
      node("div", "grid-two", field("AI 提示词类型", promptKind), binding),
      node("div", "actions", button("复制 AI 提示词", () => copyCommandText(
        promptKind.value === "mysql" ? mysqlAgentPrompt(connection.value) : agentToolPrompt, "AI 提示词"), "small"),
        button("填入示例", () => {
          raw.value = pretty(promptKind.value === "mysql" ? mysqlAgentExample(connection.value) : agentToolExample);
          raw.dispatchEvent(new Event("input", { bubbles: true }));
        }, "small"),
        button("从文件读取", () => file.click(), "small")),
      rawField, file, error,
      node("div", "dialog-footer", button("取消", () => dialog.close()), next));
  });
}

function openWorkbenchSettings() {
  const modal = document.querySelector("#settings-dialog");
  if (modal.open) return;
  const body = modal.querySelector(".modal-body");
  const footer = modal.querySelector(".dialog-footer");
  const done = button("关闭", () => modal.close());
  footer.replaceChildren(done);
  body.replaceChildren(node("p", "", "正在读取设置…"));
  modal.showModal();
  api("settings").then(settings => {
    if (!modal.open || !done.isConnected) return;
    const close = select([["ask", "每次询问"], ["tray", "最小化到托盘"], ["exit", "直接退出"]], settings.closeAction);
    const mode = select(commandModes, settings.defaultMode);
    const encoding = select(outputEncodings, settings.encoding);
    const error = errorBox();
    const saveSettings = button("保存设置", async () => {
      saveSettings.disabled = true;
      showError(error);
      try {
        state.preferences = await api("settings", "PUT", { closeAction: close.value, defaultMode: mode.value, encoding: encoding.value });
        modal.close();
        toast("已保存设置。");
      } catch (err) {
        showError(error, localError(err));
      } finally {
        saveSettings.disabled = false;
      }
    }, "primary");
    body.replaceChildren(node("div", "form-stack",
      settings.privilege && node("p", "notice", "当前工作台 · " + settings.privilege),
      settings.native && field("关闭窗口时", close, "托盘菜单中的「退出」会直接关闭程序。"),
      field("新工具默认启动方式", mode), field("新工具默认输出编码", encoding), error));
    footer.append(saveSettings);
  }).catch(err => {
    if (done.isConnected) body.replaceChildren(node("p", "error", localError(err)));
  });
}

window.openWorkbenchSettings = openWorkbenchSettings;
