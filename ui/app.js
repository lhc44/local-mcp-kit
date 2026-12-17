"use strict";

const content = document.querySelector("#content");
const dialog = document.querySelector("#dialog");
const dialogContent = document.querySelector("#dialog-content");
const confirmation = document.querySelector("#confirmation");
const titles = { tools: "工具库", connections: "开发连接", flows: "可视化编排", context: "模板与资源", stats: "调用统计", history: "运行记录", "mcp-log": "MCP 日志", "sql-log": "SQL 日志", clients: "客户端接入", workspace: "工作区", advanced: "高级模式" };
const kindNames = { cli: "命令行", python: "Python", jar: "Java JAR", mysql: "MySQL", flow: "工作流" };
const valueTypes = { string: "文本", integer: "整数", number: "数字", boolean: "布尔值" };
const validName = /^[a-z][a-z0-9_-]{0,63}$/;
const validToolName = /^[A-Za-z0-9_.-]{1,128}$/;
const toolNameHelp = "1–128 个英文字母、数字、下划线、短横线或点，区分大小写。";
const launch = new URLSearchParams(location.hash.slice(1));
const fragment = launch.get("key");
const nativeWorkbench = launch.get("desktop") === "1";
// Keep the initial link usable even if WebView2 policy disables browser storage.
let sessionKey = fragment || "";
try {
  if (fragment) {
    sessionStorage.setItem("dashboard-key", fragment);
    history.replaceState(null, "", location.pathname);
  } else {
    sessionKey = sessionStorage.getItem("dashboard-key") || "";
  }
} catch {
  // The current navigation can still use the key from its URL fragment.
}
const state = { page: "tools", config: null, revision: "", path: "", editor: null, toolEditor: null, rawDirty: false };
let toastTimer;
let fieldSequence = 0;

function json(text) {
  return JSON.parse(text, (_, value, context) => {
    if (Number.isInteger(value) && !Number.isSafeInteger(value) && context?.source) {
      return JSON.rawJSON(context.source);
    }
    return value;
  });
}

const pretty = value => JSON.stringify(value, null, 2);
const copy = value => json(JSON.stringify(value));

function node(tag, className = "", ...children) {
  const element = document.createElement(tag);
  element.className = className;
  for (const child of children) {
    if (child !== undefined && child !== null && child !== false) element.append(child);
  }
  return element;
}

function button(text, action, style = "", label = "") {
  const element = node("button", "btn " + style, text);
  element.type = "button";
  if (label) {
    element.setAttribute("aria-label", label);
    element.title = label;
  }
  element.addEventListener("click", action);
  return element;
}

function input(value = "", placeholder = "", type = "text") {
  const element = node("input");
  element.type = type;
  element.value = value;
  element.placeholder = placeholder;
  return element;
}

function textarea(value, placeholder = "", rows = 3, className = "") {
  const element = node("textarea", className);
  element.value = value;
  element.placeholder = placeholder;
  element.rows = rows;
  return element;
}

function select(options, value) {
  const element = node("select");
  for (const [id, label] of options) {
    const option = node("option", "", label);
    option.value = id;
    element.append(option);
  }
  element.value = value;
  return element;
}

function field(label, control, help, required = false) {
  if (!control.id) control.id = "field-" + (++fieldSequence);
  const labelText = node("span", "field-label", label);
  labelText.id = control.id + "-label";
  const title = node("label", "", labelText);
  title.htmlFor = control.id;
  control.setAttribute("aria-labelledby", labelText.id);
  const mark = node("span", "required-mark", " *");
  mark.setAttribute("aria-hidden", "true");
  title.append(mark);
  const hint = help ? node("small", "field-hint", help) : null;
  const feedback = node("small", "field-error");
  feedback.id = control.id + "-error";
  feedback.hidden = true;
  const descriptions = [feedback.id];
  if (hint) {
    hint.id = control.id + "-hint";
    descriptions.unshift(hint.id);
  }
  control.setAttribute("aria-describedby", descriptions.join(" "));
  const wrapper = node("div", "field", title, control, hint, feedback);
  setFieldRequired(wrapper, control, required);
  const clearError = () => {
    control.removeAttribute("aria-invalid");
    feedback.hidden = true;
  };
  control.addEventListener("input", clearError);
  control.addEventListener("change", clearError);
  return wrapper;
}

function setFieldRequired(wrapper, control, required) {
  control.required = required;
  wrapper.querySelector(".required-mark").hidden = !required;
  if (!required) {
    control.removeAttribute("aria-invalid");
    wrapper.querySelector(".field-error").hidden = true;
  }
}

function reportFieldError(control, message) {
  const feedback = control.closest(".field").querySelector(".field-error");
  feedback.textContent = message;
  feedback.hidden = false;
  control.setAttribute("aria-invalid", "true");
  for (let details = control.closest("details"); details; details = details.parentElement.closest("details")) {
    details.open = true;
  }
  control.focus();
  control.scrollIntoView({ block: "nearest" });
}

function checkRequired(container) {
  const missing = [...container.querySelectorAll("[required]")].find(control =>
    !control.disabled && !control.readOnly && !control.closest("[hidden]") && !control.value.trim());
  if (!missing) return true;
  reportFieldError(missing, "请填写或选择此项。");
  return false;
}

function onChange(control, callback, event = "input") {
  control.addEventListener(event, () => callback(control.value));
  return control;
}

function errorBox() {
  const element = node("div", "error");
  element.hidden = true;
  element.setAttribute("role", "alert");
  return element;
}

function showError(el, error) {
  el.textContent = error ? error.message || error : "";
  el.hidden = !error;
}

function toast(message) {
  const el = document.querySelector("#toast");
  el.textContent = message;
  el.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { el.hidden = true; }, 3200);
}

async function api(route, method = "GET", data, signal) {
  const response = await fetch("/api/" + route, {
    method, signal,
    headers: { "X-Local-MCP-Key": sessionKey, "Content-Type": "application/json" },
    body: data === undefined || data instanceof Blob ? data : JSON.stringify(data),
  });
  const result = json(await response.text());
  if (!response.ok) throw new Error(result.error || "请求失败");
  return result;
}

function updateSnapshot(snapshot) {
  state.config = snapshot.config;
  state.windowsCredentials = snapshot.windowsCredentials;
  state.portable = snapshot.portable;
  state.revision = snapshot.revision;
  state.path = snapshot.path;
  document.querySelector("#version").textContent = "v" + snapshot.version;
}

async function save(config) {
  updateSnapshot(await api("catalog", "PUT", { config, revision: state.revision }));
  toast("已保存。若客户端仍显示旧列表，请刷新 MCP。");
}

function heading(title, description, ...actions) {
  return node("div", "hero",
    node("div", "", node("h1", "", title), description && node("p", "", description)),
    actions.length ? node("div", "actions", ...actions) : null);
}

function empty(icon, title, description, ...actions) {
  return node("section", "panel empty",
    node("span", "empty-icon", icon), node("h2", "", title), node("p", "", description),
    node("div", "actions", ...actions));
}

function confirmAction(title, message, accept, destructive = true) {
  if (confirmation.open) return Promise.resolve(false);
  confirmation.querySelector("h2").textContent = title;
  confirmation.querySelector("p").textContent = message;
  const action = confirmation.querySelector("#confirmation-accept");
  action.textContent = accept;
  action.classList.toggle("destructive", destructive);
  confirmation.returnValue = "cancel";
  return new Promise(resolve => {
    confirmation.addEventListener("close", () => resolve(confirmation.returnValue === "accept"), { once: true });
    confirmation.showModal();
  });
}

function entryTitle(entry) {
  return entry.name;
}

function allowNavigation() {
  if (state.toolEditor?.saving) return Promise.resolve(false);
  return state.rawDirty || state.editor?.dirty || state.toolEditor?.dirty
    ? confirmAction("舍弃未保存的更改？", "离开后，这次编辑的内容将丢失。", "舍弃并离开")
    : Promise.resolve(true);
}

async function page(pageName, historyName = "") {
  if (!(await allowNavigation())) return;
  state.page = pageName;
  state.historyName = historyName;
  state.editor = null;
  state.toolEditor = null;
  state.rawDirty = false;
  content.scrollTop = 0;
  render();
}

document.querySelectorAll("[data-page]").forEach(el => {
  el.addEventListener("click", ev => {
    ev.preventDefault();
    if (state.config) void page(el.dataset.page);
  });
});
document.querySelector(".guide-link").addEventListener("click", async event => {
  event.preventDefault();
  if (await allowNavigation()) location.assign("/guide.html");
});

document.querySelector("#settings-button").addEventListener("click", openWorkbenchSettings);

function render() {
  content.dataset.view = state.toolEditor ? "tool-editor" : state.editor ? "editor" : state.page;
  document.querySelector("#breadcrumb").textContent = "工作台 / " + titles[state.page] + (state.toolEditor ? " / 编辑工具" : "");
  document.querySelectorAll("nav [data-page]").forEach(el => {
    if (el.dataset.page === state.page) el.setAttribute("aria-current", "page");
    else el.removeAttribute("aria-current");
  });
  if (state.toolEditor) {
    if (content.firstChild !== state.toolEditor.view) content.replaceChildren(state.toolEditor.view);
    return;
  }
  switch (state.page) {
    case "tools": renderTools(); break;
    case "connections": renderConnections(); break;
    case "flows": renderFlows(); break;
    case "context": renderContext(); break;
    case "stats": renderStats(); break;
    case "history": renderHistory(); break;
    case "mcp-log": renderMCPLog(); break;
    case "sql-log": renderSQLLog(); break;
    case "clients": renderClients(); break;
    case "workspace": renderWorkspace(); break;
    case "advanced": renderAdvanced(); break;
  }
}

function openDialog(title, build, wide = false) {
  dialog.classList.toggle("wide-dialog", wide);
  const heading = node("h2", "", title);
  heading.id = "dialog-title";
  const body = build();
  const footer = body.querySelector(":scope > .dialog-footer");
  const tabs = body.querySelector(":scope > .run-tabs");
  footer?.remove();
  tabs?.remove();
  dialogContent.replaceChildren(node("header", "modal-heading", heading,
    button("×", () => dialog.close(), "small modal-close", "关闭")),
    tabs || "", node("div", "modal-body", body), footer || "");
  if (!dialog.open) dialog.showModal();
  else dialogContent.querySelector(".modal-close").focus();
}

function toolCard(entry, isFlow = false) {
  const type = isFlow ? "flow" : entry.kind;
  const details = [
    isFlow ? entry.steps.length + " 个步骤" : Object.keys(entry.inputs || {}).length + " 个参数",
    (state.config.prompts || []).filter(prompt => prompt.tool === entry.name).length,
    (entry.resources || []).length,
  ].map((value, i) => !i ? value : value ? value + (i === 1 ? " 个模板" : " 个资源") : "").filter(Boolean).join(" · ");
  return node("article", "panel tool-card",
    node("div", "tool-identity", node("h2", "", entryTitle(entry)),
      !isFlow && entry.title?.trim() && node("span", "tool-alias subtle", entry.title.trim()),
      node("span", "tag " + type, kindNames[type])),
    node("div", "tool-details", node("p", "", entry.description), node("small", "caption",
      [details, entry.group, ...(entry.tags || []), entry.localOnly ? "仅本机" : "已发布"].filter(Boolean).join(" · "))),
    node("div", "actions",
      button(isFlow ? "打开编排" : "编辑", () => isFlow ? editFlow(entry) : entry.kind === "mysql" ? editQuery(entry) : editTool(entry), "small"),
      button("试运行", () => tryRun(state.config, entry), "small"),
      button("复制调用名和简介", () => copyMCPReference(entry), "small"),
      !isFlow && button("运行记录", () => page("history", entry.name), "small", entryTitle(entry) + "的运行记录"),
      button("模板与资源", () => editEntryContext(keyForEntry(isFlow), entry.name), "small"),
      button("分组与发布", () => entrySettings(entry, isFlow), "small"),
      isFlow && button("导出包", () => exportWorkflowPack(entry), "small"),
      button("移除", () => removeEntry(entry.name, isFlow), "small danger")));
}

async function removeEntry(name, isFlow) {
  if (!(await confirmAction("移除 " + name + "？", "此入口将从工作台和 MCP 清单中移除。", "移除"))) return;
  const draft = copy(state.config);
  const key = keyForEntry(isFlow);
  draft[key] = draft[key].filter(item => item.name !== name);
  for (const prompt of draft.prompts || []) {
    if (prompt.tool === name) delete prompt.tool;
  }
  try {
    await save(draft);
    render();
  } catch (error) {
    openDialog("无法移除", () => node("p", "error", localError(error)));
  }
}

async function loadSample(event) {
  const control = event.currentTarget;
  const failure = document.querySelector("#sample-error");
  control.disabled = true;
  showError(failure);
  try {
    const snapshot = await api("sample", "POST", { revision: state.revision });
    updateSnapshot(snapshot);
    editFlow(state.config.flows.find(flow => flow.name === snapshot.flow));
    toast("示例已就绪，可点击试运行。");
  } catch (error) {
    showError(failure, localError(error));
  } finally {
    control.disabled = false;
  }
}

function renderTools() {
  const items = state.config.tools;
  const add = () => editTool(null);
  const head = heading("工具库", "",
    button("工具预设", toolPresets), button("AI 查询工具", openAIQueryTools), button("导入工具 JSON", importAgentTool), button("依赖检查", dependenciesDialog),
    button("管理全部模板与资源", () => openContextCatalog("tools")),
    items.length ? button("载入示例", loadSample) : null, button("添加 MySQL 查询", () => editQuery()), button("＋ 添加本地命令", add, "primary"));
  const failure = errorBox();
  failure.id = "sample-error";
  if (!items.length) {
    content.replaceChildren(head, empty("▦", "还没有工具", "添加一个本机程序，或载入内置文本示例体验编排。",
      button("添加第一个本地命令", add, "primary"), button("载入示例", loadSample)), failure);
    return;
  }
  content.replaceChildren(head, ...entrySearch(items, false), failure);
}

function readParams(rows) {
  const entries = Object.create(null);
  for (const row of rows.children) {
    const [name, type, mode, description] = Array.from(row.querySelectorAll(".param-row input, .param-row select"), el => el.value.trim());
    if (!validName.test(name)) throw new Error("参数名需以小写字母开头，可包含数字、下划线或连字符。");
    if (Object.hasOwn(entries, name)) throw new Error("重复参数：" + name);
    entries[name] = { type };
    if (description) entries[name].description = description;
    if (mode !== "required") entries[name].optional = true;
    if (mode === "default") {
      const control = row.querySelector(".param-default input, .param-default select, .param-default textarea");
      try { entries[name].default = toolValue(control.value, type); }
      catch (err) { throw new Error("请检查「" + name + "」的默认值。" + err.message); }
    }
  }
  return entries;
}

function parameterEditor(inputs, options = {}) {
  const rows = node("div");
  const addRow = (name = "", data = { type: "string" }) => {
    const n = input(name, "如 text");
    const t = select(Object.entries(valueTypes), data.type);
    const d = input(data.description, "参数说明");
    const mode = select([["required", "必填"], ["optional", "选填"], ["default", "选填并设默认值"]],
      data.optional ? (Object.hasOwn(data, "default") ? "default" : "optional") : "required");
    const defaultField = node("div", "param-default");
    const row = node("div", "param-card", node("div", "param-row", field("参数名", n, "", true), field("类型", t, "", true),
      field("是否必填", mode), field("说明", d), button("×", () => { row.remove(); options.changed?.(); }, "small danger", "删除参数")), defaultField);
    const showDefault = value => {
      const control = typeof value === "string" && value.includes("\n") && t.value === "string" ? textarea(value) : valueControl(t.value, value);
      defaultField.replaceChildren(field("省略时的默认值", control, t.value === "string" ? "可以留空，表示默认传入空字符串。" : ""));
    };
    const updateMode = () => { defaultField.hidden = mode.value !== "default"; };
    showDefault(data.default);
    updateMode();
    t.addEventListener("input", () => showDefault());
    mode.addEventListener("input", updateMode);
    row.addEventListener("input", () => options.changed?.());
    rows.append(row);
    return n;
  };
  for (const [name, data] of Object.entries(inputs || {})) addRow(name, data);
  return {
    element: node("div", "", rows, button("＋ 添加参数", () => { addRow().focus(); options.changed?.(); }, "small")),
    read: () => readParams(rows),
    add: addRow,
  };
}

function nextAvailableName(base, used) {
  if (!used.has(base)) return base;
  for (let number = 2; ; number++) {
    const suffix = "_" + number;
    const name = base.slice(0, 64 - suffix.length) + suffix;
    if (!used.has(name)) return name;
  }
}

function checkIdentity(name, description) {
  if (!validToolName.test(name)) throw new Error("名称格式有误。" + toolNameHelp);
  if (!description.trim()) throw new Error("请输入工具或工作流说明。");
}

function withEntry(key, entry, previous) {
  const config = copy(state.config);
  const list = config[key];
  const renamed = key === "tools" && previous && previous !== entry.name;
  if (renamed) {
    if ([...list, ...config.flows].some(item => item.name === entry.name)) {
      throw new Error("调用名已存在，请换一个名称。");
    }
    for (const flow of config.flows) {
      for (const step of flow.steps) {
        if (step.tool === previous) step.tool = entry.name;
      }
    }
    for (const prompt of config.prompts || []) {
      if (prompt.tool === previous) prompt.tool = entry.name;
    }
  }
  const position = list.findIndex(item => item.name === previous);
  if (position >= 0) {
    const { resources, group, tags, localOnly, title, saveDetails, aiColumns } = list[position];
    list[position] = { resources, group, tags, localOnly, title, saveDetails, aiColumns, ...entry };
  }
  else list.push(entry);
  return config;
}

function openToolEditor(build, dirty = false) {
  const back = state.toolEditor?.back || (state.page === "connections" ? "connections" : "tools");
  if (dialog.open) dialog.close();
  state.page = "tools";
  state.toolEditor = { dirty, back, saving: false };
  state.toolEditor.view = build(state.toolEditor);
  render();
  state.toolEditor.view.querySelector("h1").focus();
}

function toolEditorLayout(title, editor, body, footer) {
  const header = heading(title, "", button("返回", () => page(editor.back), "small"));
  header.querySelector("h1").tabIndex = -1;
  return node("section", "tool-editor-page", header, node("div", "tool-editor-scroll", body),
    node("div", "tool-editor-footer", ...footer));
}

function editTool(original, preset) {
  openToolEditor(editor => {
    const source = original || preset || {};
    const name = input(source.name, "如 normalize_text");
    const alias = input(source.title, "如 文本整理");
    const description = input(source.description, "如 整理文本中的空白");
    const type = select(commandModes, source.shell || source.kind || state.preferences?.defaultMode || "cli");
    const target = input(source.target);
    const targetField = field("", target, " ");
    const args = textarea((source.args || []).join("\n"), "如 --version");
    const runtime = input(source.runtime, "默认从 PATH 查找");
    const runtimeField = field("解释器路径", runtime);
    const command = textarea(source.command || "", "输入要执行的 Shell 命令", 5, "code");
    const commandField = field("最终命令（可编辑）", command, "支持对应 Shell 的内置命令与管道。要传入 MCP 参数，可使用下方的标准输入模板。", true);
    const targetPicker = executablePicker(target, () => target.value || (shellModes.includes(type.value) ? type.value : ""));
    const runtimePicker = executablePicker(runtime, () => runtime.value || (type.value === "jar" ? "java" : "python"));
    targetField.append(targetPicker);
    runtimeField.append(runtimePicker);
    const launchHelp = {
      cli: ["可执行程序", "如 whoami.exe 或 C:\\Tools\\tool.exe", "已在 PATH 中的程序可只填名称。其他程序请填完整路径。"],
      python: ["Python 脚本路径", "如 C:\\Tools\\script.py", "会用 Python 启动此脚本。脚本相对路径以配置文件目录为起点。"],
      jar: ["JAR 文件路径", "如 C:\\Tools\\tool.jar", "会用 Java 的 -jar 参数启动。JAR 相对路径以配置文件目录为起点。"],
    };
    const argJSON = textarea(pretty(source.args || []), "[]", 3, "code");
    const exactArgs = input("", "", "checkbox");
    const hasMultiline = (source.args || []).some(line => /[\r\n]/.test(line) || !line.trim());
    exactArgs.checked = hasMultiline;
    const argField = field("命令行参数", args, "每行一个参数。用 {{input.参数名}} 引用调用时提供的值。");
    const exactField = field("参数数组 JSON", argJSON, "用于空参数、参数内换行和其他需要逐字保留的参数。");
    const exactToggle = node("label", "actions", exactArgs, "使用参数数组 JSON");
    function syncType() {
      const shell = shellModes.includes(type.value);
      const [label, placeholder, hint] = shell
        ? ["Shell 路径（可选）", "自动查找 " + type.value, "留空使用本机搜索结果，也可选择安装路径。"]
        : launchHelp[type.value];
      runtimeField.hidden = type.value !== "python" && type.value !== "jar";
      runtime.placeholder = type.value === "jar" ? "默认使用 PATH 中的 java" : "默认使用 PATH 中的 python";
      targetPicker.hidden = !shell && type.value !== "cli";
      targetField.querySelector(".field-label").textContent = label;
      setFieldRequired(targetField, target, !shell);
      targetField.querySelector("small").textContent = hint;
      target.placeholder = placeholder;
      commandField.hidden = !shell;
      argField.hidden = shell || exactArgs.checked;
      exactToggle.hidden = shell;
      exactField.hidden = shell || !exactArgs.checked;
    }
    let previousType = type.value;
    type.addEventListener("change", () => {
      if (shellModes.includes(previousType) || shellModes.includes(type.value)) target.value = "";
      previousType = type.value;
      syncType();
    });
    exactArgs.addEventListener("change", () => {
      if (exactArgs.checked) argJSON.value = pretty(args.value.split(/\r?\n/).filter(line => line.trim()));
      else {
        try {
          const values = json(argJSON.value);
          if (!Array.isArray(values) || values.some(value => typeof value !== "string" || !value.trim() || /[\r\n]/.test(value))) {
            throw new Error("请保留参数数组 JSON 来编辑空参数或包含换行的参数。");
          }
          args.value = values.join("\n");
        } catch (err) {
          exactArgs.checked = true;
          toast(err.message);
        }
      }
      syncType();
    });
    syncType();
    const cwd = input(source.cwd, "默认使用配置文件所在目录");
    const stdin = textarea(source.stdin || "", "{{input.text}}");
    const timeout = input(source.timeoutSeconds || "", "默认 30", "number");
    const encoding = select(outputEncodings, source.encoding ?? (original || preset ? "" : state.preferences?.encoding || ""));
    const parameters = parameterEditor(source.inputs, { changed: () => mark() });
    const advanced = node("details", "", node("summary", "", "高级选项"),
      node("div", "form-stack",
        runtimeField,
        field("工作目录", cwd),
        field("标准输入模板 stdin", stdin, "适用于从标准输入读取文本或数据的程序。"),
        node("div", "grid-two", field("超时秒数", timeout),
          field("输出编码", encoding, "旧程序输出乱码时，可指定 GBK、GB18030 或 UTF-16。")),
        exactToggle,
        exactField));
    advanced.open = hasMultiline;
    const error = errorBox();
    const build = (requireIdentity = true) => {
      const toolName = name.value.trim();
      if (requireIdentity) checkIdentity(toolName, description.value);
      const shell = shellModes.includes(type.value);
      if (requireIdentity && !shell && !target.value.trim()) throw new Error("请输入本机程序或脚本路径。");
      if (requireIdentity && shell && !command.value.trim()) throw new Error("请输入要执行的 Shell 命令。");
      const argumentList = shell ? [] : exactArgs.checked ? json(argJSON.value) : args.value.split(/\r?\n/).filter(line => line.trim());
      if (!Array.isArray(argumentList) || argumentList.some(value => typeof value !== "string")) throw new Error("命令行参数需为字符串数组。");
      const tool = { name: requireIdentity ? toolName : "command_preview",
        description: requireIdentity ? description.value.trim() : "命令预览",
        title: alias.value.trim(),
        kind: shell ? "cli" : type.value,
        target: target.value.trim(), args: argumentList, inputs: parameters.read() };
      if (shell) Object.assign(tool, { shell: type.value, command: command.value });
      if (type.value === "python" || type.value === "jar") {
        if (runtime.value.trim()) tool.runtime = runtime.value.trim();
      }
      if (cwd.value.trim()) tool.cwd = cwd.value.trim();
      if (stdin.value) tool.stdin = stdin.value;
      if (timeout.value) tool.timeoutSeconds = Number(timeout.value);
      if (encoding.value) tool.encoding = encoding.value;
      if (!original && preset) {
        for (const key of ["localOnly", "group", "tags", "resources"]) {
          if (preset[key] !== undefined) tool[key] = preset[key];
        }
      }
      return tool;
    };
    const preview = commandPreviewPane();
    const refresh = () => preview.queue(() => build(false));
    const check = button("检查启动配置", () => preview.queue(() => build(false), undefined, true));
    const trial = button("试运行", () => {
      if (!checkRequired(form)) return;
      showError(error);
      try {
        const tool = build();
        const config = withEntry("tools", tool, original?.name);
        tryRun(config, tool, null, null, { draft: true });
      } catch (err) {
        showError(error, localError(err));
      }
    });
    const submit = button("保存工具", async () => {
      if (!checkRequired(form)) return;
      editor.saving = submit.disabled = trial.disabled = form.inert = true;
      showError(error);
      try {
        await save(withEntry("tools", build(), original?.name));
        editor.dirty = editor.saving = false;
        await page(editor.back);
      } catch (err) {
        showError(error, localError(err));
      } finally {
        editor.saving = submit.disabled = trial.disabled = form.inert = false;
      }
    }, "primary");
    const form = node("div", "form-stack panel panel-pad",
      node("div", "grid-two", field("MCP 调用名", name, toolNameHelp, true),
        field("别名", alias, "选填，显示在工具名称旁，支持中文。")),
      field("工具说明", description, "", true), field("启动方式", type, "", true), targetField, commandField, argField,
      node("div", "", node("h3", "", "MCP 入参"), parameters.element),
      advanced,
      preset?.localOnly && node("p", "caption", "此草稿保存后仅本机可用，可在分组与发布中修改。"));
    function mark() {
      editor.dirty = true;
      refresh();
    }
    form.addEventListener("input", mark);
    form.addEventListener("change", mark);
    refresh();
    return toolEditorLayout(original ? "编辑本地命令" : "添加本地命令", editor,
      node("div", "command-layout", form, preview.element), [error, check, trial, submit]);
  }, Boolean(preset));
}

function localError(error) {
  const text = error.message || String(error);
  if (text.includes("display title must be a single line")) return "别名限一行，最多 80 个字符。";
  if (text.includes("workflow output field")) return "请检查「最终输出」的字段名称和来源。\n" + text;
  if (text.includes("free-form shell requires fixed")) return "请输入固定的 Shell 命令。MCP 参数可通过标准输入模板传递。";
  if (text.includes("CMD accepts a single")) return "CMD 自由命令仅支持一行。多行命令可使用 PowerShell。";
  if (text.includes("invalid or duplicate name")) return "名称格式无效或已存在。请检查工具名或步骤 ID。\n" + text;
  if (text.includes("reference must point to a previous step")) return "引用只能指向排在当前步骤之前的步骤。\n" + text;
  if (text.includes("unknown registered tool")) return "此工具仍被工作流引用，或引用的工具已不存在。\n" + text;
  if (text.includes("missing mapping")) return "请为步骤的每个必填参数选择来源。\n" + text;
  if (text.includes("workflow variable")) return "请检查变量名和绑定的值类型。\n" + text;
  if (text.includes("loop items must be a JSON array")) return "请给循环提供一个有效的 JSON 数组。\n" + text;
  if (text.includes("unknown or duplicate attached resource")) return "资源仍被工具或工作流使用。请解除关联后再移除。\n" + text;
  return text;
}

function toolValue(value, type) {
  if (type === "string") return value;
  if (type === "boolean") return value === "true";
  if (!value.trim()) throw new Error("请填写数值。");
  const parsed = json(value.trim());
  const rawNum = typeof JSON.isRawJSON === "function" && JSON.isRawJSON(parsed);
  if ((!rawNum && (typeof parsed !== "number" || !Number.isFinite(parsed))) ||
    (type === "integer" && !/^-?(?:0|[1-9][0-9]*)$/.test(value.trim()))) {
    throw new Error(type === "integer" ? "请输入整数。" : "请输入数字。");
  }
  return parsed;
}

function valueControl(type, value, optional = false) {
  if (type === "boolean") {
    const choices = [["false", "否"], ["true", "是"]];
    if (optional) choices.unshift(["", "请选择"]);
    return select(choices, String(value ?? (optional ? "" : false)));
  }
  if (typeof JSON.isRawJSON === "function" && JSON.isRawJSON(value)) return input(JSON.stringify(value), "设置数值");
  return input(value ?? "", type === "string" ? "输入文本" : "设置数值");
}

function showRunResult(element, data, name) {
  const { result, elapsedMs } = data;
  const failed = Boolean(result.error) || (Number.isInteger(result.exitCode) && result.exitCode !== 0);
  const timing = [];
  if (Number.isFinite(elapsedMs)) timing.push(elapsedMs + " ms");
  if (Number.isInteger(result.exitCode) && result.exitCode >= 0) timing.push("退出码 " + result.exitCode);
  const heading = node("div", failed ? "error run-summary" : "notice run-summary",
    node("strong", "", failed ? "执行失败" : "执行成功"),
    timing.length ? node("span", "", timing.join(" · ")) : null);
  heading.setAttribute("role", "status");
  const output = (title, value, filename) => value && node("section", "run-output",
    node("div", "output-heading", node("h3", "", title), node("div", "actions",
      button("复制" + title, () => copyCommandText(value, title), "small"),
      filename && button("下载输出", () => downloadText(filename, value), "small"))),
    node("pre", "", value));
  const stdout = output("标准输出", result.stdout, name + ".txt");
  const stderr = output("标准错误", result.stderr);
  element.replaceChildren(node("div", "form-stack", heading,
    result.error && node("p", "", result.error),
    ...(failed ? [stderr, stdout] : [stdout, stderr]),
    !result.stdout && !result.stderr && !result.error && node("p", "caption", "本次运行没有输出。"),
    result.completedSteps?.length ? node("p", "", "已完成 " + result.completedSteps.join(" → ")) : null,
    result.skippedSteps?.length ? node("p", "", "条件跳过 " + result.skippedSteps.join("、")) : null,
    result.failedStep && node("p", "error", "失败步骤 " + result.failedStep),
    result.truncated && node("p", "notice", "输出已截断。")));
}

function tryRun(config, entry, locate, onTrace, options = {}) {
  const isFlow = Array.isArray(entry.steps);
  openDialog("试运行 " + entryTitle(entry), () => {
    const controls = Object.entries(entry.inputs || {}).map(([name, param]) => {
      const saved = options.arguments;
      const value = saved ? (Object.hasOwn(saved, name) ? saved[name] : undefined)
        : entry.example?.[name] ?? (entry.name === "text_pipeline" && name === "text" ? "你好   local MCP" : undefined);
      const control = param.type === "string" && (typeof value === "string" && value.includes("\n")) ? textarea(value, "", 5) : valueControl(param.type, value, param.optional);
      const include = param.optional ? input("", "", "checkbox") : null;
      if (include) {
        include.checked = value !== undefined;
        control.addEventListener("input", () => { include.checked = control.value !== ""; });
        include.addEventListener("input", () => {
          if (include.checked && param.type === "boolean" && control.value === "") control.value = "false";
        });
      }
      return [name, param, control, include];
    });
    const error = errorBox();
    const csv = controls.find(([name, param]) => name === "statement" && param.type === "string");
    const file = csv && input("", "", "file");
    if (file) {
      file.accept = ".csv,text/csv";
      file.addEventListener("change", async () => {
        try {
          const selected = file.files[0];
          if (!selected) return;
          if (selected.size > 32768) throw new Error("CSV 不能超过 32 KiB。");
          csv[2].value = await selected.text();
          if (csv[3]) csv[3].checked = true;
          refresh();
          showError(error);
        } catch (err) {
          showError(error, err);
        }
      });
    }
    const result = node("div", "form-stack");
    const steps = node("div", "form-stack");
    const detail = node("div", "form-stack");
    const resultPane = node("section", "form-stack", result, detail);
    const readArgs = () => Object.fromEntries(controls.filter(([, , , include]) => !include || include.checked)
      .map(([name, param, ctrl]) => [name, toolValue(ctrl.value, param.type)]));
    const preview = !isFlow && entry.kind !== "mysql" ? commandPreviewPane() : null;
    const override = entry.shell ? textarea(entry.command, "", 4, "code") : null;
    const toolForRun = () => override ? { ...entry, command: override.value } : entry;
    const refresh = () => preview?.queue(toolForRun, readArgs);
    const sideBySide = preview && (controls.length > 0 || override);
    const inputPane = node("section", sideBySide ? "command-layout" : "form-stack",
      node("div", "form-stack", file && field("从 CSV 文件读取对账单", file),
        options.notice && node("p", "notice", options.notice),
        options.draft && node("p", "caption", "正在试运行未保存的草稿。"),
        ...controls.map(([name, param, control, include]) => {
          const hint = [param.description, include ? (Object.hasOwn(param, "default")
            ? "省略时使用默认值 " + JSON.stringify(param.default) + "。" : "取消勾选即省略。")
            : param.type === "string" && "留空时传入空字符串。"].filter(Boolean).join(" ");
          return node("div", "run-parameter", field(name, control, hint, !include),
            include && node("label", "check-label", include, " 传入 " + name + "（填写后自动勾选）"));
        }),
        override && field("本次运行的最终命令", override, "可临时修改，修改只用于这次试运行。", true),
        !controls.length && !override && node("p", "caption", "此工具无需输入参数。"), error),
      preview?.element);
    inputPane.addEventListener("input", refresh);
    inputPane.addEventListener("change", refresh);
    refresh();

    const tabs = node("div", "run-tabs");
    tabs.setAttribute("role", "tablist");
    const tabControls = [
      [button("参数与命令", () => selectTab(0), "small"), inputPane],
      [button("运行结果", () => selectTab(1), "small"), resultPane],
    ];
    for (const [tab, pane] of tabControls) {
      tab.id = "run-tab-" + (++fieldSequence);
      pane.id = "run-pane-" + fieldSequence;
      tab.setAttribute("role", "tab");
      tab.setAttribute("aria-controls", pane.id);
      pane.setAttribute("role", "tabpanel");
      pane.setAttribute("aria-labelledby", tab.id);
      tabs.append(tab);
    }
    function selectTab(index, focus = false) {
      tabControls.forEach(([tab, pane], position) => {
        const selected = index === position;
        tab.setAttribute("aria-selected", String(selected));
        tab.tabIndex = selected ? 0 : -1;
        pane.hidden = !selected;
        if (selected && focus) tab.focus();
      });
      const area = tabs.nextElementSibling;
      if (area) area.scrollTop = 0;
    }
    tabs.addEventListener("keydown", event => {
      const current = tabControls.findIndex(([tab]) => tab === event.target);
      if (current < 0 || !["ArrowLeft", "ArrowRight", "Home", "End"].includes(event.key)) return;
      event.preventDefault();
      selectTab(event.key === "Home" ? 0 : event.key === "End" ? 1 : 1 - current, true);
    });
    result.append(node("p", "caption", "执行后，输出、错误和耗时会显示在这里。"));
    selectTab(0);
    let controller;
    const stop = button("停止试运行", () => controller?.abort(), "small");
    stop.hidden = true;
    const run = button("执行", async () => {
      showError(error);
      let args, draft = config;
      try {
        args = Object.create(null);
        for (const [name, param, ctrl, include] of controls) {
          if (include && !include.checked) continue;
          try {
            args[name] = toolValue(ctrl.value, param.type);
          } catch {
            selectTab(0);
            reportFieldError(ctrl, param.type === "integer" ? "请填写整数。" : "请填写数字。");
            return;
          }
        }
        if (override && !override.value.trim()) {
          selectTab(0);
          reportFieldError(override, "请输入本次要执行的 Shell 命令。");
          return;
        }
        if (override) {
          draft = { ...config, tools: config.tools.map(tool => tool.name === entry.name ? toolForRun() : tool) };
        }
      } catch (err) {
        selectTab(0, true);
        showError(error, localError(err));
        return;
      }
      run.disabled = true;
      stop.hidden = false;
      run.textContent = "运行中…";
      result.replaceChildren(node("p", "notice", "正在执行…"));
      steps.replaceChildren();
      detail.replaceChildren();
      selectTab(1, true);
      controller = new AbortController();
      const cancel = () => controller?.abort();
      dialog.addEventListener("close", cancel, { once: true });
      try {
        let data;
        if (isFlow) {
          options.onArguments?.(args);
          detail.append(node("h3", "", "逐步调试"), steps);
          onTrace?.(null);
          data = await streamDebug(draft, entry.name, args, step => {
            steps.append(traceStep(step, locate, step.status === "success" ? options.nextStep?.(step.id) : null));
            onTrace?.(step);
          }, controller.signal);
        } else {
          data = await api("run", "POST", { config: draft, name: entry.name, arguments: args }, controller.signal);
        }
        showRunResult(result, data, entry.name);
      } catch (err) {
        result.replaceChildren(node("p", "error", err.name === "AbortError" ? "试运行已取消。" : localError(err)));
      } finally {
        dialog.removeEventListener("close", cancel);
        controller = null;
        stop.hidden = true;
        run.disabled = false;
        run.textContent = "再次执行";
      }
    }, "primary");
    return node("div", "form-stack", tabs, inputPane, resultPane, node("div", "dialog-footer", stop, run));
  }, Boolean(!isFlow && entry.kind !== "mysql"));
}

function renderFlows() {
  if (state.editor) {
    renderFlowEditor();
    return;
  }
  const flows = state.config.flows;
  const create = () => editFlow(null);
  const head = heading("可视化编排", "把多个步骤编成一个工具。保存后，MCP 客户端可以用工作流标识调用整个流程。",
    button("导入工作流包", workflowPacks),
    button("AI 提示词与 JSON 导入", () => importAgentWorkflow(), "small"),
    button("管理全部模板与资源", () => openContextCatalog("flows")), button("＋ 新建工作流", create, "primary"));
  if (!flows.length) {
    content.replaceChildren(head, empty("⌘", "还没有工作流", "将工具按顺序编排，再设置工作流的输入和输出。",
      button("新建工作流", create, "primary")));
    return;
  }
  content.replaceChildren(head, ...entrySearch(flows, true));
}

function editFlow(original, preset) {
  if (dialog.open) dialog.close();
  state.page = "flows";
  state.editor = {
    before: original?.name,
    flow: copy(preset || original || { name: "", description: "", inputs: {}, steps: [] }),
    selected: 0, dirty: Boolean(preset), mode: "blocks",
  };
  render();
}

function renderFlowEditor() {
  const editor = state.editor;
  const flow = editor.flow;
  const name = input(flow.name, "如 Query.PersonRoles");
  name.readOnly = Boolean(editor.before);
  const usedNames = () => new Set([...state.config.tools, ...state.config.flows]
    .map(entry => entry.name).filter(key => key !== editor.before));
  const description = input(flow.description, "说明工作流的用途");
  const timeout = input(flow.timeoutSeconds || "", "默认 120", "number");
  const example = textarea(flow.example ? pretty(flow.example) : "", '{"text":"示例文本"}', 3, "code");
  const trace = new Map();
  let lastArguments;
  const mark = () => {
    editor.dirty = true;
    stack.querySelectorAll(".block-row").forEach((row, index) => {
      row.querySelector(".block-data").textContent = blockData(flow.steps[index]);
    });
  };
  const params = parameterEditor(flow.inputs, { changed: mark });
  const errors = errorBox();
  function exposeInput(key, param) {
    try {
      const inputs = params.read();
      const existing = inputs[key];
      const compatibleType = existing?.type === param.type || (param.type === "number" && existing?.type === "integer");
      if (compatibleType && (param.optional || !existing.optional || Object.hasOwn(existing, "default"))) {
        flow.inputs = inputs;
        showError(errors);
        return key;
      }
      const available = nextAvailableName(key, new Set(Object.keys(inputs)));
      params.add(available, param);
      flow.inputs = params.read();
      showError(errors);
      return available;
    } catch (err) {
      showError(errors, err);
      metadata.open = inputSettings.open = true;
      return "";
    }
  }
  const toolOptions = state.config.tools.map(tool => [tool.name, tool.name + " · " + kindNames[tool.kind]]);
  const getTool = step => state.config.tools.find(tool => tool.name === step.tool);
  const canvas = node("div", "canvas");
  canvas.setAttribute("aria-label", "工作流步骤");
  const inspector = node("section", "panel inspector form-stack");
  const stack = node("div", "block-stack");
  stack.setAttribute("aria-label", "积木执行顺序");
  const palette = node("aside", "panel block-palette");
  const flowView = node("div", "flow-view");


  function update() {
    flow.name = name.value.trim();
    flow.description = description.value.trim();
    flow.inputs = params.read();
    if (timeout.value) flow.timeoutSeconds = Number(timeout.value);
    else delete flow.timeoutSeconds;
  }

  function refreshInspector() {
    try {
      update();
      showError(errors);
      drawInspector();
    } catch (err) {
      showError(errors, err);
    }
  }
  [name, description, timeout, example].forEach(control => control.addEventListener("input", mark));
  params.element.addEventListener("change", refreshInspector);

  function choose(index) {
    editor.selected = index;
    drawFlow();
    refreshInspector();
  }

  function reorder(from, to) {
    if (from === to || from < 0 || to < 0 || from >= flow.steps.length || to >= flow.steps.length) return;
    flow.steps.splice(to, 0, flow.steps.splice(from, 1)[0]);
    mark();
    choose(to);
  }

  function drawCanvas() {
    const surface = node("div", "canvas-surface");
    const svg = (kind, attributes = {}) => {
      const el = document.createElementNS("http://www.w3.org/2000/svg", kind);
      for (const [key, value] of Object.entries(attributes)) el.setAttribute(key, value);
      return el;
    };
    const wires = svg("svg", { "class": "canvas-wires", "aria-hidden": "true" });
    const marker = svg("marker", { id: "canvas-arrow", markerWidth: 8, markerHeight: 8,
      refX: 7, refY: 4, orient: "auto", markerUnits: "userSpaceOnUse" });
    marker.append(svg("path", { d: "M 0 0 L 8 4 L 0 8 z", fill: "#67907c" }));
    const defs = svg("defs");
    defs.append(marker);
    wires.append(defs);
    const edges = svg("g");
    wires.append(edges);
    const start = node("div", "start-node canvas-terminal", "输入");
    const end = node("div", "end-node canvas-terminal", "返回结果");
    const cards = [];
    surface.append(wires, start, end);
    const offset = (element, x, y) => {
      element.style.left = x + "px";
      element.style.top = y + "px";
    };
    offset(start, 32, 22);
    offset(end, 32, 122 + flow.steps.length * 104);
    const positions = flow.steps.map((step, index) => ({ ...(step.position || { x: 32, y: 82 + index * 104 }) }));
    const port = (el, side) => [el.offsetLeft + el.offsetWidth / 2, el.offsetTop + (side === "out" ? el.offsetHeight : 0)];
    function drawWires() {
      const nodes = [start, ...cards, end];
      edges.replaceChildren();
      for (let i = 1; i < nodes.length; i++) {
        const [x1, y1] = port(nodes[i - 1], "out");
        const [x2, y2] = port(nodes[i], "in");
        const curve = Math.max(28, Math.abs(y2 - y1) * .45);
        edges.append(svg("path", { class: "sequence-wire", "marker-end": "url(#canvas-arrow)",
          d: `M ${x1} ${y1} C ${x1} ${y1 + curve}, ${x2} ${y2 - curve}, ${x2} ${y2}` }));
      }
      flow.steps.forEach((step, index) => {
        const source = flow.steps.findIndex(item => item.id === step.when?.step);
        if (source === -1) return;
        const a = cards[source], b = cards[index];
        const x1 = a.offsetLeft + a.offsetWidth, y1 = a.offsetTop + a.offsetHeight / 2;
        const x2 = b.offsetLeft + b.offsetWidth, y2 = b.offsetTop + b.offsetHeight / 2;
        const bend = Math.max(x1, x2) + 50;
        edges.append(svg("path", { class: "gate-wire", d: `M ${x1} ${y1} C ${bend} ${y1}, ${bend} ${y2}, ${x2} ${y2}` }));
      });
    }
    function sizeSurface() {
      surface.style.width = Math.max(canvas.clientWidth, ...positions.map(p => p.x + 310)) + "px";
      surface.style.height = Math.max(390, end.offsetTop + 65, ...positions.map(p => p.y + 115)) + "px";
    }
    let activeDrag = null;
    flow.steps.forEach((step, index) => {
      const handle = node("span", "drag-handle", "⠿");
      handle.title = "拖动节点位置";
      handle.setAttribute("aria-hidden", "true");
      const title = button("", () => choose(index));
      title.className = "step-select";
      title.setAttribute("aria-pressed", String(index === editor.selected));
      title.append(node("strong", "", blockTitle(step)),
        node("small", "", (index + 1) + " · " + step.id + (step.when ? " · 条件执行" : "")));
      const up = button("↑", () => reorder(index, index - 1), "small", "上移 " + step.id);
      const down = button("↓", () => reorder(index, index + 1), "small", "下移 " + step.id);
      up.disabled = index === 0;
      down.disabled = index === flow.steps.length - 1;
      const row = node("div", "step-node" + (index === editor.selected ? " selected" : "") +
        " " + blockKind(step) + "-node", handle, title, up, down);
      const position = positions[index];
      offset(row, position.x, position.y);
      cards.push(row);
      surface.append(row);
      handle.addEventListener("pointerdown", ev => {
        if (ev.button !== 0 || activeDrag) return;
        ev.preventDefault();
        handle.setPointerCapture(ev.pointerId);
        activeDrag = { id: ev.pointerId, x: ev.clientX + canvas.scrollLeft - position.x,
          y: ev.clientY + canvas.scrollTop - position.y };
        editor.selected = index;
        cards.forEach((card, i) => {
          card.classList.toggle("selected", i === index);
          card.querySelector(".step-select").setAttribute("aria-pressed", String(i === index));
        });
        row.classList.add("moving");
        refreshInspector();
      });
      handle.addEventListener("pointermove", ev => {
        if (activeDrag?.id !== ev.pointerId || !handle.hasPointerCapture(ev.pointerId)) return;
        const x = Math.min(10000, Math.max(0, Math.round(ev.clientX + canvas.scrollLeft - activeDrag.x)));
        const y = Math.min(10000, Math.max(0, Math.round(ev.clientY + canvas.scrollTop - activeDrag.y)));
        if (position.x === x && position.y === y) return;
        Object.assign(position, { x, y });
        offset(row, x, y);
        step.position = { x, y };
        mark();
        sizeSurface();
        drawWires();
      });
      handle.addEventListener("lostpointercapture", () => {
        activeDrag = null;
        row.classList.remove("moving");
      });
    });
    const { scrollLeft, scrollTop } = canvas;
    canvas.replaceChildren(surface);
    sizeSurface();
    drawWires();
    canvas.scrollTo(scrollLeft, scrollTop);
  }

  function drawInspector() {
    const step = flow.steps[editor.selected];
    if (!step) {
      inspector.replaceChildren(node("h2", "", "步骤设置"), node("p", "", "添加步骤后，可在这里为它的参数选择数据来源。"));
      return;
    }
    const tool = getTool(step);
    const stepName = input(step.id);
    const renameError = errorBox();
    stepName.addEventListener("change", () => {
      const next = stepName.value.trim();
      if (next === step.id) return;
      if (!validName.test(next) || flow.steps.some(item => item.id === next)) {
        showError(renameError, "步骤 ID 格式无效或已存在。");
        stepName.value = step.id;
        return;
      }
      for (const binding of [...flow.steps.flatMap(stepReferences), ...(flow.output || []).map(field => field.from)]) {
        if (binding?.step === step.id) binding.step = next;
      }
      step.id = next;
      mark();
      drawFlow();
      drawInspector();
    });
    let settings;
    if (step.condition) {
      settings = conditionFields(flow, editor.selected, step, mark, () => { drawFlow(); drawInspector(); });
    } else if (step.assign) {
      settings = assignmentFields(flow, editor.selected, step, mark, () => { drawFlow(); drawInspector(); });
    } else {
      step.with ||= {};
      const bindings = Object.entries(tool?.inputs || {}).filter(([key]) => key !== step.loop?.input).map(([key, param]) =>
        bindingEditor(flow, editor.selected, step, key, param, mark, trace, exposeInput, () => runWorkflow(editor.selected + 1)));
      settings = node("div", "form-stack", node("p", "", tool?.description),
        step.loop && loopFields(flow, editor.selected, step, tool, mark, () => { drawFlow(); drawInspector(); }),
        gateFields(flow, editor.selected, step, () => { mark(); drawFlow(); }),
        node("h3", "", "参数绑定"), ...(bindings.length ? bindings : [node("p", "", "这个工具没有必填参数。")]));
    }
    const remove = button("移除此步骤", async () => {
      const usedByStep = flow.steps.some(item => stepReferences(item).some(binding => binding?.step === step.id));
      const usedByOutput = (flow.output || []).some(field => field.from?.step === step.id);
      if ((usedByStep || usedByOutput) && !(await confirmAction("移除这块积木？", "后续步骤或最终输出仍引用它，移除后需要重新绑定。", "移除积木"))) return;
      flow.steps.splice(editor.selected, 1);
      mark();
      choose(Math.max(0, Math.min(editor.selected, flow.steps.length - 1)));
    }, "small danger");
    const heading = node("div", "panel-head", node("h2", "", "步骤设置"), remove);
    const identity = node("details", "step-identity", node("summary", "", "步骤 ID"), field("步骤 ID", stepName, "", true), renameError);
    const tryStep = button("试运行到此步", () => runWorkflow(editor.selected + 1), "small");
    inspector.replaceChildren(heading, node("strong", "inspector-title", blockTitle(step)), tryStep, settings, identity);
  }

  const loopTool = state.config.tools.find(tool => Object.keys(tool.inputs || {}).length);
  const blockMIME = "application/x-local-mcp-block";
  const picker = select([[":tool", "选择工具"], ...toolOptions], ":tool");
  picker.setAttribute("aria-label", "选择工具积木");
  const modes = ["blocks", "canvas"];
  const blocksMode = button("积木", () => setMode("blocks"), "small");
  const canvasMode = button("自由画布", () => setMode("canvas"), "small");

  function setMode(mode) {
    editor.mode = mode;
    drawFlow();
  }

  function drawFlow() {
    modes.forEach((mode, index) => [blocksMode, canvasMode][index].setAttribute("aria-pressed", String(editor.mode === mode)));
    arrange.hidden = editor.mode !== "canvas";
    const surface = editor.mode === "canvas" ? canvas : stack;
    if (flowView.firstChild !== surface) flowView.replaceChildren(surface);
    if (editor.mode === "canvas") drawCanvas();
    else drawBlocks();
    updatePalette();
  }

  function addBlock(type, index = flow.steps.length) {
    if (!type || type === ":tool") return;
    if (flow.steps.length >= 32) {
      showError(errors, "一个工作流最多放 32 块积木。");
      return;
    }
    if (type === ":loop" && !loopTool) {
      showError(errors, "请先注册至少一个带入参的工具，再加入循环。");
      return;
    }
    if (type === ":assign" && !Object.keys(flow.variables || {}).length) {
      editVariables(flow, mark, () => addBlock(type, index));
      return;
    }
    let number = 1;
    while (flow.steps.some(step => step.id === "step_" + number)) number++;
    const step = { id: "step_" + number };
    switch (type) {
      case ":condition":
        step.condition = { type: "number", op: "eq" };
        break;
      case ":assign":
        step.assign = { variable: Object.keys(flow.variables)[0] };
        break;
      case ":loop":
        step.tool = loopTool.name;
        step.with = {};
        step.loop = { input: Object.keys(loopTool.inputs)[0], items: [] };
        break;
      default:
        if (!state.config.tools.some(tool => tool.name === type)) return;
        step.tool = type;
        step.with = {};
    }
    flow.steps.splice(index, 0, step);
    mark();
    choose(index);
    stack.querySelector(".block-row.selected")?.scrollIntoView({ block: "nearest" });
  }

  function makeDraggable(element, data) {
    element.draggable = true;
    element.addEventListener("dragstart", event => {
      const target = data();
      if (!target) { event.preventDefault(); return; }
      event.dataTransfer.effectAllowed = target.startsWith("move:") ? "move" : "copy";
      event.dataTransfer.setData(blockMIME, target);
      stack.classList.add("dragging-block");
    });
    element.addEventListener("dragend", () => stack.classList.remove("dragging-block"));
  }

  function dropAt(element, index) {
    element.addEventListener("dragover", event => {
      if (!event.dataTransfer.types.includes(blockMIME)) return;
      event.preventDefault();
      event.dataTransfer.dropEffect = event.dataTransfer.effectAllowed === "move" ? "move" : "copy";
      element.classList.add("drop-target");
    });
    element.addEventListener("dragleave", () => element.classList.remove("drop-target"));
    element.addEventListener("drop", event => {
      const payload = event.dataTransfer.getData(blockMIME);
      if (!payload) return;
      event.preventDefault();
      event.stopPropagation();
      element.classList.remove("drop-target");
      stack.classList.remove("dragging-block");
      if (payload.startsWith("add:")) {
        addBlock(payload.slice(4), index);
      } else if (payload.startsWith("move:")) {
        const from = flow.steps.findIndex(item => item.id === payload.slice(5));
        if (from >= 0) reorder(from, index > from ? index - 1 : index);
      }
    });
  }

  function drawBlocks() {
    const scroll = stack.scrollTop;
    const slot = index => {
      const gap = node("div", "block-slot");
      gap.setAttribute("aria-hidden", "true");
      dropAt(gap, index);
      return gap;
    };
    const items = flow.steps.flatMap((step, index) => {
      const grip = node("span", "block-grip", "⠿");
      grip.setAttribute("aria-hidden", "true");
      grip.title = "拖动到两个积木之间";
      makeDraggable(grip, () => "move:" + step.id);
      const main = button("", () => choose(index), "block-select");
      main.setAttribute("aria-pressed", String(index === editor.selected));
      main.append(node("small", "", (index + 1) + " · " + blockLabel(step)),
        node("strong", "", blockTitle(step)), node("span", "block-data", blockData(step)));
      if (step.when) main.append(node("small", "block-gate", "当 " + step.when.step + " 为" + (step.when.pass ? "真" : "假")));
      const lastRun = trace.get(step.id);
      if (lastRun) main.append(node("small", "block-run " + lastRun.status, runStatus[lastRun.status] + " · " + lastRun.elapsedMs + " ms"));
      const up = button("↑", () => { reorder(index, index - 1); stack.querySelector(".selected .move-up")?.focus(); },
        "small move-up", "上移 " + step.id);
      const down = button("↓", () => { reorder(index, index + 1); stack.querySelector(".selected .move-down")?.focus(); },
        "small move-down", "下移 " + step.id);
      up.disabled = index === 0;
      down.disabled = index === flow.steps.length - 1;
      const row = node("div", "block-row " + blockKind(step) + (index === editor.selected ? " selected" : ""),
        grip, main, node("div", "block-move", up, down));
      dropAt(row, index);
      return [slot(index), row];
    });
    const end = node("div", "block-terminal", "输出");
    dropAt(end, flow.steps.length);
    stack.replaceChildren(node("div", "block-terminal", "开始"), ...items, slot(flow.steps.length));
    if (!flow.steps.length) stack.append(node("p", "block-empty", "从积木栏拖入或点击添加。"));
    stack.append(end);
    stack.scrollTop = scroll;
  }

  const placement = () => flow.steps.length ? editor.selected + 1 : 0;
  function paletteButton(label, type, kind) {
    const control = button(label, () => addBlock(type(), placement()), "palette-block " + kind);
    makeDraggable(control, () => type() !== ":tool" ? "add:" + type() : "");
    return control;
  }
  const addTool = paletteButton("＋ 工具调用", () => picker.value, "tool");
  addTool.disabled = true;
  picker.addEventListener("change", () => {
    addTool.disabled = picker.value === ":tool";
    picker.title = picker.selectedOptions[0]?.textContent || "";
  });
  const variableButton = button("管理变量", () => editVariables(flow, mark, () => { drawFlow(); drawInspector(); }), "small");
  function updatePalette() {
    const count = Object.keys(flow.variables || {}).length;
    variableButton.textContent = count ? "管理变量 (" + count + ")" : "管理变量";
  }
  palette.append(node("h2", "", "积木"),
    node("div", "palette-group", picker, addTool),
    node("div", "palette-group",
      paletteButton("判断 / 断言", () => ":condition", "control"),
      paletteButton("循环 / 逐项执行", () => ":loop", "loop")),
    node("div", "palette-group",
      paletteButton("设置变量", () => ":assign", "variable"), variableButton));

  const build = () => {
    if (!checkRequired(metadata)) return null;
    update();
    if (!validToolName.test(flow.name)) {
      reportFieldError(name, "工作流名称格式有误。" + toolNameHelp);
      return null;
    }
    if (usedNames().has(flow.name)) {
      reportFieldError(name, "此名称已被工具或工作流使用，请填写另一名称。");
      return null;
    }
    if (example.value.trim()) flow.example = json(example.value);
    else delete flow.example;
    if (!flow.steps.length) throw new Error("请至少放入一块积木。");
    return withEntry("flows", flow, editor.before);
  };
  function runWorkflow(stepCount) {
    try {
      const config = build();
      if (!config) return;
      const partial = stepCount !== undefined;
      const trial = partial ? { ...flow, steps: flow.steps.slice(0, stepCount), output: undefined } : flow;
      const trialConfig = partial ? { ...config, flows: config.flows.map(item => item.name === flow.name ? trial : item) } : config;
      const notice = partial ? "本次试运行到步骤 " + trial.steps.at(-1).id + " 为止。" : undefined;
      tryRun(trialConfig, trial, id => {
        const index = flow.steps.findIndex(step => step.id === id);
        if (index >= 0) {
          choose(index);
          stack.querySelector(".block-row.selected")?.scrollIntoView({ block: "nearest" });
        }
      }, step => {
        if (step) trace.set(step.id, step);
        else trace.clear();
        if (editor.mode === "blocks") drawBlocks();
      }, {
        notice, arguments: lastArguments, onArguments: args => { lastArguments = args; },
        nextStep: id => {
          const next = flow.steps.findIndex(step => step.id === id) + 1;
          if (next <= 0 || !flow.steps[next]?.tool) return null;
          return () => {
            choose(next);
            const picker = inspector.querySelector(".sample-picker");
            if (picker) {
              picker.open = true;
              picker.scrollIntoView({ block: "nearest" });
            }
          };
        },
      });
    } catch (err) {
      showError(errors, err);
    }
  }
  const run = button("试运行", () => runWorkflow());
  const saveFlow = button("保存工作流", async () => {
    saveFlow.disabled = true;
    showError(errors);
    try {
      const config = build();
      if (!config) return;
      await save(config);
      if (!editor.before) metadata.open = false;
      editor.before = flow.name;
      editor.dirty = false;
      name.value = flow.name;
      name.readOnly = true;
      editorHeading.querySelector("h1").textContent = entryTitle(flow);
    } catch (err) {
      showError(errors, localError(err));
    } finally {
      saveFlow.disabled = false;
    }
  }, "primary");
  const inputSettings = node("details", "", node("summary", "", "工作流输入参数"), params.element,
    field("试运行示例参数（JSON）", example));
  const metadata = node("details", "panel flow-header",
    node("summary", "", "工作流设置"),
    node("div", "form-stack flow-metadata",
      node("div", "grid-three", field("工作流名称", name, toolNameHelp, true),
        field("工作流说明", description, "", true), field("总超时秒数", timeout)),
      inputSettings));
  metadata.open = !editor.before;
  const arrange = button("自动排列", () => {
    flow.steps.forEach(step => delete step.position);
    mark();
    drawFlow();
    canvas.scrollTo(0, 0);
  }, "small");
  const viewControls = node("div", "view-controls", blocksMode, canvasMode);
  viewControls.setAttribute("aria-label", "编排视图");
  viewControls.setAttribute("role", "group");
  const output = button("最终输出", () => {
    try {
      update();
      showError(errors);
      editWorkflowOutput(flow, trace, mark, lastArguments);
    } catch (err) { showError(errors, err); }
  }, "small");
  const ai = button("AI 编辑 / 导入", () => {
    try {
      update();
      const current = { ...flow };
      if (example.value.trim()) current.example = json(example.value);
      else delete current.example;
      importAgentWorkflow(current, editor.before);
    } catch (err) { showError(errors, err); }
  }, "small");
  const editorHeading = heading(editor.before ? entryTitle(flow) : "新建工作流", "",
    button("返回列表", () => page("flows")), ai, output, run, saveFlow);
  content.replaceChildren(editorHeading, metadata, errors,
    node("div", "editor-split", palette, node("section", "panel flow-desk",
      node("div", "desk-toolbar", viewControls, arrange), flowView), inspector));
  drawFlow();
  drawInspector();
}

function blockKind(step) {
  return step.assign ? "variable" : step.condition ? "control" : step.loop ? "loop" : "tool";
}

function blockLabel(step) {
  return { variable: "变量", control: "判断", loop: "循环", tool: "工具调用" }[blockKind(step)];
}

function blockTitle(step) {
  if (step.assign) return "设置 " + (step.assign.variable ? "$" + step.assign.variable : "变量");
  if (step.condition) return step.condition.assert ? "断言" : "判断条件";
  if (step.loop) return "逐项执行 " + (step.tool || "");
  return step.tool;
}

function blockData(step) {
  if (!step) return "";
  const label = value => {
    if (value === undefined || value === null) return "";
    if (value.variable) return "$" + value.variable;
    if (value.input) return "输入 · " + value.input;
    if (value.step) return value.step + (value.pointer || (value.field ? "." + value.field : ""));
    if (Array.isArray(value)) return value.length + " 项";
    return JSON.stringify(value);
  };
  if (step.assign) return label(step.assign.value);
  if (step.loop) return label(step.loop.items);
  if (step.condition) return "";
  return Object.entries(step.with || {}).slice(0, 3).map(([key, value]) => key + " ← " + label(value)).join("  ·  ");
}

function editVariables(flow, mark, changed) {
  openDialog("工作流变量", () => {
    flow.variables ||= {};
    const list = node("div", "variable-list");
    const name = input("", "如 order_total");
    const type = select(Object.entries(valueTypes), "string");
    const error = errorBox();
    function refresh() {
      list.replaceChildren(...Object.entries(flow.variables).map(([key, param]) =>
        node("div", "context-row", node("div", "actions", node("code", "", "$" + key), node("small", "", valueTypes[param.type])),
          button("移除", () => {
            if (flow.steps.some(step => step.assign?.variable === key || stepReferences(step).some(ref => ref?.variable === key))) {
              showError(error, "变量 $" + key + " 仍被积木使用。请先改掉对应的引用。");
              return;
            }
            delete flow.variables[key];
            mark();
            changed();
            showError(error);
            refresh();
          }, "small danger", "移除变量 " + key))));
    }
    const add = button("创建变量", () => {
      if (!checkRequired(dialogContent)) return;
      const key = name.value.trim();
      if (!validName.test(key)) return showError(error, "变量名需以小写字母开头，可包含数字、下划线或连字符。");
      if (Object.hasOwn(flow.variables, key)) return showError(error, "此变量名已存在。");
      if (Object.keys(flow.variables).length >= 32) return showError(error, "一个工作流最多可以创建 32 个变量。");
      flow.variables[key] = { type: type.value };
      mark();
      dialog.close();
      changed();
    }, "primary");
    refresh();
    return node("div", "form-stack",
      node("p", "", "用「设置变量」积木赋值，再在工具、判断或循环里选用它。每次运行都会重新初始化。"),
      list, node("div", "grid-two", field("变量名", name, "", true), field("变量类型", type, "", true)), error,
      node("div", "dialog-footer", button("完成", () => dialog.close()), add));
  });
}

function assignmentFields(flow, index, step, mark, refresh) {
  const variables = Object.entries(flow.variables || {});
  const chosen = step.assign.variable || "";
  const choices = variables.map(([key, p]) => [key, "$" + key + " · " + valueTypes[p.type]]);
  if (chosen && !Object.hasOwn(flow.variables || {}, chosen)) choices.push([chosen, "$" + chosen + "（请重新选择）"]);
  const target = select([["", "选择变量"], ...choices], chosen);
  target.addEventListener("change", () => {
    step.assign.variable = target.value;
    delete step.assign.value;
    mark();
    refresh();
  });
  const parameter = Object.hasOwn(flow.variables || {}, chosen) ? flow.variables[chosen] : null;
  return node("div", "form-stack", field("写入变量", target),
    parameter && bindingEditor(flow, index, { with: step.assign }, "value", parameter, mark),
    gateFields(flow, index, step, mark));
}

function loopFields(flow, index, step, tool, mark, refresh) {
  const loop = step.loop;
  const choices = state.config.tools.filter(entry => Object.keys(entry.inputs || {}).length).map(entry => [entry.name, entry.name]);
  const target = select(choices, step.tool);
  target.addEventListener("change", () => {
    step.tool = target.value;
    step.with = {};
    loop.input = Object.keys(state.config.tools.find(entry => entry.name === target.value).inputs)[0];
    mark();
    refresh();
  });
  const parameter = select(Object.entries(tool?.inputs || {}).map(([key, value]) => [key, key + " · " + valueTypes[value.type]]), loop.input);
  parameter.addEventListener("change", () => {
    loop.input = parameter.value;
    delete step.with[loop.input];
    mark();
    refresh();
  });
  const pointer = input(loop.itemPointer, "如 /id");
  onChange(pointer, () => { loop.itemPointer = pointer.value; mark(); });
  const choicesForSource = [["literal", "固定 JSON 数组"], ["output", "前序步骤的 JSON 数组"], ["input", "工作流输入（JSON 文本）"]];
  if (Object.keys(flow.variables || {}).length || loop.items?.variable) choicesForSource.push(["variable", "工作流变量（JSON 文本）"]);
  const source = select(choicesForSource, loop.items?.variable ? "variable" : loop.items?.step ? "output" : loop.items?.input ? "input" : "literal");
  const fields = node("div", "form-stack");
  function drawSource() {
    if (source.value === "literal") {
      const list = textarea(Array.isArray(loop.items) ? pretty(loop.items) : "", '["甲", "乙"]', 4, "code");
      const error = errorBox();
      onChange(list, () => {
        try {
          const values = json(list.value);
          if (!Array.isArray(values)) throw new Error("请填写 JSON 数组。");
          loop.items = values;
          showError(error);
        } catch (err) {
          loop.items = null;
          showError(error, err);
        }
        mark();
      });
      fields.replaceChildren(field("列表内容", list), error);
    } else if (source.value === "input" || source.value === "variable") {
      const key = source.value;
      const isVariable = key === "variable";
      const targets = Object.entries(isVariable ? flow.variables || {} : flow.inputs || {})
        .filter(([, value]) => value.type === "string").map(([name]) => [name, isVariable ? "$" + name : name]);
      const prior = loop.items?.[key] || "";
      if (prior && !targets.some(([name]) => name === prior)) targets.push([prior, prior + "（请重新绑定）"]);
      const name = select([["", isVariable ? "选择文本变量" : "选择文本入参"], ...targets], prior);
      onChange(name, () => { loop.items = name.value ? { [key]: name.value } : null; mark(); }, "change");
      fields.replaceChildren(field(isVariable ? "工作流变量" : "工作流输入", name));
    } else {
      const sources = flow.steps.slice(0, index).map(item => [item.id, item.id]);
      if (loop.items?.step && !sources.some(([id]) => id === loop.items.step)) {
        sources.push([loop.items.step, loop.items.step + "（请重新绑定）"]);
      }
      const from = select([["", "选择前序步骤"], ...sources], loop.items?.step || "");
      const path = input(loop.items?.pointer ?? (loop.items?.field !== undefined ?
        "/" + loop.items.field.replaceAll("~", "~0").replaceAll("/", "~1") : ""), "如 /rows，整份 JSON 是数组时留空");
      const apply = () => {
        loop.items = from.value ? { step: from.value, output: "json", pointer: path.value } : null;
        mark();
      };
      onChange(from, apply, "change");
      onChange(path, apply);
      fields.replaceChildren(field("输出来自", from), field("列表路径", path));
    }
  }
  source.addEventListener("change", () => { loop.items = source.value === "literal" ? [] : null; mark(); drawSource(); });
  drawSource();
  return node("div", "binding", node("h3", "", "循环设置"),
    field("每项执行的工具", target), field("每项传给参数", parameter),
    field("从每项取字段", pointer, "每项是文本或数字时留空。每项是对象时可填 /id 等 JSON Pointer。"),
    field("列表来源", source), fields, node("small", "subtle", "依次执行，最多 50 项。结果按顺序返回为 JSON 数组。"));
}

function bindingEditor(flow, index, step, key, param, mark, trace, exposeInput, run) {
  const earlier = flow.steps.slice(0, index);
  const current = step.with[key];
  const kind = current?.variable ? "variable" : current?.input ? "input" : current?.step ? "output" : current === undefined ? "" : "literal";
  const choices = [["", param.optional ? "省略此参数" : "选择数据来源"], ["input", "工作流输入（调用时填写）"], ["literal", "固定值"]];
  if (Object.keys(flow.variables || {}).length || kind === "variable") choices.push(["variable", "工作流变量"]);
  if (earlier.length || kind === "output") choices.push(["output", "前序步骤输出"]);
  const mode = select(choices, kind);
  const options = node("div", "form-stack");
  function assign(value) {
    if (value === undefined) delete step.with[key];
    else step.with[key] = value;
    mark();
  }
  function fields() {
    const previous = step.with[key];
    options.replaceChildren();
    if (mode.value === "literal") {
      const value = valueControl(param.type, previous?.variable || previous?.input || previous?.step ? "" : previous);
      const error = errorBox();
      const apply = () => {
        try { assign(toolValue(value.value, param.type)); showError(error); }
        catch (err) { assign(undefined); showError(error, err); }
      };
      value.addEventListener("input", apply);
      if (previous === undefined) apply();
      options.append(field("固定值", value), error);
    }
    if (mode.value === "input" || mode.value === "variable") {
      const isVariable = mode.value === "variable";
      const source = isVariable ? "variable" : "input";
      const candidates = Object.entries(isVariable ? flow.variables || {} : flow.inputs || {}).filter(([, p]) =>
        p.type === param.type || (p.type === "integer" && param.type === "number"));
      const label = isVariable ? "工作流变量" : "工作流入参";
      const selected = previous?.[source] || "";
      const choices = [["", "选择" + label], ...candidates.map(([name]) => [name, isVariable ? "$" + name : name])];
      if (selected && !candidates.some(([name]) => name === selected)) choices.push([selected, selected + "（请重新绑定）"]);
      const choose = select(choices, selected);
      choose.addEventListener("change", () => assign(choose.value ? { [source]: choose.value } : undefined));
      if (isVariable || candidates.length || selected) options.append(field(label, choose));
      if (!isVariable) {
        const bindInput = button("设为工作流输入", () => {
          const name = exposeInput(key, param);
          if (!name) return;
          assign({ input: name });
          fields();
          options.querySelector("select")?.focus();
        }, "small");
        options.append(bindInput);
      }
    }
    if (mode.value === "output") {
      options.append(stepOutputFields(earlier, previous, assign, trace, param.type === "string" ? "stdout" : "json"));
    }
  }
  mode.addEventListener("change", () => { assign(undefined); fields(); });
  fields();
  const picked = (source, [entry], trial) => {
    mode.value = "output";
    assign({ step: source, output: "json", pointer: entry.pointer });
    fields();
    if (trial) run();
  };
  const picker = sampleFieldPicker(earlier, trace, {
    accept: entry => sampleMatchesType(entry.value, param.type), onPick: picked, run: true,
  });
  return node("div", "binding", node("div", "", node("code", "", key), node("span", "subtle", " · " + valueTypes[param.type])),
    picker, field("数据来源", mode, "", !param.optional), options);
}

const parsedOutputSamples = new WeakMap();

function sampleOutputValue(entry) {
  if (entry?.sample !== undefined) return entry.sample;
  if (!entry?.output) return undefined;
  if (!parsedOutputSamples.has(entry)) {
    let value;
    try { value = json(entry.output.trim().replace(/^\uFEFF/, "")); } catch { /* The sample output is not JSON. */ }
    parsedOutputSamples.set(entry, value);
  }
  return parsedOutputSamples.get(entry);
}

function sampleOutputFields(value) {
  if (value === undefined) return [];
  const choices = [];
  function visit(item, pointer, label, key, depth) {
    if (choices.length >= 800) return;
    choices.push({ pointer, label, key, value: item });
    if (!item || typeof item !== "object" || JSON.isRawJSON?.(item) || depth >= 10) return;
    const entries = Array.isArray(item) ? Object.entries(item.slice(0, 1)) : Object.entries(item);
    for (const [name, child] of entries) {
      if (choices.length >= 800) break;
      const escaped = name.replaceAll("~", "~0").replaceAll("/", "~1");
      visit(child, pointer + "/" + escaped, pointer ? label + " → " + name : name, name, depth + 1);
    }
  }
  visit(value, "", "整个 JSON", "result", 0);
  return choices;
}

function sampleMatchesType(value, type) {
  const rawNumber = Boolean(JSON.isRawJSON?.(value));
  if (type === "integer") return rawNumber || Number.isInteger(value);
  if (type === "number") return rawNumber || typeof value === "number";
  return typeof value === type;
}

function sampleFieldPicker(steps, trace, { accept, onPick, multiple = false, run = false }) {
  const available = steps.map(step => ({ step, fields: sampleOutputFields(sampleOutputValue(trace.get(step.id)))
    .filter(entry => !accept || accept(entry)) })).filter(item => item.fields.length);
  if (!available.length) return null;
  const source = select(available.map(({ step }) => [step.id, step.id + " · " + blockTitle(step)]), available.at(-1).step.id);
  const search = input("", "搜索字段名或路径", "search");
  search.setAttribute("aria-label", "搜索试运行字段");
  const list = node("div", "sample-picker-list");
  const controls = new Map();
  const selected = new Set();
  const details = node("details", "sample-picker", node("summary", "", multiple ? "从试运行批量选字段" : "从试运行选字段"));
  const pick = trial => {
    const fields = current().filter(entry => selected.has(entry.pointer));
    if (!fields.length) return;
    onPick(source.value, fields, trial);
    selected.clear();
    draw();
    details.open = false;
  };
  const apply = button(multiple ? "添加选中字段" : "绑定字段", () => pick(false), "small primary");
  const trialButton = run ? button("绑定并试运行", () => pick(true), "small") : null;
  const all = multiple ? button("全选筛选结果", () => {
    for (const pointer of controls.keys()) selected.add(pointer);
    draw();
  }, "small") : null;
  const clear = multiple ? button("清空选择", () => { selected.clear(); draw(); }, "small") : null;
  const count = node("small", "subtle");
  const current = () => available.find(item => item.step.id === source.value).fields;
  const update = () => {
    apply.disabled = selected.size === 0;
    if (trialButton) trialButton.disabled = apply.disabled;
    count.textContent = "已选 " + selected.size + " 项";
  };
  function draw() {
    controls.clear();
    const query = search.value.trim().toLowerCase();
    const choices = current().filter(entry => entry.label.toLowerCase().includes(query) || entry.pointer.toLowerCase().includes(query));
    list.replaceChildren(...choices.map(entry => {
      const check = input("", "", multiple ? "checkbox" : "radio");
      if (!multiple) check.name = "sample-field-" + pickerID;
      check.checked = selected.has(entry.pointer);
      controls.set(entry.pointer, check);
      check.addEventListener("change", () => {
        if (!multiple) selected.clear();
        if (check.checked) selected.add(entry.pointer); else selected.delete(entry.pointer);
        update();
      });
      const value = entry.value;
      const caption = Array.isArray(value) ? "数组" : (value && typeof value === "object" && !JSON.isRawJSON?.(value))
        ? "对象" : JSON.stringify(value).slice(0, 72);
      return node("label", "sample-option", check, node("span", "", entry.label), node("small", "subtle", caption));
    }));
    if (!choices.length) list.append(node("p", "caption", "没有匹配的字段。"));
    if (all) all.disabled = !choices.length;
    update();
  }
  const pickerID = ++fieldSequence;
  source.addEventListener("change", () => { selected.clear(); draw(); });
  search.addEventListener("input", draw);
  draw();
  details.append(node("div", "form-stack", field("试运行样例来源", source), search, list,
    node("div", "actions", all, clear, count, apply, trialButton)));
  return details;
}

function stepOutputFields(steps, previous, assign, trace, defaultOutput, allowText = defaultOutput === "stdout") {
  const ids = [["", "选择前序步骤"], ...steps.map(step => [step.id, step.id + " · " + blockTitle(step)])];
  if (previous?.step && !steps.some(step => step.id === previous.step)) ids.push([previous.step, previous.step + "（请重新绑定）"]);
  const source = select(ids, previous?.step || "");
  const outputs = [["json", "JSON 值或字段"]];
  if (allowText) outputs.unshift(["stdout", "标准输出"], ["stderr", "标准错误"]);
  const stream = select(outputs, previous?.output || defaultOutput);
  const pathMode = select([["field", "顶层字段"], ["pointer", "JSON Pointer"]], previous?.field !== undefined ? "field" : "pointer");
  const modeLabel = field("JSON 取值方式", pathMode);
  const path = input(previous?.pointer ?? previous?.field, "留空读取整个 JSON");
  const pathLabel = field("JSON 字段或路径", path);
  const sampleField = node("div");
  const refreshSamples = () => {
    const choices = sampleOutputFields(sampleOutputValue(trace.get(source.value))).filter(entry => entry.pointer).map(entry => [entry.pointer, entry.label]);
    sampleField.replaceChildren();
    sampleField.hidden = stream.value !== "json" || !choices.length;
    if (sampleField.hidden) return;
    const sample = select([["", "选择本次试运行中的字段"], ...choices], pathMode.value === "pointer" ? path.value : "");
    if (!sample.value) sample.value = "";
    sample.addEventListener("change", () => {
      if (!sample.value) return;
      pathMode.value = "pointer";
      path.value = sample.value;
      apply();
    });
    sampleField.append(field("从试运行结果选字段", sample));
  };
  const apply = () => {
    modeLabel.hidden = pathLabel.hidden = stream.value !== "json";
    path.placeholder = pathMode.value === "pointer" ? "如 /first/USERID，留空取整个 JSON" : "填写顶层字段名";
    refreshSamples();
    if (!source.value) { assign(undefined); return; }
    const binding = { step: source.value, output: stream.value };
    if (stream.value === "json" && path.value !== "") binding[pathMode.value] = path.value;
    assign(binding);
  };
  source.addEventListener("change", apply);
  stream.addEventListener("change", apply);
  path.addEventListener("input", apply);
  pathMode.addEventListener("change", apply);
  modeLabel.hidden = pathLabel.hidden = stream.value !== "json";
  refreshSamples();
  return node("div", "form-stack", field("输出来自", source), field("输出类型", stream), sampleField, modeLabel, pathLabel);
}

function outputSampleValue(field, trace, args) {
  const from = field.from;
  if (!from) return field.value;
  if (from.input) return args?.[from.input];
  if (from.variable) return undefined;
  const step = trace.get(from.step);
  if (step?.status === "skipped") return null;
  if (from.output === "stdout") return step?.output;
  if (from.output === "stderr") return step?.errorOutput;
  let value = sampleOutputValue(step);
  const keys = from.pointer ? from.pointer.slice(1).split("/").map(part => part.replaceAll("~1", "/").replaceAll("~0", "~"))
    : from.field !== undefined ? [from.field] : [];
  for (const key of keys) {
    if (value == null || !Object.hasOwn(value, key)) return undefined;
    value = value[key];
  }
  return value;
}

function editWorkflowOutput(flow, trace, mark, args) {
  openDialog("最终输出", () => {
    const rows = node("div", "form-stack");
    const error = errorBox();
    const readRows = new Map();
    const preview = node("pre", "output-json-preview");
    const mode = select([["last", "返回最后一步"], ["custom", "自定义 JSON"]], flow.output?.length ? "custom" : "last");
    function refreshPreview() {
      const sample = Object.create(null);
      for (const { name, read } of readRows.values()) {
        if (!name.value.trim()) continue;
        try {
          const value = outputSampleValue(read(), trace, args);
          sample[name.value.trim()] = value === undefined ? "（暂无样例）" : value;
        } catch {
          sample[name.value.trim()] = "（待配置）";
        }
      }
      preview.textContent = pretty(sample);
    }
    function addField(initial = {}, refreshImmediately = true) {
      const name = input(initial.name, "如 person 或 roles");
      const inputs = Object.keys(flow.inputs || {});
      const variables = Object.keys(flow.variables || {});
      const modes = [["step", "前序步骤输出"], ["text", "固定文本"], ["json", "固定 JSON"]];
      if (inputs.length || initial.from?.input) modes.splice(1, 0, ["input", "工作流输入"]);
      if (variables.length || initial.from?.variable) modes.splice(1, 0, ["variable", "工作流变量"]);
      const selectedMode = initial.from?.input ? "input" : initial.from?.variable ? "variable"
        : initial.from || !Object.hasOwn(initial, "value") ? "step" : typeof initial.value === "string" ? "text" : "json";
      const mode = select(modes, selectedMode);
      const options = node("div", "form-stack");
      let from = initial.from?.step ? initial.from : undefined;
      const inputName = select([["", "选择工作流输入"], ...inputs.map(key => [key, key])], initial.from?.input || "");
      const variableName = select([["", "选择工作流变量"], ...variables.map(key => [key, key])], initial.from?.variable || "");
      const text = input(typeof initial.value === "string" ? initial.value : "", "固定文本");
      const value = textarea(Object.hasOwn(initial, "value") ? pretty(initial.value) : "null", "null", 3, "code");
      const showSource = () => {
        if (mode.value === "step") options.replaceChildren(stepOutputFields(flow.steps, from, binding => { from = binding; }, trace, "json", true));
        else if (mode.value === "input") options.replaceChildren(field("工作流输入", inputName));
        else if (mode.value === "variable") options.replaceChildren(field("工作流变量", variableName));
        else options.replaceChildren(mode.value === "text" ? field("固定文本", text) : field("固定 JSON", value));
      };
      mode.addEventListener("change", showSource);
      const remove = button("删除字段", () => { readRows.delete(row); row.remove(); refreshPreview(); }, "small danger");
      const label = node("small", "subtle");
      const sourceDetails = node("details", "output-source", node("summary", "", "来源设置"),
        node("div", "form-stack", field("值来源", mode), options));
      sourceDetails.open = !initial.name;
      if (sourceDetails.open) showSource();
      sourceDetails.addEventListener("toggle", () => {
        if (sourceDetails.open && !options.childElementCount) showSource();
      });
      const row = node("section", "binding output-field-row", node("div", "output-field-heading", field("输出字段名", name, "", true), remove),
        label, sourceDetails);
      rows.append(row);
      function read() {
        const key = name.value.trim();
        if (!key) throw new Error("请输入输出字段名。");
        if (mode.value === "step") {
          if (!flow.steps.some(step => step.id === from?.step)) throw new Error("请为「" + key + "」选择一个步骤。");
          if (from.pointer && !from.pointer.startsWith("/")) throw new Error("「" + key + "」的 JSON 路径需以 / 开头。");
          return { name: key, from };
        }
        if (mode.value === "input" || mode.value === "variable") {
          const source = mode.value === "input" ? inputName.value : variableName.value;
          if (!source) throw new Error("请为「" + key + "」选取数据来源。");
          return { name: key, from: { [mode.value]: source } };
        }
        if (mode.value === "text") return { name: key, value: text.value };
        try { return { name: key, value: json(value.value) }; }
        catch { throw new Error("「" + key + "」的固定 JSON 格式有误。"); }
      }
      readRows.set(row, { name, read });
      const refresh = (previewNow = true) => {
        const path = from?.pointer || from?.field;
        label.textContent = mode.value === "step" && from ? from.step + (path ? " · " + path : " · " + from.output)
          : mode.value === "input" ? inputName.value : mode.value === "variable" ? variableName.value : "";
        if (previewNow) refreshPreview();
      };
      row.addEventListener("input", refresh);
      row.addEventListener("change", refresh);
      refresh(refreshImmediately);
      return name;
    }
    for (const field of flow.output || []) addField(field, false);
    const apply = button("应用输出设置", () => {
      try {
        const fields = mode.value === "custom" ? [...readRows.values()].map(({ read }) => read()) : [];
        if (mode.value === "custom" && !fields.length) throw new Error("请至少添加一个输出字段。");
        if (new Set(fields.map(field => field.name)).size !== fields.length) throw new Error("输出字段名不能重复。");
        if (fields.length) flow.output = fields;
        else delete flow.output;
        mark();
        dialog.close();
      } catch (err) { showError(error, err); }
    }, "primary");
    const bulk = sampleFieldPicker(flow.steps, trace, { multiple: true, onPick: (step, fields) => {
      const taken = new Set([...readRows.values()].map(({ name }) => name.value.trim()));
      for (const entry of fields) {
        const name = nextAvailableName(entry.key.trim() || "result", taken);
        taken.add(name);
        addField({ name, from: { step, output: "json", pointer: entry.pointer } }, false);
      }
      refreshPreview();
    } });
    const custom = node("div", "form-stack",
      bulk || node("p", "caption", "先试运行步骤，就能从样例里批量勾选字段。"),
      node("div", "output-editor-layout", node("div", "form-stack", rows, button("＋ 添加输出字段", () => addField().focus(), "small")),
        node("section", "form-stack output-preview", node("h3", "", "JSON 样例预览"), preview)));
    const syncMode = () => { custom.hidden = mode.value !== "custom"; };
    mode.addEventListener("change", syncMode);
    syncMode();
    refreshPreview();
    return node("div", "form-stack",
      field("返回方式", mode), custom, error,
      node("div", "dialog-footer", button("取消", () => dialog.close()), apply));
  }, true);
}

function renderClients() {
  const holder = node("div", "form-stack", node("p", "", "正在生成本机配置…"));
  content.replaceChildren(heading("客户端接入", "复制启动配置到任何支持 stdio 的 MCP 客户端。"), holder);
  api("clients").then(data => {
    const instructions = node("p", "notice", "服务按最新有效配置执行。客户端如果缓存了工具列表，请刷新 MCP 或重连。CodeBuddy CLI 可在斜杠菜单中选择已注册的 MCP 提示模板。");
    holder.replaceChildren(instructions, ...[
      ["Codex", "~/.codex/config.toml", data.codex],
      ["CodeBuddy 与其他 JSON 配置客户端", "将生成的入口合并到客户端的 mcpServers。", data.codebuddy],
    ].map(([name, label, config]) => node("section", "panel panel-pad client-card",
      node("div", "panel-head", node("h2", "", name), button("复制配置", async () => {
        try { await navigator.clipboard.writeText(config); toast("已复制配置。"); }
        catch { toast("请选中文本手动复制。"); }
      })), node("p", "", label), node("pre", "", config))));
  }).catch(error => holder.replaceChildren(node("p", "error", error.message)));
}

function renderAdvanced() {
  const raw = textarea(pretty(state.config), "", 19, "code config-box");
  raw.setAttribute("aria-label", "完整配置 JSON");
  raw.spellcheck = false;
  raw.addEventListener("input", () => { state.rawDirty = true; });
  const errors = errorBox();
  const apply = button("校验并保存", async () => {
    if (!checkRequired(content)) return;
    apply.disabled = true;
    showError(errors);
    try {
      const config = json(raw.value);
      await save(config);
      state.rawDirty = false;
      raw.value = pretty(state.config);
    } catch (err) {
      showError(errors, localError(err));
    } finally {
      apply.disabled = false;
    }
  }, "primary");
  const upload = input("", "", "file");
  upload.accept = ".json,application/json";
  upload.hidden = true;
  upload.addEventListener("change", async () => {
    const file = upload.files[0];
    if (!file) return;
    if (file.size > 2 * 1024 * 1024) {
      showError(errors, "配置文件不能超过 2 MiB。");
      return;
    }
    raw.value = (await file.text()).replace(/^\uFEFF/, "");
    raw.dispatchEvent(new Event("input"));
    upload.value = "";
    state.rawDirty = true;
    toast("配置已载入编辑器。保存后才会生效。");
  });
  const exportFile = () => {
    const url = URL.createObjectURL(new Blob([raw.value + "\n"], { type: "application/json" }));
    const link = node("a");
    link.href = url;
    link.download = "local-mcp-kit.json";
    link.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  };
  const format = () => {
    try { raw.value = pretty(json(raw.value)); state.rawDirty = true; showError(errors); }
    catch (err) { showError(errors, err); }
  };
  content.replaceChildren(heading("高级模式", "批量编辑工具、工作流、参数绑定和超时配置。", apply),
    node("section", "panel panel-pad form-stack",
      node("div", "panel-head", node("h2", "", "配置 JSON"), node("div", "actions",
        button("格式化", format, "small"), button("导入", () => upload.click(), "small"), button("导出", exportFile, "small"))),
      node("p", "subtle", state.path), field("完整配置 JSON", raw, "", true), errors, upload));
}

async function notifyDesktop(stage) {
  if (!nativeWorkbench) return;
  await fetch("/api/desktop-boot", {
    method: "POST",
    headers: { "X-Local-MCP-Key": sessionKey, "Content-Type": "application/json" },
    body: JSON.stringify({ stage }),
  });
}

Promise.all([api("catalog"), api("settings").catch(() => null)]).then(async ([snapshot, preferences]) => {
  state.preferences = preferences;
  updateSnapshot(snapshot);
  render();
  if (launch.get("settings") === "1") openWorkbenchSettings();
  if (!nativeWorkbench || !getComputedStyle(document.documentElement).getPropertyValue("--page").trim()) return;
  await notifyDesktop("ready");
  requestAnimationFrame(() => requestAnimationFrame(() => { void notifyDesktop("painted"); }));
}).catch(error => {
  content.replaceChildren(heading("无法连接本地工作台", "请检查清单，或在浏览器中重新打开工作台。"),
    node("p", "error", error.message));
  void notifyDesktop("error");
});

const contextTypes = {
  resources: {
    label: "资源", description: "供 MCP 客户端读取的文本、Markdown 或 JSON。",
    name: "如 project_notes", help: "只共享你在此保存的文本内容。",
  },
  prompts: {
    label: "提示模板", description: "兼容客户端可把模板显示在斜杠菜单中。",
    name: "如 text_count", help: "用 {{input.text}} 声明必填文本参数。选择模板会向客户端提供提示内容。",
  },
};

function keyForEntry(isFlow) {
  return isFlow ? "flows" : "tools";
}

function openContextCatalog(from) {
  state.contextBack = from;
  page("context");
}

function editEntryContext(key, name) {
  const entry = state.config[key].find(item => item.name === name);
  const owner = { key, name };
  openDialog(name + " · 模板与资源", () => {
    const error = errorBox();
    const prompts = (state.config.prompts || []).filter(item => !item.tool || item.tool === name);
    const resources = state.config.resources || [];
    function checkItems(items, isChecked, kind) {
      return items.map(item => {
        const check = input("", "", "checkbox");
        check.checked = isChecked(item.name);
        const line = node("div", "context-row", node("label", "actions", check, item.name),
          button("编辑", () => editContext(kind, item, owner), "small", "编辑 " + item.name));
        return { name: item.name, check, line };
      });
    }
    const promptRows = checkItems(prompts, id => prompts.some(item => item.name === id && item.tool === name), "prompts");
    const resourceRows = checkItems(resources, id => (entry.resources || []).includes(id), "resources");
    const saveLinks = button("保存关联", async () => {
      saveLinks.disabled = true;
      try {
        const config = copy(state.config);
        const selected = config[key].find(item => item.name === name);
        selected.resources = resourceRows.filter(row => row.check.checked).map(row => row.name);
        const promptLinks = new Set(promptRows.filter(row => row.check.checked).map(row => row.name));
        for (const prompt of config.prompts || []) {
          if (promptLinks.has(prompt.name)) prompt.tool = name;
          else if (prompt.tool === name) delete prompt.tool;
        }
        await save(config);
        dialog.close();
        render();
      } catch (err) {
        showError(error, localError(err));
      } finally {
        saveLinks.disabled = false;
      }
    }, "primary");
    return node("div", "form-stack",
      node("section", "form-stack", node("div", "panel-head", node("h3", "", "提示模板"),
        button("＋ 新建模板", () => editContext("prompts", null, owner), "small")),
        node("p", "", "客户端选用已关联的模板时，会收到此工具名和下方勾选的资源。"),
        ...promptRows.map(row => row.line)),
      node("section", "form-stack", node("div", "panel-head", node("h3", "", "资源"),
        button("＋ 新建资源", () => editContext("resources", null, owner), "small")),
        node("p", "", "资源适合放接口说明、字段定义、示例等资料，可供多个工具共用。"),
        ...resourceRows.map(row => row.line)),
      error, node("div", "dialog-footer", button("取消", () => dialog.close()), saveLinks));
  });
}

function renderContext() {
  const sections = Object.entries(contextTypes).map(([key, info]) => {
    const entries = state.config[key] || [];
    return node("section", "panel panel-pad client-card",
      node("div", "panel-head", node("h2", "", info.label),
        button("＋ 添加" + info.label, () => editContext(key), "primary")),
      node("p", "", info.description),
      entries.length ? node("div", "cards", ...entries.map(entry => node("article", "panel tool-card",
        node("h3", "", entry.name), node("p", "", entry.description),
        node("code", "subtle", key === "resources" ? "local-mcp-kit://resource/" + entry.name :
          entry.name + (entry.tool ? " → " + entry.tool : "")),
        node("div", "actions",
          button("编辑", () => editContext(key, entry), "small"),
          button("移除", () => deleteContext(key, entry), "small danger"))))) :
        node("p", "notice", "还没有" + info.label + "。"));
  });
  content.replaceChildren(heading("模板与资源", "管理可共享的资料和提示模板。",
    button("返回", () => page(state.contextBack || "tools"))), ...sections);
}

function applyNameChange(config, key, previous, entry) {
  const entries = config[key] || [];
  const index = entries.findIndex(item => item.name === previous);
  if (index === -1) entries.push(entry);
  else entries[index] = entry;
  config[key] = entries;
  return config;
}

async function deleteContext(key, item) {
  if (!(await confirmAction("移除 " + item.name + "？", "此条目将从工作台清单中移除。", "移除"))) return;
  const config = copy(state.config);
  config[key] = config[key].filter(entry => entry.name !== item.name);
  try {
    await save(config);
    renderContext();
  } catch (err) {
    openDialog("无法移除", () => node("p", "error", localError(err)));
  }
}

function editContext(key, original, owner) {
  const info = contextTypes[key];
  const resource = key === "resources";
  openDialog((original ? "编辑" : "添加") + info.label, () => {
    const name = input(original?.name, info.name);
    name.readOnly = Boolean(original);
    const description = input(original?.description, "简要描述用途");
    const mimeOptions = [["text/plain", "纯文本"], ["text/markdown", "Markdown"], ["application/json", "JSON"]];
    if (original?.mimeType && !mimeOptions.some(([value]) => value === original.mimeType)) {
      mimeOptions.push([original.mimeType, original.mimeType]);
    }
    const mime = select(mimeOptions, original?.mimeType || "text/plain");
    const text = textarea((resource ? original?.text : original?.template) || "", info.help, 8, "code");
    const error = errorBox();
    const actions = node("div", "actions");
    let target;
    if (resource) {
      const file = input("", "", "file");
      file.hidden = true;
      file.accept = ".txt,.md,.json,text/plain,text/markdown,application/json";
      file.addEventListener("change", async () => {
        try {
          const selected = file.files[0];
          if (!selected) return;
          if (selected.size > 64 * 1024) throw new Error("资源文件不能超过 64 KiB。");
          text.value = new TextDecoder("utf-8", { fatal: true }).decode(await selected.arrayBuffer());
          text.dispatchEvent(new Event("input"));
          if (/\.json$/i.test(selected.name)) mime.value = "application/json";
          else if (/\.md$/i.test(selected.name)) mime.value = "text/markdown";
          else mime.value = "text/plain";
          showError(error);
        } catch (err) {
          showError(error, err);
        } finally {
          file.value = "";
        }
      });
      actions.append(button("从 UTF-8 文件载入", () => file.click(), "small"), file);
    } else {
      const tools = [...state.config.tools, ...state.config.flows];
      target = select([["", "独立模板"], ...tools.map(tool => [tool.name, tool.name])], original?.tool ?? (owner?.name || ""));
      target.setAttribute("aria-label", "绑定的工具");
      const fill = button("生成调用模板", async () => {
        const item = tools.find(tool => tool.name === target.value);
        if (!item) return;
        if (text.value.trim() && !(await confirmAction("替换模板正文？", "将根据选中的工具重新生成模板。", "替换"))) return;
        if (!name.value && validName.test(item.name)) name.value = item.name;
        if (!description.value) description.value = item.description;
        const parameters = Object.keys(item.inputs || {}).map(arg => arg + " = {{input." + arg + "}}");
        text.value = "请调用关联的工具完成此请求，并返回工具结果。" +
          (parameters.length ? "\n\n传给工具的参数：\n" + parameters.join("\n") : "");
        for (const control of [name, description, text]) control.dispatchEvent(new Event("input"));
      }, "small");
      if (tools.length) actions.append(node("div", "grid-two", field("关联工具或工作流", target), fill));
    }
    const apply = button("保存" + info.label, async () => {
      if (!checkRequired(dialogContent)) return;
      apply.disabled = true;
      showError(error);
      try {
        const label = name.value.trim();
        if (!validName.test(label)) throw new Error("模板或资源名称需以小写字母开头，可包含数字、下划线或短横线。");
        if (!description.value.trim()) throw new Error("请输入说明。");
        const entry = { name: label, description: description.value.trim() };
        if (resource) {
          entry.mimeType = mime.value || original?.mimeType || "text/plain";
          entry.text = text.value;
        } else {
          entry.template = text.value;
          if (target.value) entry.tool = target.value;
          entry.inputs = Object.fromEntries([...text.value.matchAll(/\{\{input\.([a-z][a-z0-9_-]{0,63})\}\}/g)]
            .map(match => [match[1], (original?.inputs || {})[match[1]] || ""]));
        }
        const config = applyNameChange(copy(state.config), key, original?.name, entry);
        if (owner && resource && !original) {
          const tool = config[owner.key].find(item => item.name === owner.name);
          tool.resources = [...(tool.resources || []), entry.name];
        }
        await save(config);
        dialog.close();
        render();
        if (owner) editEntryContext(owner.key, owner.name);
      } catch (err) {
        showError(error, localError(err));
      } finally {
        apply.disabled = false;
      }
    }, "primary");
    return node("div", "form-stack", node("div", "grid-two", field("名称", name, "", true), field("说明", description, "", true)),
      resource && field("内容类型", mime, "", true), actions,
      field(resource ? "资源内容" : "模板正文", text, info.help, !resource), error,
      node("div", "dialog-footer", button(owner ? "返回关联" : "取消",
        () => owner ? editEntryContext(owner.key, owner.name) : dialog.close()), apply));
  });
}

function renderStats() {
  const holder = node("section", "panel panel-pad client-card");
  const refresh = async () => {
    holder.replaceChildren(node("p", "", "正在加载统计…"));
    try {
      const data = await api("stats");
      const totals = data.totals;
      const summary = node("div", "grid-three",
        ...[["调用次数", totals.calls], ["成功", totals.succeeded], ["失败或取消", totals.failed]].map(([label, value]) =>
          node("div", "stat-summary", node("small", "", label), node("strong", "", String(value)))));
      const entries = Object.entries(data.items);
      entries.sort(([, a], [, b]) => b.lastAt.localeCompare(a.lastAt));
      const table = node("table", "stats-table",
        node("thead", "", node("tr", "", ...["工具或工作流", "次数", "成功", "失败或取消", "平均耗时", "最近耗时"]
          .map(text => node("th", "", text)))),
        node("tbody", "", ...entries.map(([name, info]) => node("tr", "",
          node("th", "", name), ...[info.calls, info.succeeded, info.failed,
            Math.round(info.totalMs / info.calls) + " ms", info.lastMs + " ms"].map(value => node("td", "", String(value)))))));
      holder.replaceChildren(summary, entries.length ? node("div", "stats-scroll", table) : node("p", "notice", "完成第一次调用后会在这里显示它的统计。"));
    } catch (err) {
      holder.replaceChildren(node("p", "error", localError(err)));
    }
  };
  content.replaceChildren(heading("调用统计", "统计本机工作台、终端和 MCP 客户端的工具与工作流调用。", button("刷新", refresh)), holder);
  refresh();
}

function copyMCPReference(entry) {
  const reference = [entry.name, entry.description].filter(Boolean).join("\n");
  return copyCommandText(reference, "调用名和简介");
}

function openPalette() {
  if (!state.config || dialog.open || confirmation.open) return;
  const tools = [...state.config.flows.map(item => [item, "工作流"]), ...state.config.tools.map(item => [item, kindNames[item.kind]])];
  openDialog("运行命令", () => {
    const search = input("", "搜索调用名、别名或简介", "search");
    search.setAttribute("aria-label", "查找运行命令");
    const matches = node("div", "form-stack");
    let filtered = [];
    const draw = () => {
      const query = search.value.toLowerCase().trim().replace(/^\//, "");
      filtered = tools.filter(([tool]) => [tool.name, tool.title, tool.description].join(" ").toLowerCase().includes(query));
      matches.replaceChildren(...(filtered.length ? filtered.map(([tool, label]) =>
        node("section", "panel panel-pad context-row",
          node("div", "", node("h3", "", node("code", "", tool.name)),
            node("p", "caption", [tool.title, label, tool.localOnly ? "仅本机" : "已发布"].filter(Boolean).join(" · ")),
            node("p", "", tool.description)),
          node("div", "actions",
            button("复制调用名和简介", () => copyMCPReference(tool), "small"),
            button("试运行", () => tryRun(state.config, tool), "small")))) : [node("p", "", "没有匹配的命令。")]));
    };
    search.addEventListener("input", draw);
    search.addEventListener("keydown", ev => {
      if (ev.key === "Enter" && !ev.isComposing && ev.keyCode !== 229 && filtered.length === 1) {
        ev.preventDefault();
        tryRun(state.config, filtered[0][0]);
      }
    });
    draw();
    queueMicrotask(() => search.focus());
    return node("div", "form-stack", search, matches);
  });
}

document.querySelector("#command-palette").addEventListener("click", openPalette);
document.addEventListener("keydown", ev => {
  if (ev.key === "/" && !ev.isComposing && !ev.ctrlKey && !ev.altKey && !ev.metaKey && !dialog.open && !confirmation.open &&
      !ev.target.closest("input, textarea, select, [contenteditable]")) {
    ev.preventDefault();
    openPalette();
  }
});

function renderConnections() {
  const add = () => editMySQLConnection();
  const head = heading("开发连接", "保存一次 MySQL 连接，多个查询和工作流可以复用。", button("＋ MySQL 连接", add, "primary"));
  const items = (state.config.mysql || []).map(connection => node("article", "panel tool-card",
    node("span", "tag mysql", "MySQL"), node("h2", "", connection.name),
    node("p", "", connection.host + ":" + (connection.port || 3306) + " · " + connection.database,
      connection.aiReadOnly && node("small", "caption", connection.aiCrossDatabase ? " · AI 跨库只读" : " · AI 整库只读")),
    node("div", "actions",
      button("编辑连接", () => editMySQLConnection(connection), "small"),
      button("写查询", () => editQuery(null, connection.name), "small"),
      button("移除", async () => {
        if (!(await confirmAction("移除连接 " + connection.name + "？", "此连接将从工作台中移除。", "移除"))) return;
        const draft = copy(state.config);
        draft.mysql = draft.mysql.filter(item => item.name !== connection.name);
        try {
          await save(draft);
          render();
        } catch (err) {
          openDialog("无法移除", () => node("p", "error",
            "请先检查是否还有查询在使用这个连接。\n" + localError(err)));
        }
      }, "small danger"))));
  content.replaceChildren(head, items.length ? node("div", "cards", ...items) :
    empty("◫", "还没有连接", "添加 MySQL 后，在工具库里写一条查询，保存后即可加入流程。"));
}

function editMySQLConnection(original, afterSave) {
  let savedName = original?.name;
  openDialog(original ? "编辑 MySQL 连接" : "添加 MySQL 连接", () => {
    const name = input(original?.name, "如 orders_test");
    name.readOnly = Boolean(savedName);
    const host = input(original?.host || "127.0.0.1");
    const port = input(original?.port || 3306, "", "number");
    const database = input(original?.database, "如 orders");
    const user = input(original?.user, "如 reader");
    const passwordEnv = input(original?.passwordEnv, "如 ORDERS_DB_PASSWORD");
    const password = input("", "留空保留已保存密码", "password");
    password.autocomplete = "new-password";
    const tls = select([["verify", "验证服务器证书（默认）"], ["disabled", "关闭 TLS（内网）"]],
      original?.tlsMode || (original?.localNoTls ? "disabled" : "verify"));
    const tlsHint = node("p", "notice", "关闭 TLS 后连接不加密，仅用于可信内网或回环地址。");
    const updateTLSHint = () => { tlsHint.hidden = tls.value !== "disabled"; };
    tls.addEventListener("change", updateTLSHint);
    updateTLSHint();
    const aiReadOnly = input("", "", "checkbox");
    aiReadOnly.checked = Boolean(original?.aiReadOnly);
    const aiCrossDatabase = input("", "", "checkbox");
    aiCrossDatabase.checked = Boolean(original?.aiCrossDatabase);
    const updateReadOnly = () => { aiCrossDatabase.disabled = !aiReadOnly.checked; };
    aiReadOnly.addEventListener("change", updateReadOnly);
    updateReadOnly();
    const limits = [
      ["timeoutSeconds", "查询超时（秒）"],
      ["maxRows", "最大返回行数"],
      ["maxResultBytes", "最大结果大小（字节）"],
      ["maxSQLBytes", "单条 SQL 最大长度（字节）"],
      ["maxParameters", "最大绑定参数数量"],
    ].map(([key, label]) => {
      const control = input(original?.aiQueryLimits?.[key] ?? 0, "0", "number");
      control.min = "0";
      control.step = "1";
      return { key, label, control };
    });
    const readLimits = () => {
      const values = {};
      for (const { key, label, control } of limits) {
        const value = Number(control.value);
        if (!Number.isSafeInteger(value) || value < 0 || control.validity.badInput) {
          throw new Error(label + "需要填写非负整数。");
        }
        if (value !== 0) values[key] = value;
      }
      return Object.keys(values).length ? values : undefined;
    };
    const error = errorBox();
    const connection = () => {
      if (!validName.test(name.value.trim())) throw new Error("连接名称需以小写字母开头。");
      if (!database.value.trim() || !user.value.trim()) throw new Error("请输入数据库名和用户名。");
      return { name: name.value.trim(), host: host.value.trim(), port: Number(port.value || 3306),
        database: database.value.trim(), user: user.value.trim(), passwordEnv: passwordEnv.value.trim(),
        tlsMode: tls.value === "verify" ? undefined : tls.value,
        aiReadOnly: aiReadOnly.checked, aiCrossDatabase: aiReadOnly.checked && aiCrossDatabase.checked,
        aiQueryLimits: readLimits() };
    };
    const connectionStatus = node("p", "caption", "可以先测试连接，再保存配置。");
    connectionStatus.setAttribute("role", "status");
    const ping = button("测试连接", async () => {
      if (!checkRequired(dialogContent)) return;
      ping.disabled = true;
      showError(error);
      connectionStatus.className = "caption";
      connectionStatus.textContent = "正在测试连接…";
      try {
        await api("mysql/ping", "POST", { connection: connection(), password: password.value });
        connectionStatus.className = "notice";
        connectionStatus.textContent = "MySQL 连接成功。";
      } catch (err) {
        connectionStatus.className = "error";
        connectionStatus.textContent = localError(err);
      } finally {
        ping.disabled = false;
      }
    });
    const commit = button("保存连接", async () => {
      if (!checkRequired(dialogContent)) return;
      commit.disabled = ping.disabled = true;
      showError(error);
      try {
        const entry = connection();
        if (password.value && entry.passwordEnv) throw new Error("请只选择一种密码来源。");
        await save(applyNameChange(copy(state.config), "mysql", savedName, entry));
        savedName = entry.name;
        name.readOnly = true;
        if (password.value) {
          await api("mysql/password", "PUT", { connection: entry, password: password.value });
          password.value = "";
        }
        dialog.close();
        if (afterSave) afterSave(entry.name);
        else render();
      } catch (err) {
        showError(error, localError(err));
      } finally {
        commit.disabled = ping.disabled = false;
      }
    }, "primary");
    const forget = savedName && state.windowsCredentials && button("清除本机密码", async () => {
      if (!(await confirmAction("清除本机密码？", "下次连接时需要重新提供数据库密码。", "清除密码"))) return;
      try {
        await api("mysql/password", "PUT", { connection: original, password: "" });
        password.value = "";
        toast("已清除本机密码。");
      } catch (err) {
        showError(error, localError(err));
      }
    }, "small");
    return node("div", "form-stack", connectionStatus,
      field("连接名称", name, "", true),
      node("div", "grid-two", field("主机", host, "", true), field("端口", port)),
      node("div", "grid-two", field("数据库名", database, "", true), field("用户名", user, "", true)),
      field("TLS 模式", tls), tlsHint,
      state.windowsCredentials ? field("数据库密码", password, "由当前 Windows 用户加密保存。导出的配置不含密码。") :
        field("密码环境变量", passwordEnv, "输入变量名称。启动工作台与 MCP 服务的进程都须能读取此变量。"),
      node("label", "check-label", aiReadOnly, " 允许 AI 整库只读"),
      node("p", "caption", "请使用专用 SELECT 账号。默认在当前库查询，可在高级连接选项开启跨库查询。"),
      node("details", "", node("summary", "", "高级连接选项"),
        node("div", "form-stack",
          state.windowsCredentials && field("密码环境变量", passwordEnv, "也可由进程环境提供密码。"),
          forget,
          node("label", "check-label", aiCrossDatabase, " 允许 AI 跨库只读"),
          node("p", "caption", "开启后，AI 可浏览可见库并查询账号有 SELECT 权限的表。未指定库名时仍使用当前库。"),
          node("h3", "", "AI 查询限制"),
          node("p", "caption", "适用于临时查询、试跑和已发布的 AI 查询工具。填 0 或留空表示不限。"),
          node("div", "grid-two", ...limits.map(({ label, control }) => field(label, control))))),
      error, node("div", "dialog-footer", button("取消", () => dialog.close()), ping, commit));
  });
}

function editQuery(original, connectionName, preset) {
  const connections = state.config.mysql || [];
  if (connections.length === 0) {
    editMySQLConnection(null, name => editQuery(null, name, preset));
    return;
  }
  openToolEditor(editor => {
    const source = original || preset || {};
    const name = input(source.name, "如 query_order");
    const alias = input(source.title, "如 按订单查金额");
    const description = input(source.description, "如 按订单号查金额");
    const connection = select(connections.map(c => [c.name, c.name]), source.connection || connectionName || connections[0].name);
    const sql = textarea(source.sql || "", "SELECT total_cents FROM orders WHERE id = ?", 6, "code");
    sql.spellcheck = false;
    const order = input((source.bind || []).join(", "), "如 order_id, status");
    const parameters = parameterEditor(source.inputs, { changed: () => { editor.dirty = true; } });
    const timeout = input(source.timeoutSeconds || "", "默认 20", "number");
    const maxRows = input(source.maxRows ?? "", "默认 200", "number");
    const maxBytes = input(source.maxResultBytes ?? "", "默认 65536", "number");
    maxRows.min = maxBytes.min = "0";
    const error = errorBox();
    const build = () => {
      const toolName = name.value.trim();
      checkIdentity(toolName, description.value);
      const query = { name: toolName, kind: "mysql", description: description.value.trim(), title: alias.value.trim(), connection: connection.value,
        sql: sql.value, inputs: parameters.read(), bind: order.value.split(",").map(v => v.trim()).filter(Boolean) };
      if (timeout.value) query.timeoutSeconds = Number(timeout.value);
      for (const [key, control, label] of [["maxRows", maxRows, "返回行数上限"], ["maxResultBytes", maxBytes, "结果大小上限"]]) {
        if (control.value === "") continue;
        const limit = Number(control.value);
        if (!Number.isSafeInteger(limit) || limit < 0) throw new Error(label + "必须是非负整数。填 0 表示不限。");
        query[key] = limit;
      }
      if (!original && preset) {
        for (const key of ["localOnly", "group", "tags", "resources"]) {
          if (preset[key] !== undefined) query[key] = preset[key];
        }
      }
      return [query, withEntry("tools", query, original?.name)];
    };
    const trial = button("试运行", () => {
      if (!checkRequired(form)) return;
      showError(error);
      try {
        const [query, config] = build();
        tryRun(config, query, null, null, { draft: true });
      } catch (err) {
        showError(error, localError(err));
      }
    });
    const commit = button("保存查询", async () => {
      if (!checkRequired(form)) return;
      showError(error);
      editor.saving = commit.disabled = trial.disabled = form.inert = true;
      try {
        await save(build()[1]);
        editor.dirty = editor.saving = false;
        await page(editor.back);
      } catch (err) {
        showError(error, localError(err));
      } finally {
        editor.saving = commit.disabled = trial.disabled = form.inert = false;
      }
    }, "primary");
    const form = node("section", "panel panel-pad form-stack query-tool-form",
      node("div", "grid-three", field("MCP 调用名", name, toolNameHelp, true),
        field("别名", alias, "选填，显示在工具名称旁，支持中文。"), field("连接", connection, "", true)),
      field("工具说明", description, "", true),
      field("查询 SQL", sql, "使用 SELECT 或 WITH。一个问号对应一个绑定值。", true),
      node("div", "", node("h3", "", "MCP 入参"), parameters.element),
      field("SQL 参数顺序", order, "按问号出现顺序填写参数名，用逗号分隔。省略没有默认值的选填参数时，对应问号绑定为 NULL。"),
      preset?.localOnly && node("p", "caption", "导入定义指定了仅本机使用，可在「分组与发布」中修改。"),
      node("details", "", node("summary", "", "高级选项"), node("div", "form-stack", field("超时秒数", timeout),
        node("div", "grid-two", field("返回行数上限", maxRows, "默认 200 行。填 0 不限行数。"),
          field("结果大小上限（字节）", maxBytes, "默认 65,536 字节。填 0 不限大小。")))));
    for (const event of ["input", "change"]) form.addEventListener(event, () => { editor.dirty = true; });
    return toolEditorLayout(original ? "编辑 MySQL 查询" : "添加 MySQL 查询", editor, form, [error, trial, commit]);
  }, Boolean(preset));
}

function stepReferences(step) {
  return [...Object.values(step.with || {}), step.assign?.value, step.condition?.left, step.condition?.right, step.when, step.loop?.items];
}

function conditionFields(flow, index, step, mark, refresh) {
  const value = step.condition;
  const type = select(Object.entries(valueTypes), value.type);
  const options = [["eq", "等于"], ["ne", "不等于"]];
  if (value.type === "integer" || value.type === "number") {
    options.push(["gt", "大于"], ["ge", "大于或等于"], ["lt", "小于"], ["le", "小于或等于"]);
  }
  const op = select(options, value.op);
  const assert = input("", "", "checkbox");
  assert.checked = Boolean(value.assert);
  type.addEventListener("change", () => {
    value.type = type.value;
    value.op = "eq";
    delete value.left;
    delete value.right;
    mark();
    refresh();
  });
  op.addEventListener("change", () => { value.op = op.value; mark(); });
  assert.addEventListener("change", () => { value.assert = assert.checked; mark(); refresh(); });
  const param = { type: value.type };
  const operands = { with: value };
  return node("div", "form-stack",
    node("div", "grid-two", field("比较类型", type), field("运算符", op)),
    node("div", "", node("h3", "", "左值"), bindingEditor(flow, index, operands, "left", param, mark)),
    node("div", "", node("h3", "", "右值"), bindingEditor(flow, index, operands, "right", param, mark)),
    node("label", "actions", assert, "判断为假时使工作流失败"));
}

function gateFields(flow, index, step, mark) {
  const conditions = flow.steps.slice(0, index).filter(candidate => candidate.condition);
  if (conditions.length === 0 && !step.when) return null;
  const options = [["", "总是执行"], ...conditions.map(candidate => [candidate.id, candidate.id])];
  if (step.when && !conditions.some(candidate => candidate.id === step.when.step)) {
    options.push([step.when.step, step.when.step + "（请调整顺序或重新选择）"]);
  }
  const source = select(options, step.when?.step || "");
  const expected = select([["true", "判断为真"], ["false", "判断为假"]], String(step.when?.pass ?? true));
  const expectedField = field("执行时机", expected);
  const update = () => {
    expectedField.hidden = !source.value;
    if (source.value) step.when = { step: source.value, pass: expected.value === "true" };
    else delete step.when;
    mark();
  };
  expectedField.hidden = !source.value;
  source.addEventListener("change", update);
  expected.addEventListener("change", update);
  return node("div", "grid-two", field("执行条件", source), expectedField);
}

function renderWorkspace() {
  const result = node("div", "form-stack");
  const error = errorBox();
  const create = button("在 EXE 旁创建便携工作区", async () => {
    create.disabled = true;
    showError(error);
    try {
      const workspace = await api("workspace", "POST");
      result.replaceChildren(node("p", "notice", "已复制当前配置。关闭工作台后，重新双击同目录的 EXE 即可打开便携工作区。"),
        node("pre", "", workspace.path));
    } catch (err) {
      showError(error, localError(err));
      create.disabled = false;
    }
  }, "primary");
  const steps = node("ol", "form-stack",
    node("li", "", "把 EXE、local-mcp-workspace.json、需要的脚本或 JAR 放在同一文件夹。"),
    node("li", "", "编辑本地工具时使用目录里的相对路径，例如 tools/report.py 和 tools/report.jar。"),
    node("li", "", "复制文件夹后打开目标机器上的 EXE，再到「客户端接入」复制新位置的配置。"));
  content.replaceChildren(heading("工作区", "把工具配置、脚本和流程放进同一个文件夹。"),
    node("section", "panel panel-pad form-stack",
      node("h2", "", state.portable ? "当前使用便携工作区" : "当前配置"),
      node("code", "subtle", state.path),
      !state.portable && node("div", "actions", create), error, result),
    node("section", "panel panel-pad client-card",
      node("h2", "", "如何迁移"), steps,
      node("p", "", "目标机器仍需能运行所选版本的 Python 或 Java，并能访问数据库。Windows 本机密码需重新填写，也可以使用环境变量。")));
}
