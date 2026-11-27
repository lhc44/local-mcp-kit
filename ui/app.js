"use strict";

const content = document.querySelector("#content");
const dialog = document.querySelector("#dialog");
const dialogContent = document.querySelector("#dialog-content");
const titles = { tools: "工具库", flows: "可视化编排", context: "资源与模板", stats: "调用统计", clients: "客户端接入", advanced: "高级模式" };
const kindNames = { cli: "命令行", python: "Python", jar: "Java JAR", flow: "工作流" };
const valueTypes = { string: "文本", integer: "整数", number: "数字", boolean: "布尔值" };
const validName = /^[a-z][a-z0-9_-]{0,63}$/;
const fragment = new URLSearchParams(location.hash.slice(1)).get("key");
if (fragment) {
  sessionStorage.setItem("dashboard-key", fragment);
  history.replaceState(null, "", location.pathname);
}
const sessionKey = sessionStorage.getItem("dashboard-key") || "";
const state = { page: "tools", config: null, revision: "", path: "", editor: null, rawDirty: false };
let toastTimer;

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

function field(label, control, help) {
  return node("label", "field", node("span", "", label), control, help && node("small", "", help));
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

async function api(route, method = "GET", data) {
  const response = await fetch("/api/" + route, {
    method,
    headers: { "X-Local-MCP-Key": sessionKey, "Content-Type": "application/json" },
    body: data === undefined ? undefined : JSON.stringify(data),
  });
  const result = json(await response.text());
  if (!response.ok) throw new Error(result.error || "请求失败");
  return result;
}

function updateSnapshot(snapshot) {
  state.config = snapshot.config;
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
    node("div", "", node("h1", "", title), node("p", "", description)),
    actions.length ? node("div", "actions", ...actions) : null);
}

function empty(icon, title, description, ...actions) {
  return node("section", "panel empty",
    node("span", "empty-icon", icon), node("h2", "", title), node("p", "", description),
    node("div", "actions", ...actions));
}

function page(pageName) {
  if (state.rawDirty || state.editor?.dirty) {
    if (!confirm("当前更改尚未保存。离开并舍弃这些更改？")) return;
  }
  state.page = pageName;
  state.editor = null;
  state.rawDirty = false;
  render();
}

document.querySelectorAll("[data-page]").forEach(el => {
  el.addEventListener("click", ev => {
    ev.preventDefault();
    if (state.config) page(el.dataset.page);
  });
});
addEventListener("beforeunload", ev => {
  if (state.rawDirty || state.editor?.dirty || dialog.open) ev.preventDefault();
});

function render() {
  document.querySelector("#breadcrumb").textContent = "工作台 / " + titles[state.page];
  document.querySelectorAll("nav [data-page]").forEach(el => {
    if (el.dataset.page === state.page) el.setAttribute("aria-current", "page");
    else el.removeAttribute("aria-current");
  });
  switch (state.page) {
    case "tools": renderTools(); break;
    case "flows": renderFlows(); break;
    case "context": renderContext(); break;
    case "stats": renderStats(); break;
    case "clients": renderClients(); break;
    case "advanced": renderAdvanced(); break;
  }
}

function openDialog(title, build) {
  dialogContent.replaceChildren(node("div", "panel-head", node("h2", "", title),
    button("关闭", () => dialog.close(), "small")));
  dialogContent.append(build());
  if (!dialog.open) dialog.showModal();
}

function toolCard(entry, isFlow = false) {
  const type = isFlow ? "flow" : entry.kind;
  return node("article", "panel tool-card",
    node("span", "tag " + type, kindNames[type]),
    node("h2", "", entry.name), node("p", "", entry.description),
    node("small", "caption", isFlow ? entry.steps.length + " 个步骤" : (Object.keys(entry.inputs || {}).length + " 个参数")),
    node("div", "actions",
      button(isFlow ? "打开编排" : "编辑", () => isFlow ? editFlow(entry) : editTool(entry), "small"),
      button("试运行", () => tryRun(state.config, entry), "small"),
      button("移除", () => removeEntry(entry.name, isFlow), "small danger")));
}

async function removeEntry(name, isFlow) {
  if (!confirm("移除 " + name + "？")) return;
  const draft = copy(state.config);
  const key = isFlow ? "flows" : "tools";
  draft[key] = draft[key].filter(item => item.name !== name);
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
  const head = heading("工具库", "把本机命令、Python 脚本和 JAR 注册成 MCP 工具。",
    items.length ? button("载入示例", loadSample) : null, button("＋ 添加工具", add, "primary"));
  const failure = errorBox();
  failure.id = "sample-error";
  if (!items.length) {
    content.replaceChildren(head, empty("▦", "还没有工具", "添加一个本机程序，或载入内置文本示例体验编排。",
      button("添加第一个工具", add, "primary"), button("载入示例", loadSample)), failure);
    return;
  }
  const search = input("", "搜索工具名称或说明", "search");
  search.setAttribute("aria-label", "搜索工具");
  const type = select([["all", "全部类型"], ...Object.entries(kindNames).filter(([, label]) => label !== kindNames.flow)], "all");
  type.setAttribute("aria-label", "工具类型");
  const list = node("div", "cards");
  const count = node("small", "subtle");
  const show = () => {
    const match = items.filter(item => (type.value === "all" || item.kind === type.value) &&
      (item.name + " " + item.description).toLowerCase().includes(search.value.trim().toLowerCase()));
    count.textContent = match.length + " 个工具";
    list.replaceChildren(...(match.length ? match.map(item => toolCard(item)) : [node("p", "", "没有匹配的工具。")]));
  };
  search.addEventListener("input", show);
  type.addEventListener("change", show);
  const typeWrap = node("div", "", type);
  content.replaceChildren(head, node("div", "toolbar", node("div", "", search), typeWrap, count), list, failure);
  show();
}

function readParams(rows) {
  const entries = {};
  for (const row of rows.children) {
    const controls = row.querySelectorAll("input, select");
    const [name, type, description] = Array.from(controls, el => el.value.trim());
    if (!validName.test(name)) throw new Error("参数名需以小写字母开头，可包含数字、下划线或连字符。");
    if (Object.hasOwn(entries, name)) throw new Error("重复参数：" + name);
    entries[name] = { type };
    if (description) entries[name].description = description;
  }
  return entries;
}

function parameterEditor(inputs, options = {}) {
  const rows = node("div");
  const addRow = (name = "", data = { type: "string" }) => {
    const n = input(name, "如 text");
    const t = select(Object.entries(valueTypes), data.type);
    const d = input(data.description, "参数说明");
    const row = node("div", "param-row", field("参数名", n), field("类型", t), field("说明", d),
      button("×", () => { row.remove(); options.changed?.(); }, "small danger", "删除参数"));
    row.addEventListener("input", () => options.changed?.());
    rows.append(row);
    return n;
  };
  for (const [name, data] of Object.entries(inputs || {})) addRow(name, data);
  return {
    element: node("div", "", rows, button("＋ 添加参数", () => { addRow().focus(); options.changed?.(); }, "small")),
    read: () => readParams(rows),
  };
}

function checkIdentity(name, description) {
  if (!validName.test(name)) throw new Error("名称需以小写字母开头，可包含数字、下划线或连字符。");
  if (!description.trim()) throw new Error("请输入工具或工作流说明。");
}

function withEntry(key, entry, previous) {
  const config = copy(state.config);
  const list = config[key];
  const position = list.findIndex(item => item.name === previous);
  if (position >= 0) list[position] = entry;
  else list.push(entry);
  return config;
}

function editTool(original) {
  openDialog(original ? "编辑工具" : "添加工具", () => {
    const source = original || {};
    const name = input(source.name, "如 normalize_text");
    name.readOnly = Boolean(original);
    const description = input(source.description, "如 整理文本中的空白");
    const type = select([["cli", "命令行程序"], ["python", "Python 脚本"], ["jar", "可执行 JAR"]], source.kind || "cli");
    const target = input(source.target);
    const targetField = field("", target, " ");
    const args = textarea((source.args || []).join("\n"), "如 --version");
    const runtime = input(source.runtime, "默认从 PATH 查找");
    const runtimeField = field("解释器路径", runtime);
    const launchHelp = {
      cli: ["可执行程序", "如 whoami.exe 或 C:\\Tools\\tool.exe", "已在 PATH 中的程序可只填名称。其他程序请填完整路径。"],
      python: ["Python 脚本路径", "如 C:\\Tools\\script.py", "会用 Python 启动此脚本。脚本相对路径以配置文件目录为起点。"],
      jar: ["JAR 文件路径", "如 C:\\Tools\\tool.jar", "会用 Java 的 -jar 参数启动。JAR 相对路径以配置文件目录为起点。"],
    };
    const syncType = () => {
      const [label, placeholder, hint] = launchHelp[type.value];
      runtimeField.hidden = type.value === "cli";
      runtime.placeholder = type.value === "jar" ? "默认使用 PATH 中的 java" : "默认使用 PATH 中的 python";
      targetField.querySelector("span").textContent = label;
      targetField.querySelector("small").textContent = hint;
      target.placeholder = placeholder;
    };
    type.addEventListener("change", syncType);
    syncType();
    const argJSON = textarea(pretty(source.args || []), "[]", 3, "code");
    const exactArgs = input("", "", "checkbox");
    const hasMultiline = (source.args || []).some(line => /[\r\n]/.test(line) || !line.trim());
    exactArgs.checked = hasMultiline;
    const argField = field("命令行参数", args, "每行一个参数。不需要参数时留空。用 {{input.参数名}} 填入调用时提供的值。");
    const exactField = field("参数数组 JSON", argJSON, "用于空参数、参数内换行和其他需要逐字保留的参数。");
    exactField.hidden = !hasMultiline;
    argField.hidden = hasMultiline;
    exactArgs.addEventListener("change", () => {
      if (exactArgs.checked && !hasMultiline) argJSON.value = pretty(args.value.split(/\r?\n/).filter(line => line.trim()));
      exactField.hidden = !exactArgs.checked;
      argField.hidden = exactArgs.checked;
    });
    const cwd = input(source.cwd, "默认使用配置文件所在目录");
    const stdin = textarea(source.stdin || "", "{{input.text}}");
    const timeout = input(source.timeoutSeconds || "", "默认 30", "number");
    const encoding = select([["", "UTF-8（默认）"], ["gbk", "GBK"], ["gb18030", "GB18030"]], source.encoding === "utf-8" ? "" : source.encoding || "");
    const parameters = parameterEditor(source.inputs);
    const advanced = node("details", "", node("summary", "", "高级选项"),
      node("div", "form-stack",
        runtimeField,
        field("工作目录", cwd),
        field("标准输入模板 stdin", stdin, "适用于从标准输入读取文本或数据的程序。"),
        node("div", "grid-two", field("超时秒数", timeout), field("输出编码", encoding)),
        node("label", "actions", exactArgs, "使用参数数组 JSON"),
        exactField));
    advanced.open = hasMultiline;
    const error = errorBox();
    const build = () => {
      const toolName = name.value.trim();
      checkIdentity(toolName, description.value);
      if (!target.value.trim()) throw new Error("请输入本机程序或脚本路径。");
      const argumentList = exactArgs.checked ? json(argJSON.value) : args.value.split(/\r?\n/).filter(line => line.trim());
      if (!Array.isArray(argumentList) || argumentList.some(value => typeof value !== "string")) throw new Error("命令行参数需为字符串数组。");
      const tool = { name: toolName, description: description.value.trim(), kind: type.value,
        target: target.value.trim(), args: argumentList, inputs: parameters.read() };
      if (type.value !== "cli" && runtime.value.trim()) tool.runtime = runtime.value.trim();
      if (cwd.value.trim()) tool.cwd = cwd.value.trim();
      if (stdin.value) tool.stdin = stdin.value;
      if (timeout.value) tool.timeoutSeconds = Number(timeout.value);
      if (encoding.value) tool.encoding = encoding.value;
      return { tool, config: withEntry("tools", tool, source.name) };
    };
    const preview = node("div", "form-stack");
    function clearPreview() {
      preview.replaceChildren();
    }
    const check = button("检查启动配置", async () => {
      check.disabled = true;
      showError(error);
      clearPreview();
      const revision = JSON.stringify(Array.from(dialogContent.querySelectorAll("input, textarea, select"), el => [el.value, el.checked]));
      try {
        const result = await api("check-tool", "POST", build().tool);
        const current = JSON.stringify(Array.from(dialogContent.querySelectorAll("input, textarea, select"), el => [el.value, el.checked]));
        if (preview.isConnected && revision === current) {
          preview.replaceChildren(node("p", "notice", "已找到程序。检查过程未启动程序。"),
            node("pre", "", "程序  " + result.executable + "\n参数  " + JSON.stringify(result.arguments) + "\n工作目录  " + result.cwd));
        }
      } catch (err) {
        showError(error, localError(err));
      } finally {
        check.disabled = false;
      }
    });
    const submit = button("保存工具", async () => {
      submit.disabled = true;
      showError(error);
      try {
        await save(build().config);
        dialog.close();
        render();
      } catch (err) {
        showError(error, localError(err));
      } finally {
        submit.disabled = false;
      }
    }, "primary");
    const form = node("div", "form-stack",
      node("div", "grid-two", field("工具名称", name), field("程序类型", type)),
      field("工具说明", description), targetField,
      argField, node("div", "", node("h3", "", "MCP 入参"), parameters.element),
      advanced, error, preview, node("div", "dialog-footer", button("取消", () => dialog.close()), check, submit));
    form.addEventListener("input", clearPreview);
    form.addEventListener("change", clearPreview);
    return form;
  });
}

function localError(error) {
  const text = error.message || String(error);
  if (text.includes("invalid or duplicate name")) return "名称格式无效或已存在。请检查工具名或步骤 ID。\n" + text;
  if (text.includes("reference must point to a previous step")) return "引用只能指向排在当前步骤之前的步骤。\n" + text;
  if (text.includes("unknown registered tool")) return "此工具仍被工作流引用，或引用的工具已不存在。\n" + text;
  if (text.includes("missing mapping")) return "请为步骤的每个必填参数选择来源。\n" + text;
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

function valueControl(type, value) {
  if (type === "boolean") return select([["false", "否"], ["true", "是"]], String(value ?? false));
  if (typeof JSON.isRawJSON === "function" && JSON.isRawJSON(value)) return input(JSON.stringify(value), "设置数值");
  return input(value ?? "", type === "string" ? "输入文本" : "设置数值");
}

function showRunResult(element, data) {
  const { result, elapsedMs } = data;
  const timing = " · " + elapsedMs + " ms · 退出码 " + result.exitCode;
  const sections = [];
  if (result.stdout) sections.push(node("h3", "", "标准输出"), node("pre", "", result.stdout));
  if (result.stderr) sections.push(node("h3", "", "标准错误"), node("pre", "", result.stderr));
  if (result.completedSteps?.length) sections.push(node("p", "", "已完成 " + result.completedSteps.join(" → ")));
  if (result.failedStep) sections.push(node("p", "error", "失败步骤 " + result.failedStep));
  if (result.truncated) sections.push(node("p", "notice", "输出已截断。"));
  element.replaceChildren(node("div", result.error ? "error" : "notice",
    (result.error ? "执行失败" : "执行成功") + timing),
    result.error && node("p", "", result.error), ...sections);
}

function tryRun(config, entry) {
  openDialog("试运行 " + entry.name, () => {
    const controls = Object.entries(entry.inputs || {}).map(([name, param]) =>
      [name, param, valueControl(param.type, entry.name === "text_pipeline" && name === "text" ? "你好   local MCP" : undefined)]);
    const error = errorBox();
    const result = node("div", "form-stack");
    const run = button("执行", async () => {
      run.disabled = true;
      run.textContent = "运行中…";
      showError(error);
      result.replaceChildren();
      try {
        const args = Object.fromEntries(controls.map(([name, param, ctrl]) => [name, toolValue(ctrl.value, param.type)]));
        showRunResult(result, await api("run", "POST", { config, name: entry.name, arguments: args }));
      } catch (err) {
        showError(error, localError(err));
      } finally {
        run.disabled = false;
        run.textContent = "执行";
      }
    }, "primary");
    return node("div", "form-stack",
      node("p", "", "试运行会实际启动所选程序，并显示本次耗时及输出。"),
      ...controls.map(([name, param, control]) => field(name, control, param.description)),
      node("div", "actions", run), error, result);
  });
}

function renderFlows() {
  if (state.editor) {
    renderFlowEditor();
    return;
  }
  const flows = state.config.flows;
  const create = () => editFlow(null);
  const head = heading("可视化编排", "把多个本机工具连成一个可调用的 MCP 工作流。",
    flows.length ? button("载入示例", loadSample) : null, button("＋ 新建工作流", create, "primary"));
  const failure = errorBox();
  failure.id = "sample-error";
  if (!flows.length) {
    content.replaceChildren(head, empty("⌘", "还没有工作流", "选择已注册的工具安排执行顺序，或载入示例查看如何传递输出。",
      button("新建工作流", create, "primary"), button("载入示例", loadSample)), failure);
    return;
  }
  content.replaceChildren(head, node("div", "cards", ...flows.map(flow => toolCard(flow, true))), failure);
}

function editFlow(original) {
  state.page = "flows";
  state.editor = {
    before: original?.name,
    flow: copy(original || { name: "", description: "", inputs: {}, steps: [] }),
    selected: 0, dirty: false,
  };
  render();
}

function renderFlowEditor() {
  const editor = state.editor;
  const flow = editor.flow;
  const name = input(flow.name, "如 text_pipeline");
  name.readOnly = Boolean(editor.before);
  const description = input(flow.description, "说明工作流的用途");
  const timeout = input(flow.timeoutSeconds || "", "默认 120", "number");
  const mark = () => { editor.dirty = true; };
  const params = parameterEditor(flow.inputs, { changed: mark });
  const errors = errorBox();
  const toolOptions = state.config.tools.map(tool => [tool.name, tool.name + " · " + kindNames[tool.kind]]);
  const getTool = step => state.config.tools.find(tool => tool.name === step.tool);
  const canvas = node("div", "canvas");
  canvas.setAttribute("aria-label", "工作流步骤");
  const inspector = node("section", "panel panel-pad form-stack");
  let grabbed = null;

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
  [name, description, timeout].forEach(control => control.addEventListener("input", mark));
  params.element.addEventListener("change", refreshInspector);

  function choose(index) {
    editor.selected = index;
    drawCanvas();
    refreshInspector();
  }

  function reorder(from, to) {
    if (from === to || from < 0 || to < 0 || from >= flow.steps.length || to >= flow.steps.length) return;
    flow.steps.splice(to, 0, flow.steps.splice(from, 1)[0]);
    mark();
    choose(to);
  }

  function drawCanvas() {
    const start = node("div", "start-node", "工作流输入");
    const end = node("div", "end-node", "返回最后一步的结果");
    const connector = () => {
      const el = node("div", "connector");
      el.setAttribute("aria-hidden", "true");
      return el;
    };
    canvas.replaceChildren(start);
    flow.steps.forEach((step, index) => {
      const handle = node("span", "drag-handle", "⠿");
      handle.title = "拖动排序";
      handle.draggable = true;
      handle.addEventListener("dragstart", ev => {
        grabbed = index;
        ev.dataTransfer.effectAllowed = "move";
        ev.dataTransfer.setData("text/plain", String(index));
      });
      handle.addEventListener("dragend", () => { grabbed = null; });
      const title = button("", () => choose(index));
      title.className = "step-select";
      title.setAttribute("aria-pressed", String(index === editor.selected));
      title.append(node("strong", "", step.tool), node("small", "", step.id + " · " + kindNames[getTool(step)?.kind]));
      const up = button("↑", () => reorder(index, index - 1), "small", "上移 " + step.id);
      const down = button("↓", () => reorder(index, index + 1), "small", "下移 " + step.id);
      up.disabled = index === 0;
      down.disabled = index === flow.steps.length - 1;
      const row = node("div", "step-node" + (index === editor.selected ? " selected" : ""), handle, title, up, down);
      row.addEventListener("dragover", ev => {
        if (grabbed !== null) { ev.preventDefault(); row.classList.add("drop"); }
      });
      row.addEventListener("dragleave", () => row.classList.remove("drop"));
      row.addEventListener("drop", ev => {
        ev.preventDefault();
        row.classList.remove("drop");
        const from = grabbed;
        grabbed = null;
        if (from !== null) reorder(from, index);
      });
      canvas.append(connector(), row);
    });
    canvas.append(connector(), end);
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
      for (const item of flow.steps) {
        for (const binding of Object.values(item.with || {})) {
          if (binding?.step === step.id) binding.step = next;
        }
      }
      step.id = next;
      mark();
      drawCanvas();
      drawInspector();
    });
    step.with ||= {};
    const bindings = Object.entries(tool?.inputs || {}).map(([key, param]) =>
      bindingEditor(flow, editor.selected, step, key, param, mark));
    const remove = button("移除此步骤", () => {
      const used = flow.steps.some(item => Object.values(item.with || {}).some(binding => binding?.step === step.id));
      if (used && !confirm("后续步骤仍引用此步骤。移除后需要重新绑定这些参数。继续？")) return;
      flow.steps.splice(editor.selected, 1);
      mark();
      choose(Math.max(0, Math.min(editor.selected, flow.steps.length - 1)));
    }, "small danger");
    inspector.replaceChildren(node("div", "panel-head", node("h2", "", "步骤设置"), remove),
      field("步骤 ID", stepName), renameError, node("p", "", tool?.description),
      node("h3", "", "参数绑定"), ...(bindings.length ? bindings : [node("p", "", "这个工具没有必填参数。")]));
  }

  const picker = select([["", "选择要加入的本机工具"], ...toolOptions], "");
  picker.setAttribute("aria-label", "选择要加入的本机工具");
  const add = button("＋ 加入步骤", () => {
    if (!picker.value) return;
    let number = 1;
    while (flow.steps.some(step => step.id === "step_" + number)) number++;
    flow.steps.push({ id: "step_" + number, tool: picker.value, with: {} });
    mark();
    choose(flow.steps.length - 1);
  });
  add.disabled = true;
  picker.disabled = !toolOptions.length;
  picker.addEventListener("change", () => { add.disabled = !picker.value; });
  const build = () => {
    update();
    checkIdentity(flow.name, flow.description);
    if (!flow.steps.length) throw new Error("请至少加入一个工具步骤。");
    return withEntry("flows", flow, editor.before);
  };
  const run = button("试运行", () => {
    try {
      tryRun(build(), flow);
    } catch (err) {
      showError(errors, err);
    }
  });
  const saveFlow = button("保存工作流", async () => {
    saveFlow.disabled = true;
    showError(errors);
    try {
      await save(build());
      editor.before = flow.name;
      editor.dirty = false;
      name.readOnly = true;
    } catch (err) {
      showError(errors, localError(err));
    } finally {
      saveFlow.disabled = false;
    }
  }, "primary");
  const metadata = node("section", "panel panel-pad form-stack flow-header",
    node("div", "grid-three", field("工作流名称", name), field("工作流说明", description), field("总超时秒数", timeout)),
    node("details", "", node("summary", "", "工作流输入参数"), node("div", "form-stack", params.element)));
  metadata.querySelector("details").open = Boolean(Object.keys(flow.inputs || {}).length);
  content.replaceChildren(
    heading(editor.before || "新建工作流", "按顺序执行。点击步骤设置参数，拖动或用箭头调整顺序。",
      button("返回列表", () => page("flows")), run, saveFlow),
    metadata, errors,
    node("div", "editor-split", node("section", "panel panel-pad",
      node("div", "panel-head", node("h2", "", "流程画布")), canvas,
      toolOptions.length ? node("div", "grid-two flow-add", picker, add) :
        node("div", "flow-add", button("前往工具库添加工具", () => page("tools")))), inspector));
  drawCanvas();
  drawInspector();
}

function bindingEditor(flow, index, step, key, param, mark) {
  const earlier = flow.steps.slice(0, index);
  const current = step.with[key];
  const kind = current?.input ? "input" : current?.step ? "output" : current === undefined ? "" : "literal";
  const choices = [["", "选择数据来源"], ["literal", "固定值"]];
  if (Object.keys(flow.inputs || {}).length || kind === "input") choices.push(["input", "工作流输入"]);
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
      const value = valueControl(param.type, previous?.input || previous?.step ? "" : previous);
      const error = errorBox();
      const apply = () => {
        try { assign(toolValue(value.value, param.type)); showError(error); }
        catch (err) { assign(undefined); showError(error, err); }
      };
      value.addEventListener("input", apply);
      if (previous === undefined) apply();
      options.append(field("固定值", value), error);
    }
    if (mode.value === "input") {
      const candidates = Object.entries(flow.inputs || {}).filter(([, p]) =>
        p.type === param.type || (p.type === "integer" && param.type === "number"));
      const choose = select([["", "选择工作流入参"], ...candidates.map(([name]) => [name, name])], previous?.input || "");
      if (!choose.value && previous?.input) {
        const stale = node("option", "", previous.input + "（请重新绑定）");
        stale.value = previous.input;
        choose.append(stale);
        choose.value = previous.input;
      }
      choose.addEventListener("change", () => assign(choose.value ? { input: choose.value } : undefined));
      options.append(field("工作流入参", choose));
    }
    if (mode.value === "output") {
      const ids = [["", "选择前序步骤"], ...earlier.map(item => [item.id, item.id + " · " + item.tool])];
      if (previous?.step && !earlier.some(item => item.id === previous.step)) ids.push([previous.step, previous.step + "（请调整顺序或重新绑定）"]);
      const source = select(ids, previous?.step || "");
      const outputs = [["json", "JSON 值或字段"]];
      if (param.type === "string") outputs.unshift(["stdout", "标准输出"], ["stderr", "标准错误"]);
      const stream = select(outputs, previous?.output || (param.type === "string" ? "stdout" : "json"));
      const jsonField = input(previous?.field, "留空读取整个 JSON 标量");
      const jsonLabel = field("顶层 JSON 字段", jsonField);
      const apply = () => {
        jsonLabel.hidden = stream.value !== "json";
        if (!source.value) { assign(undefined); return; }
        const value = { step: source.value, output: stream.value };
        if (stream.value === "json" && jsonField.value !== "") value.field = jsonField.value;
        assign(value);
      };
      source.addEventListener("change", apply);
      stream.addEventListener("change", apply);
      jsonField.addEventListener("input", apply);
      jsonLabel.hidden = stream.value !== "json";
      options.append(field("输出来自", source), field("输出类型", stream), jsonLabel);
    }
  }
  mode.addEventListener("change", () => { assign(undefined); fields(); });
  fields();
  return node("div", "binding", node("div", "", node("code", "", key), node("span", "subtle", " · " + valueTypes[param.type])),
    field("数据来源", mode), options);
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
      node("p", "subtle", state.path), raw, errors, upload));
}

api("catalog").then(snapshot => {
  updateSnapshot(snapshot);
  render();
}).catch(error => content.replaceChildren(
  heading("无法连接本地工作台", "请打开程序控制台显示的完整链接。"),
  node("p", "error", error.message)));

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

function renderContext() {
  const sections = Object.entries(contextTypes).map(([key, info]) => {
    const entries = state.config[key] || [];
    return node("section", "panel panel-pad client-card",
      node("div", "panel-head", node("h2", "", info.label),
        button("＋ 添加" + info.label, () => editContext(key), "primary")),
      node("p", "", info.description),
      entries.length ? node("div", "cards", ...entries.map(entry => node("article", "panel tool-card",
        node("h3", "", entry.name), node("p", "", entry.description),
        node("code", "subtle", key === "resources" ? "local-mcp-kit://resource/" + entry.name : "/local_mcp_kit:" + entry.name),
        node("div", "actions",
          button("编辑", () => editContext(key, entry), "small"),
          button("移除", () => deleteContext(key, entry), "small danger"))))) :
        node("p", "notice", "还没有" + info.label + "。"));
  });
  content.replaceChildren(heading("资源与模板", "管理可共享的上下文和斜杠提示入口。"), ...sections);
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
  if (!confirm("移除 " + item.name + "？")) return;
  const config = copy(state.config);
  config[key] = config[key].filter(entry => entry.name !== item.name);
  try {
    await save(config);
    renderContext();
  } catch (err) {
    openDialog("无法移除", () => node("p", "error", localError(err)));
  }
}

function editContext(key, original) {
  const info = contextTypes[key];
  const resource = key === "resources";
  openDialog((original ? "编辑" : "添加") + info.label, () => {
    const name = input(original?.name, info.name);
    const description = input(original?.description, "简要描述用途");
    const mimeOptions = [["text/plain", "纯文本"], ["text/markdown", "Markdown"], ["application/json", "JSON"]];
    if (original?.mimeType && !mimeOptions.some(([value]) => value === original.mimeType)) {
      mimeOptions.push([original.mimeType, original.mimeType]);
    }
    const mime = select(mimeOptions, original?.mimeType || "text/plain");
    const text = textarea((resource ? original?.text : original?.template) || "", info.help, 8, "code");
    const error = errorBox();
    const actions = node("div", "actions");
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
      const target = select([["", "选择工具或工作流"], ...tools.map(tool => [tool.name, tool.name])], "");
      target.setAttribute("aria-label", "绑定的工具");
      const fill = button("生成调用模板", () => {
        const item = tools.find(tool => tool.name === target.value);
        if (!item) return;
        if (text.value.trim() && !confirm("替换当前模板正文？")) return;
        if (!name.value) name.value = item.name;
        if (!description.value) description.value = item.description;
        const parameters = Object.keys(item.inputs || {}).map(arg => arg + " = {{input." + arg + "}}");
        text.value = "使用 MCP 工具 " + item.name + " 完成此请求，并返回工具结果。" +
          (parameters.length ? "\n\n传给工具的参数：\n" + parameters.join("\n") : "");
      }, "small");
      const pick = node("div", "grid-two", target, fill);
      if (tools.length) actions.append(pick);
    }
    const apply = button("保存" + info.label, async () => {
      apply.disabled = true;
      showError(error);
      try {
        const label = name.value.trim();
        checkIdentity(label, description.value);
        const entry = { name: label, description: description.value.trim() };
        if (resource) {
          entry.mimeType = mime.value || original?.mimeType || "text/plain";
          entry.text = text.value;
        } else {
          entry.template = text.value;
          entry.inputs = Object.fromEntries([...text.value.matchAll(/\{\{input\.([a-z][a-z0-9_-]{0,63})\}\}/g)]
            .map(match => [match[1], (original?.inputs || {})[match[1]] || ""]));
        }
        await save(applyNameChange(copy(state.config), key, original?.name, entry));
        dialog.close();
        renderContext();
      } catch (err) {
        showError(error, localError(err));
      } finally {
        apply.disabled = false;
      }
    }, "primary");
    return node("div", "form-stack", node("div", "grid-two", field("名称", name), field("说明", description)),
      resource && field("内容类型", mime), actions,
      field(resource ? "资源内容" : "模板正文", text, info.help), error,
      node("div", "dialog-footer", button("取消", () => dialog.close()), apply));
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

function openPalette() {
  if (!state.config || dialog.open) return;
  const tools = [...state.config.flows.map(item => [item, "工作流"]), ...state.config.tools.map(item => [item, kindNames[item.kind]])];
  openDialog("运行命令", () => {
    const search = input("", "输入名称，如 /text_pipeline", "search");
    search.setAttribute("aria-label", "查找运行命令");
    const matches = node("div", "form-stack");
    let filtered = [];
    const draw = () => {
      const query = search.value.toLowerCase().trim().replace(/^\//, "");
      filtered = tools.filter(([tool]) => (tool.name + " " + tool.description).toLowerCase().includes(query));
      matches.replaceChildren(...(filtered.length ? filtered.map(([tool, label]) =>
        button("/" + tool.name + " · " + label, () => tryRun(state.config, tool))) : [node("p", "", "没有匹配的命令。")]));
    };
    search.addEventListener("input", draw);
    search.addEventListener("keydown", ev => {
      if (ev.key === "Enter" && filtered.length === 1) {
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
  if (ev.key === "/" && !ev.ctrlKey && !ev.altKey && !ev.metaKey && !dialog.open &&
      !ev.target.closest("input, textarea, select, [contenteditable]")) {
    ev.preventDefault();
    openPalette();
  }
});
