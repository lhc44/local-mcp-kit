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
- kind 可选 cli、python、jar。args 为字符串数组，每个元素是一个独立的参数。输入类型可选 string、integer、number、boolean，用 {{input.参数名}} 引用 inputs 中声明的值。每个声明的参数均为必填。
- 优先使用可执行程序及独立参数。Shell 内置命令或管道可用 kind: "cli"、shell: "cmd"、"powershell" 或 "pwsh"，将固定文本填入 command，省略 args。CMD 仅支持单行。输入值可通过 stdin 模板交给能读取标准输入的程序。
- 可选字段 title（可写中文的显示名称）、runtime（Python 或 Java 解释器）、cwd、stdin、timeoutSeconds、encoding、group、tags、localOnly。请保持 localOnly: true，并在 description 说明工具用途。使用可查找的程序名称或我提供的路径。不要填入敏感凭据。
需求：在这里写我想创建什么工具。`;

function importAgentTool() {
  openDialog("导入工具 JSON", () => {
    const raw = textarea("", "粘贴 AI 生成的单个工具 JSON", 14, "code");
    const file = input("", "", "file");
    file.accept = ".json,application/json";
    file.hidden = true;
    const error = errorBox();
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
      if (!checkRequired(dialogContent)) return;
      next.disabled = true;
      showError(error);
      try {
        const text = raw.value.trim().replace(/^```(?:json)?\s*([\s\S]*?)\s*```$/i, "$1");
        const source = json(text);
        const tool = await api("validate-tool", "POST", { ...source, localOnly: true });
        if (!raw.isConnected || !dialog.open) return;
        editTool(null, tool);
      } catch (err) {
        if (raw.isConnected) showError(error, localError(err));
      } finally {
        next.disabled = false;
      }
    }, "primary");
    return node("div", "form-stack",
      node("p", "", "复制提示词给 AI，描述你要的工具，再把生成的 JSON 导入草稿。"),
      node("div", "actions", button("复制 AI 提示词", () => copyCommandText(agentToolPrompt, "AI 提示词"), "small"),
        button("填入示例", () => {
          raw.value = pretty(agentToolExample);
          raw.dispatchEvent(new Event("input", { bubbles: true }));
        }, "small"),
        button("从文件读取", () => file.click(), "small")),
      field("工具 JSON", raw, "", true), file, error,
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
