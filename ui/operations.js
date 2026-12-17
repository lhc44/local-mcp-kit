"use strict";

function entrySearch(items, isFlow) {
  const search = input("", isFlow ? "搜索名称、用途、分组或标签" : "搜索名称、别名、用途、分组或标签", "search");
  search.setAttribute("aria-label", isFlow ? "搜索工作流" : "搜索工具");
  const type = select([["", "全部类型"], ...Object.entries(kindNames).filter(([key]) => key !== "flow")], "");
  type.setAttribute("aria-label", "工具类型");
  const groups = [...new Set(items.map(item => item.group).filter(Boolean))].sort();
  const group = select([["", "全部分组"], ["ungrouped", "未分组"], ...groups.map(value => ["group:" + value, value])], "");
  group.setAttribute("aria-label", "按分组筛选");
  const exposure = select([["", "全部发布状态"], ["published", "已发布到 MCP"], ["local", "仅本机"]], "");
  exposure.setAttribute("aria-label", "发布状态");
  const count = node("small", "subtle");
  count.setAttribute("role", "status");
  const list = node("div", "cards tool-list");
  function show() {
    const words = search.value.toLowerCase().trim().split(/\s+/).filter(Boolean);
    const match = items.filter(item => {
      const text = [item.name, item.title, item.description, item.group, ...(item.tags || [])].join(" ").toLowerCase();
      return words.every(word => text.includes(word)) &&
        (isFlow || !type.value || item.kind === type.value) &&
        (!group.value || (item.group ? "group:" + item.group : "ungrouped") === group.value) &&
        (!exposure.value || (item.localOnly ? "local" : "published") === exposure.value);
    });
    count.textContent = match.length + (isFlow ? " 个工作流" : " 个工具");
    list.replaceChildren(...(match.length ? match.map(item => toolCard(item, isFlow)) : [node("p", "", "没有匹配的条目。")]));
  }
  search.addEventListener("input", show);
  for (const control of [type, group, exposure]) control.addEventListener("change", show);
  show();
  return [node("div", "toolbar", node("div", "", search), !isFlow && node("div", "", type),
    node("div", "", group), node("div", "", exposure), count), list];
}

function entrySettings(entry, isFlow) {
  openDialog(entryTitle(entry) + " · 分组与发布", () => {
    const group = input(entry.group || "", "如 订单、开发工具");
    const tags = input((entry.tags || []).join(", "), "多个标签用逗号分隔");
    const local = input("", "", "checkbox");
    local.checked = Boolean(entry.localOnly);
    const saveDetails = input("", "", "checkbox");
    saveDetails.checked = Boolean(entry.saveDetails);
    const example = textarea(entry.example ? pretty(entry.example) : "", '{"statement":"示例文本"}', 4, "code");
    const error = errorBox();
    const commit = button("保存设置", async () => {
      commit.disabled = true;
      try {
        const updated = { ...entry, group: group.value.trim(),
          tags: [...new Set(tags.value.split(/[,，]/).map(tag => tag.trim()).filter(Boolean))],
          localOnly: local.checked, saveDetails: saveDetails.checked };
        if (isFlow) {
          if (example.value.trim()) updated.example = json(example.value);
          else delete updated.example;
        }
        await save(withEntry(keyForEntry(isFlow), updated, entry.name));
        dialog.close();
        render();
      } catch (err) {
        showError(error, localError(err));
      } finally {
        commit.disabled = false;
      }
    }, "primary");
    return node("div", "form-stack",
      node("div", "grid-two", field("分组", group), field("标签", tags)),
      node("label", "actions", local, "仅本机使用，从 MCP 清单与调用入口隐藏"),
      isFlow && node("p", "caption", "发布后，MCP 客户端用工作流标识调用整个流程。流程内部仍可使用已设为「仅本机」的工具。"),
      node("label", "actions", saveDetails, isFlow ? "保留本工作流的参数、输出和逐步详情" : "保留本工具的运行参数和输出"),
      isFlow && field("试运行示例参数（JSON）", example, "留空则不预填。导出工作流包会携带这里填写的示例。"),
      error, node("div", "dialog-footer", button("取消", () => dialog.close()), commit));
  });
}

function dependenciesDialog() {
  openDialog("依赖检查", () => {
    const body = node("div", "form-stack", node("p", "", "正在检查…"));
    api("dependencies").then(items => {
      body.replaceChildren(node("p", "", "启动前检查程序、运行时和工作目录。MySQL 连通性可在「开发连接」测试。"),
        ...items.map(item => node("div", "context-row", node("code", "", item.name),
          node("span", item.problem ? "error" : "notice", item.problem || (item.kind === "mysql" ? "已绑定 " + item.connection : "已找到依赖")))));
    }).catch(err => body.replaceChildren(node("p", "error", localError(err))));
    return body;
  });
}

function toolPresets() {
  const presets = [
    ["PowerShell 版本", { name: "powershell_version", description: "查看 PowerShell 版本", kind: "cli",
      shell: "powershell", command: "$PSVersionTable.PSVersion.ToString()" }],
    ["Python 脚本", { name: "python_script", description: "运行本地 Python 脚本", kind: "python", target: "" }],
    ["可执行 JAR", { name: "java_jar", description: "运行本地 Java JAR", kind: "jar", target: "" }],
    ["MySQL 连通测试查询", { name: "mysql_select_one", description: "检查 MySQL 查询能否执行", sql: "SELECT 1 AS connected" }],
  ];
  openDialog("工具预设", () => node("div", "form-stack", ...presets.map(([label, entry]) =>
    node("div", "context-row", node("div", "", node("strong", "", label), node("p", "", entry.description)),
      button("使用", () => entry.kind ? editTool(null, entry) : editQuery(null, undefined, entry), "small", "使用 " + label)))));
}

function downloadText(name, value, type = "text/plain;charset=utf-8") {
  const url = URL.createObjectURL(new Blob([value], { type }));
  const link = node("a");
  link.href = url;
  link.download = name;
  link.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

async function packAssets(files) {
  if (files.length > 32) throw new Error("一个包最多附带 32 个文件。");
  let total = 0;
  const items = {};
  for (const file of files) {
    total += file.size;
    if (total > 12 * 1024 * 1024) throw new Error("附带文件总计不能超过 12 MiB。");
    if (Object.hasOwn(items, file.name)) throw new Error("存在重名的附带文件。");
    const bytes = new Uint8Array(await file.arrayBuffer());
    const chunks = [];
    for (let i = 0; i < bytes.length; i += 8192) {
      chunks.push(String.fromCharCode(...bytes.subarray(i, i + 8192)));
    }
    Object.defineProperty(items, file.name, { value: btoa(chunks.join("")), enumerable: true });
  }
  return items;
}

function exportWorkflowPack(entry) {
  openDialog("导出工作流包", () => {
    const files = input("", "", "file");
    files.multiple = true;
    const error = errorBox();
    const commit = button("导出 " + entry.name, async () => {
      commit.disabled = true;
      try {
        const pack = await api("packs/export", "POST", { flow: entry.name, files: await packAssets(files.files) });
        downloadText(entry.name + ".mcpkit.json", pretty(pack) + "\n", "application/json");
        dialog.close();
        toast("工作流包已导出。");
      } catch (err) {
        showError(error, localError(err));
      } finally {
        commit.disabled = false;
      }
    }, "primary");
    return node("div", "form-stack",
      node("p", "", "包内包含此流程使用的工具、Python 脚本或 JAR、提示模板、资源及示例参数。MySQL 连接需在导入时重新绑定。"),
      field("附加文件", files, "可加入被脚本读取的本地文件。导入会将这些文件放在同一个目录。"),
      error, node("div", "dialog-footer", button("取消", () => dialog.close()), commit));
  });
}

function workflowPacks() {
  openDialog("导入工作流包", () => {
    const files = input("", "", "file");
    files.accept = ".json,application/json";
    const error = errorBox();
    files.addEventListener("change", async () => {
      showError(error);
      const file = files.files[0];
      if (!file) return;
      try {
        if (file.size > 20 * 1024 * 1024) throw new Error("工作流包不能超过 20 MiB。");
        await previewWorkflowPack(json(await file.text()));
      } catch (err) {
        showError(error, localError(err));
      } finally {
        files.value = "";
      }
    });
    return node("div", "form-stack", field("选择 .mcpkit.json 文件", files), error);
  });
}

async function previewWorkflowPack(pack) {
  const revision = state.revision;
  const bindings = { connections: {}, tools: {} };
  const first = await api("packs/preview", "POST", { pack, bindings });
  openDialog("导入预览 · " + first.flow, () => {
    const report = node("div", "form-stack");
    const error = errorBox();
    const connections = node("div", "form-stack");
    const paths = node("details", "", node("summary", "", "调整本机程序、运行时或工作目录"));
    let checkID = 0;
    const commit = button("导入工作流", async () => {
      commit.disabled = true;
      try {
        const result = await api("packs/import", "POST", { pack, bindings, revision });
        updateSnapshot(result);
        dialog.close();
        editFlow(state.config.flows.find(flow => flow.name === result.flow));
        toast("工作流已导入，可试运行。");
      } catch (err) {
        showError(error, localError(err));
        commit.disabled = false;
      }
    }, "primary");
    function draw(plan) {
      const names = plan.files || [];
      const conflicts = plan.conflicts || [];
      const issues = plan.tools.filter(item => item.problem).length;
      commit.disabled = conflicts.length > 0 || (plan.connections || []).some(slot => !bindings.connections[slot]);
      report.replaceChildren(...[
        node("p", "", plan.description),
        node("ol", "pack-order", ...(plan.steps || []).map(step =>
          node("li", "", node("code", "", step.id), step.tool && " · " + step.tool))),
        conflicts.length ? node("p", "error", "存在同名且内容不同的条目：" + conflicts.join("、")) : null,
        issues ? node("p", "notice", "有 " + issues + " 项依赖待配置。导入后可在工具库修改。") : null,
        names.length ? node("p", "subtle", "附带文件 " + names.join("、")) : null,
        ...plan.tools.map(item => node("details", "binding pack-command",
          node("summary", "", item.name + (item.problem ? " · 待配置" : "")),
          item.problem && node("p", "error", item.problem),
          item.script && node("pre", "", item.script),
          item.command && node("pre", "", pretty(item.command)),
          item.cwd && node("p", "subtle", "工作目录 " + item.cwd),
          item.stdin && node("pre", "", "标准输入\n" + item.stdin),
          item.sql && node("pre", "", item.sql)))].filter(Boolean));
    }
    async function recheck() {
      const job = ++checkID;
      commit.disabled = true;
      showError(error);
      try {
        const plan = await api("packs/preview", "POST", { pack, bindings });
        if (job === checkID) draw(plan);
      } catch (err) {
        if (job === checkID) showError(error, localError(err));
      }
    }
    for (const slot of first.connections || []) {
      const selection = select([["", "选择本机连接"], ...(state.config.mysql || []).map(connection => [connection.name, connection.name])], "");
      onChange(selection, value => {
        bindings.connections[slot] = value;
        void recheck();
      }, "change");
      connections.append(field("MySQL 连接 " + slot, selection, "", true));
    }
    for (const tool of pack.catalog.tools.filter(item => item.kind !== "mysql")) {
      const controls = [["target", "程序或脚本"], ["runtime", "解释器"], ["cwd", "工作目录"]]
        .filter(([key]) => key !== "runtime" || tool.kind !== "cli").map(([key, label]) => {
          const control = input("", tool[key] || "保留包内设置");
          control.addEventListener("input", () => {
            bindings.tools[tool.name] ||= {};
            if (control.value.trim()) bindings.tools[tool.name][key] = control.value.trim();
            else delete bindings.tools[tool.name][key];
            checkID++;
            commit.disabled = true;
          });
          return field(label, control);
        });
      paths.append(node("div", "form-stack", node("h3", "", tool.name), node("div", "grid-three", ...controls)));
    }
    draw(first);
    return node("div", "form-stack",
      node("p", "notice", "导入会登记以下命令与文件。你可以先展开检查，运行时才会执行。"),
      connections, paths, report, error,
      node("div", "dialog-footer", button("返回", workflowPacks), button("重新检查", recheck), commit));
  });
}

const runStatus = { success: "成功", failed: "失败", skipped: "跳过", cancelled: "取消" };

function traceStep(step, locate, next) {
  const detail = node("details", "trace-step", node("summary", "",
    node("code", "", step.id), node("span", "", [runStatus[step.status] || step.status || "状态未知",
      Number.isFinite(step.elapsedMs) ? step.elapsedMs + " ms" : ""].filter(Boolean).join(" · "))));
  detail.append(node("div", "form-stack",
    step.tool ? node("p", "", "工具 " + step.tool) : "",
    step.reason ? node("p", step.status === "failed" ? "error" : "subtle", step.reason) : "",
    step.input ? node("pre", "", "输入\n" + step.input) : "",
    step.variable ? node("pre", "", "$" + step.variable + "  " + (step.before ?? "未记录") + " → " + (step.after ?? "未记录")) : "",
    step.output ? node("pre", "", "输出\n" + step.output) : "",
    step.errorOutput ? node("pre", "", "标准错误\n" + step.errorOutput) : "",
    (locate || next) && node("div", "actions",
      locate && button("定位积木", () => { dialog.close(); locate(step.id); }, "small"),
      next && button("选择下一步参数", () => { dialog.close(); next(); }, "small"))));
  if (step.status === "failed") detail.open = true;
  return detail;
}

async function streamDebug(config, name, args, onStep, signal) {
  const response = await fetch("/api/run", {
    method: "POST", signal,
    headers: { "X-Local-MCP-Key": sessionKey, "Content-Type": "application/json" },
    body: JSON.stringify({ config, name, arguments: args, debug: true }),
  });
  if (!response.ok) throw new Error(json(await response.text()).error || "试运行失败");
  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  let buffer = "", result;
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      buffer += decoder.decode(value, { stream: true });
      let split;
      while ((split = buffer.indexOf("\n")) >= 0) {
        const event = json(buffer.slice(0, split));
        buffer = buffer.slice(split + 1);
        if (event.step) onStep(event.step);
        if (event.result) result = event;
      }
    }
  } finally {
    reader.releaseLock();
  }
  if (!result) throw new Error("试运行连接提前结束。");
  return result;
}

function recordStorageControls(kind, refresh) {
  const picker = input("", "", "file");
  picker.accept = ".json,application/json";
  picker.hidden = true;
  const usage = node("small", "caption");
  usage.style.overflowWrap = "anywhere";
  usage.setAttribute("role", "status");
  const error = errorBox();
  const restore = button("导入旧记录", () => picker.click(), "small");
  const loadUsage = async () => {
    try {
      const storage = (await api("record-storage"))[kind];
      const bytes = storage.bytes.toLocaleString() + " 字节";
      usage.textContent = "占用 " + bytes + " · " + storage.path;
    } catch (err) {
      usage.textContent = "无法读取文件占用。";
    }
  };
  picker.addEventListener("change", async () => {
    const file = picker.files[0];
    picker.value = "";
    if (!file) return;
    restore.disabled = true;
    showError(error);
    try {
      if (file.size > 2 * 1024 * 1024) throw new Error("请选择不超过 2 MiB 的旧记录文件。");
      const data = (await file.text()).replace(/^\uFEFF/, "");
      await api("record-storage/import/" + kind, "POST", new Blob([data]));
      await refresh();
      toast("已合并旧记录。");
    } catch (err) {
      showError(error, localError(err));
    } finally {
      restore.disabled = false;
    }
  });
  return { restore, note: node("div", "form-stack", usage, error, picker), loadUsage };
}

function renderHistory() {
  const search = input(state.historyName || "", "搜索显示名称或调用标识", "search");
  search.setAttribute("aria-label", "搜索运行记录");
  const kind = select([["", "全部类型"], ["tool", "工具"], ["flow", "工作流"]], state.historyName ? "tool" : "");
  kind.setAttribute("aria-label", "记录类型");
  const status = select([["", "全部状态"], ["success", "成功"], ["failed", "失败"], ["cancelled", "已取消"]], "");
  status.setAttribute("aria-label", "运行状态");
  const count = node("small", "subtle");
  count.setAttribute("role", "status");
  const list = node("div", "form-stack");
  let runs = [];
  let request = 0;

  const draw = () => {
    const query = search.value.trim().toLowerCase();
    const filtered = runs.filter(run =>
      [run.name, run.title].join(" ").toLowerCase().includes(query) &&
      (!kind.value || (run.kind || "flow") === kind.value) &&
      (!status.value || run.status === status.value));
    count.textContent = filtered.length + " 条记录";
    list.replaceChildren(...(filtered.length ? filtered.map(run => {
      const details = [
        new Date(run.at).toLocaleString(),
        { workbench: "工作台", cli: "命令行", mcp: "MCP" }[run.source] || run.source,
        Number.isFinite(run.elapsedMs) ? run.elapsedMs + " ms" : "",
        Number.isInteger(run.rowCount) ? run.rowCount + " 行" : "",
        Number.isInteger(run.exitCode) ? "退出码 " + run.exitCode : "",
        run.failedStep && "失败步骤 " + run.failedStep,
      ].filter(Boolean);
      const title = entryTitle(run);
      return node("section", "panel panel-pad context-row",
        node("div", "", node("h2", "", title),
          node("p", "caption", [(run.kind || "flow") === "tool" ? "工具" : "工作流",
            title !== run.name && run.name, ...details].filter(Boolean).join(" · "))),
        node("div", "actions", node("span", run.status === "success" ? "notice" : "error", runStatus[run.status] || run.status),
          button("详情", () => runDetails(run), "small")));
    }) : [empty("◷", runs.length ? "没有匹配的记录" : "还没有运行记录", runs.length
      ? "可修改搜索条件，或切换类型和状态。"
      : "试运行工具或工作流后，就可以在这里查看。")]));
  };

  async function refresh() {
    const pending = ++request;
    list.replaceChildren(node("p", "", "正在读取运行记录…"));
    try {
      const data = await api("history");
      if (request !== pending) return;
      runs = data;
      clear.disabled = !runs.length;
      draw();
    } catch (err) {
      if (request === pending) list.replaceChildren(node("p", "error", localError(err)));
    } finally {
      if (request === pending) await storage.loadUsage();
    }
  }

  const storage = recordStorageControls("history", refresh);
  const clear = button("清空记录", async () => {
    if (!(await confirmAction("清空运行记录？", "本工作区的运行历史和已保存的运行详情会被清除。", "清空"))) return;
    clear.disabled = true;
    try {
      await api("history", "DELETE");
      await refresh();
    } catch (err) {
      list.replaceChildren(node("p", "error", localError(err)));
      clear.disabled = !runs.length;
    }
  }, "small danger");
  clear.disabled = true;
  search.addEventListener("input", draw);
  kind.addEventListener("change", draw);
  status.addEventListener("change", draw);
  content.replaceChildren(heading("运行记录", "", storage.restore, clear, button("刷新", refresh)),
    node("div", "panel panel-pad", storage.note),
    node("div", "toolbar history-filter", search, kind, status, count), list);
  void refresh();
}

function runDetails(run) {
  const kind = (run.kind || "flow") === "tool" ? "tools" : "flows";
  const entry = state.config[kind].find(item => item.name === run.name);
  let argumentsForRun;
  if (run.arguments) {
    try {
      const data = json(run.arguments);
      if (data && typeof data === "object" && !Array.isArray(data)) argumentsForRun = data;
      else if (data === null) argumentsForRun = {};
    } catch {
      // Older builds may have stored clipped JSON for display only.
    }
  }
  const canReplay = entry && (argumentsForRun || Object.values(entry.inputs || {}).every(param => param.optional));
  const message = !argumentsForRun ? "将使用当前配置，请在执行前检查参数。" : run.revision === state.revision
    ? "已带入历史参数，请检查后再执行。"
    : "配置已更新，将使用当前工具或工作流定义。请检查历史参数后再执行。";
  openDialog("运行详情 · " + entryTitle(run), () => node("div", "form-stack",
    run.revision && node("p", "caption", "配置版本 " + run.revision.slice(0, 12)),
    run.arguments && node("pre", "", "参数\n" + run.arguments),
    run.output && node("pre", "", "结果\n" + run.output),
    run.errorOutput && node("pre", "", run.errorOutput),
    ...(run.trace || []).map(step => traceStep(step)),
    run.argumentsOmitted && node("p", "notice", "参数超过留存上限，本条记录无法回填这些参数。"),
    !run.savedDetails && !run.arguments && node("p", "subtle", "此记录只保留运行摘要。可在「分组与发布」中开启详情留存。"),
    node("div", "dialog-footer", button("关闭详情", () => dialog.close()),
      canReplay && button("带入试运行", () => tryRun(state.config, entry, null, null, {
        arguments: argumentsForRun || {}, notice: message,
      }), "primary"))));
}

const mcpLogStatuses = { success: "成功", error: "错误", notification: "通知",
  cancelled: "已取消", "transport-error": "传输错误" };

function renderMCPLog() {
  const search = input("", "搜索方法、目标或请求 ID", "search");
  search.setAttribute("aria-label", "搜索 MCP 日志");
  const type = select([["", "全部原语"], ["tools", "工具"], ["prompts", "提示词"],
    ["resources", "资源"], ["other", "协议与通知"]], "");
  type.setAttribute("aria-label", "筛选 MCP 原语");
  const mode = select([["summary", "仅摘要"], ["payloads", "记录请求和响应 JSON"], ["off", "暂停记录"]], "summary");
  const note = node("p", "notice", "JSON 可能包含工具输入、查询结果或资源内容。常见凭据字段会被遮罩。");
  const count = node("small", "caption");
  count.setAttribute("role", "status");
  const list = node("div", "form-stack");
  const failure = errorBox();
  let entries = [];
  let savedMode;
  let pending = false;
  let offset = 0;
  let more = false;

  const updateActions = () => {
    apply.disabled = pending || !savedMode || mode.value === savedMode;
    clear.disabled = pending || !entries.length;
    reload.disabled = pending;
    storage.restore.disabled = pending;
    mode.disabled = pending;
    previous.disabled = pending || offset === 0;
    next.disabled = pending || !more;
    note.hidden = mode.value !== "payloads";
  };
  const draw = () => {
    const query = search.value.trim().toLowerCase();
    const filtered = entries.filter(entry => {
      const primitive = entry.method?.split("/")[0];
      const group = ["tools", "prompts", "resources"].includes(primitive) ? primitive : "other";
      const id = entry.id === undefined ? "" : JSON.stringify(entry.id);
      return (!type.value || type.value === group) &&
        [entry.method, entry.target, id].join(" ").toLowerCase().includes(query);
    });
    count.textContent = filtered.length + " 条记录";
    list.replaceChildren(...(filtered.length ? filtered.map(entry => {
      const label = entry.method || "无有效方法名";
      const details = [
        new Date(entry.at).toLocaleString(),
        entry.target,
        entry.id !== undefined && "ID " + JSON.stringify(entry.id),
        Number.isInteger(entry.rowCount) && entry.rowCount + " 行",
        Number.isFinite(entry.elapsedMs) && entry.elapsedMs + " ms",
        Number.isInteger(entry.rpcCode) && "JSON-RPC " + entry.rpcCode,
      ].filter(Boolean).join(" · ");
      return node("article", "panel panel-pad context-row",
        node("div", "", node("h2", "", node("code", "", label)), node("p", "caption", details)),
        node("div", "actions", node("span", entry.status.endsWith("error") ? "error" : "notice", mcpLogStatuses[entry.status] || entry.status),
          button("查看报文", () => showMCPExchange(entry), "small")));
    }) : [empty("↔", entries.length ? "没有匹配的报文" : "还没有 MCP 报文",
      entries.length ? "可调整搜索和原语筛选。" : "请让客户端连接同一个配置的 MCP 服务，再刷新。")]));
  };

  async function refresh(update, nextOffset = 0) {
    if (pending) return;
    pending = true;
    updateActions();
    showError(failure);
    try {
      const data = update ? await api("mcp-log", "PUT", update) : await api("mcp-log?offset=" + nextOffset);
      entries = data.entries;
      offset = nextOffset;
      more = Boolean(data.more);
      savedMode = mode.value = data.mode;
      draw();
    } catch (err) {
      showError(failure, localError(err));
    } finally {
      pending = false;
      updateActions();
      await storage.loadUsage();
    }
  }

  const storage = recordStorageControls("mcpLog", refresh);
  const apply = button("保存日志设置", () => refresh({ mode: mode.value }), "small");
  const clear = button("清空日志", async () => {
    if (await confirmAction("清空 MCP 日志？", "本工作区已有的 MCP 报文和摘要会被清除。", "清空")) {
      await refresh({ mode: savedMode, clear: true });
    }
  }, "small danger");
  const reload = button("刷新", () => refresh(), "small");
  const previous = button("上一页", () => refresh(undefined, Math.max(0, offset - 100)), "small");
  const next = button("下一页", () => refresh(undefined, offset + entries.length), "small");
  mode.addEventListener("change", updateActions);
  search.addEventListener("input", draw);
  type.addEventListener("change", draw);
  content.replaceChildren(heading("MCP 日志", "查看同一工作区中客户端发出的 MCP 方法和 JSON-RPC 报文。", storage.restore, reload),
    node("section", "panel panel-pad form-stack",
      node("div", "mcp-log-controls", field("记录模式", mode), apply, clear), storage.note, note, failure),
    node("div", "toolbar history-filter mcp-log-filters", search, type, count, previous, next), list);
  void refresh();
}

function showMCPExchange(entry) {
  function packet(label, value) {
    if (!value) return null;
    let displayed = value;
    try {
      displayed = pretty(json(value));
    } catch {
      // Truncated or omitted payloads have a human-readable marker.
    }
    return node("section", "run-output",
      node("div", "output-heading", node("h3", "", label),
        button("复制 " + label, () => copyCommandText(displayed, label), "small")),
      node("pre", "", displayed));
  }
  const title = entry.method || "无有效方法名";
  openDialog(title, () => node("div", "form-stack",
    node("p", "notice", [mcpLogStatuses[entry.status] || entry.status, entry.target,
      Number.isInteger(entry.rpcCode) && "JSON-RPC " + entry.rpcCode].filter(Boolean).join(" · ")),
    packet("请求 JSON", entry.request),
    packet("响应 JSON", entry.response),
    !entry.request && !entry.response && node("p", "caption", "此条记录只有摘要。启用 JSON 记录后，将显示新报文的内容。"),
    entry.request && !entry.response && node("p", "caption", "此条记录没有响应报文。"),
    node("div", "dialog-footer", button("关闭报文", () => dialog.close()))), true);
}

function openAIQueryTools() {
  openDialog("AI 查询工具", () => {
    const list = node("div", "form-stack");
    const error = errorBox();
    const refresh = async () => {
      showError(error);
      try {
        const data = await api("ai-queries");
        const drafts = Object.values(data.drafts || {});
        const history = data.tools.filter(tool => data.versions?.some(version => version.tool.name === tool.name));
        list.replaceChildren(
          ...(drafts.length ? drafts.map(draft => node("section", "panel panel-pad context-row",
            node("div", "", node("h3", "", draft.tool.name),
              node("p", "caption", [draft.tool.connection, draft.test ? "已试跑" : "待试跑"].join(" · "))),
            button("查看与发布", () => reviewAIQueryDraft(data, draft), "small")))
            : [node("p", "caption", "暂无草稿。在开发连接中开放 AI 查询后，可以让 MCP 客户端创建草稿。")]),
          history.length ? node("h3", "", "版本记录") : null,
          ...history.map(tool => node("section", "panel panel-pad context-row", node("code", "", tool.name),
            button("查看历史版本", () => reviewAIQueryVersions(data, tool), "small"))));
      } catch (err) {
        showError(error, localError(err));
      }
    };
    void refresh();
    return node("div", "form-stack", error, list,
      node("div", "dialog-footer", button("关闭", () => dialog.close()), button("刷新", refresh)));
  }, true);
}

function reviewAIQueryDraft(data, draft) {
  const tool = draft.tool;
  const old = data.tools.find(item => item.name === tool.name);
  let revision = data.draftRevisions[tool.name];
  openDialog("审核 " + tool.name, () => {
    const error = errorBox();
    const result = node("div", "form-stack");
    const status = node("p", "caption");
    const controls = Object.entries(tool.inputs || {}).map(([key, param]) => {
      const control = valueControl(param.type, undefined, param.optional);
      const include = param.optional ? input("", "", "checkbox") : null;
      if (include) {
        control.addEventListener("input", () => { include.checked = control.value !== ""; });
        include.addEventListener("input", () => {
          if (include.checked && param.type === "boolean" && control.value === "") control.value = "false";
        });
      }
      return { key, param, control, include };
    });
    let tested = draft.test;
    const refresh = () => {
      publish.disabled = !tested;
      status.textContent = tested
        ? "已试跑 · 返回 " + tested.rowCount + " 行 · " + tested.columns.map(c => c.name + " (" + c.type + ")").join("、")
        : "用示例参数试跑后即可发布。";
    };
    const apply = async (action, extra = {}) => {
      showError(error);
      trial.disabled = publish.disabled = discard.disabled = true;
      try {
        const response = await api("ai-query-drafts/" + action, "POST", { name: tool.name, revision, ...extra });
        if (action === "test") {
          revision = response.revision;
          tested = { rowCount: response.result.row_count, columns: response.columns };
          result.replaceChildren(node("h3", "", "试跑结果"), node("pre", "", JSON.stringify(response.result, null, 2)));
        } else {
          updateSnapshot(await api("catalog"));
          render();
          toast(action === "publish" ? "已发布查询工具。" : "草稿已删除。");
          openAIQueryTools();
        }
      } catch (err) {
        showError(error, localError(err));
      } finally {
        trial.disabled = discard.disabled = false;
        refresh();
      }
    };
    const trial = button("试跑草稿", async () => {
      try {
        const args = Object.fromEntries(controls.filter(({ include }) => !include || include.checked)
          .map(({ key, param, control }) => [key, toolValue(control.value, param.type)]));
        await apply("test", { arguments: args });
      } catch (err) {
        showError(error, localError(err));
      }
    });
    const discard = button("删除草稿", async () => {
      if (await confirmAction("删除查询草稿？", "还可让 AI 重新创建草稿。", "删除")) await apply("discard");
    }, "small danger");
    const publish = button("确认发布", async () => {
      if (await confirmAction("发布查询工具？", "发布后，MCP 客户端可按工作区的发布设置使用该查询。", "发布", false)) await apply("publish");
    }, "primary");
    refresh();
    return node("div", "form-stack",
      node("p", "", tool.description), node("p", "caption", "连接 " + tool.connection),
      node("div", old ? "grid-two" : "form-stack",
        old && node("section", "", node("h3", "", "当前 SQL"), node("pre", "", old.sql)),
        node("section", "", node("h3", "", "草稿 SQL"), node("pre", "", tool.sql))),
      old && node("details", "", node("summary", "", "对比参数定义"),
        node("div", "grid-two", node("pre", "", JSON.stringify(old.inputs || {}, null, 2)),
          node("pre", "", JSON.stringify(tool.inputs || {}, null, 2)))),
      ...controls.map(({ key, param, control, include }) =>
        node("div", "run-parameter", field(key, control, param.description, !include),
          include && node("label", "check-label", include, " 传入此参数"))),
      status, error, result,
      node("div", "dialog-footer", button("返回", openAIQueryTools), discard, trial, publish));
  }, true);
}

function reviewAIQueryVersions(data, tool) {
  openDialog("版本记录 · " + tool.name, () => {
    const error = errorBox();
    const controls = data.versions.filter(version => version.tool.name === tool.name).map(version => {
      const restore = button("恢复此版本", async () => {
        if (!(await confirmAction("恢复该版本？", "本次恢复前的版本会保留在历史中。", "恢复", false))) return;
        restore.disabled = true;
        showError(error);
        try {
          await api("ai-query-drafts/rollback", "POST",
            { name: tool.name, revision: data.toolRevisions[tool.name], version: version.id });
          updateSnapshot(await api("catalog"));
          render();
          toast("已恢复查询版本。");
          openAIQueryTools();
        } catch (err) {
          showError(error, localError(err));
          restore.disabled = false;
        }
      });
      return node("details", "panel panel-pad", node("summary", "", new Date(version.replaced).toLocaleString()),
        node("p", "", version.tool.description), node("pre", "", version.tool.sql),
        version.tool.aiColumns ? restore : node("p", "caption", "此版本来自手动工具。可使用旧 SQL 新建草稿，试跑后重新发布。"));
    });
    return node("div", "form-stack", error, ...controls,
      node("div", "dialog-footer", button("返回", openAIQueryTools)));
  }, true);
}


function renderSQLLog() {
  const search = input("", "搜索本页 SQL、连接或错误", "search");
  search.setAttribute("aria-label", "搜索 SQL 日志");
  const size = node("small", "caption");
  const list = node("div", "form-stack");
  const error = errorBox();
  let entries = [];
  let offset = 0;
  let pending = false;
  let more = false;
  const draw = () => {
    const query = search.value.trim().toLowerCase();
    const shown = entries.filter(item => [item.sql, item.connection, item.error].join(" ").toLowerCase().includes(query));
    list.replaceChildren(...(shown.length ? shown.map(item => node("details", "panel panel-pad",
      node("summary", "", [new Date(item.at).toLocaleString(), item.connection, item.elapsedMs + " ms",
        item.error ? "失败" : item.rowCount + " 行"].join(" · ")),
      item.error && node("p", "error", item.error),
      node("pre", "", item.sql),
      node("div", "actions", button("复制 SQL", () => copyCommandText(item.sql, "SQL"), "small"))))
      : [node("p", "caption", entries.length ? "本页没有匹配记录。" : "暂无 SQL 调用记录。")]));
  };
  const load = async (page = 0) => {
    if (pending) return;
    pending = true;
    previous.disabled = next.disabled = reload.disabled = true;
    showError(error);
    try {
      const [data, storage] = await Promise.all([api("sql-log?offset=" + page), api("record-storage")]);
      entries = data.entries;
      offset = page;
      more = Boolean(data.more);
      size.textContent = storage.sqlLog.bytes.toLocaleString() + " 字节 · " + storage.sqlLog.path;
      draw();
    } catch (err) {
      showError(error, localError(err));
    } finally {
      pending = reload.disabled = false;
      previous.disabled = offset === 0;
      next.disabled = !more;
    }
  };
  const reload = button("刷新", () => load(), "small");
  const previous = button("上一页", () => load(Math.max(0, offset - 100)), "small");
  const next = button("下一页", () => load(offset + entries.length), "small");
  search.addEventListener("input", draw);
  content.replaceChildren(heading("SQL 日志", "", reload),
    node("div", "toolbar history-filter", search, previous, next), size, error, list);
  void load();
}
