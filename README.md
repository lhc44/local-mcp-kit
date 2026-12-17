# Local MCP Kit

把 Windows 上已有的 **命令行程序、PowerShell、Python、可执行 JAR 和 MySQL 查询** 注册成 MCP 工具。可以先在桌面工作台调试，再交给 Codex、CodeBuddy 等支持 stdio 的 MCP 客户端调用。多个步骤也可以发布成一个工具。

[Windows EXE 下载页](https://github.com/lhc44/local-mcp-kit/releases/tag/v1.12.1) · [完整使用指南](docs/USER_GUIDE.md) · [整体架构](#整体架构) · [数据存储](#本地数据怎么存) · [构建与发布](#从源码构建) · [MIT 许可证](LICENSE)

当前文档对应 Local MCP Kit v1.12.1。

## 五分钟跑通一个工具

1. 从 Releases 下载 EXE。常见 Intel、AMD 电脑选 **x64**，Windows on ARM 设备选 **ARM64**。把文件放到固定目录并双击打开。
2. 在 **工具库 → 添加本地命令**，填 MCP 调用名 `who_am_i`、简介「显示当前 Windows 用户」，启动方式选 **直接运行 EXE / CLI**，程序填 `whoami.exe`。
3. 点 **试运行**，在 **运行结果** 查看输出和退出码。保存后，该工具默认对 MCP 客户端可见。
4. 进 **客户端接入**，复制相应配置到客户端并重新连接。然后在会话里输入「用 `who_am_i` 显示当前 Windows 用户」。

桌面窗口使用 [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/)。内置窗口加载失败时可以点 **用浏览器打开**。窗口缩到托盘后，再次双击 EXE 会唤回原窗口。右上角 **使用手册** 可以离线打开。

### 用终端实现同样的操作

以下 PowerShell 示例在 EXE 所在目录执行。若已在界面添加 `who_am_i`，可以直接执行 `run`。

```powershell
$kit = (Resolve-Path .\local-mcp-kit-windows-x64.exe).Path
& $kit version | Out-Host
& $kit add who_am_i --description '显示当前 Windows 用户' -- whoami.exe | Out-Host
& $kit run who_am_i | Out-Host
```

Windows 发布版使用 GUI 子系统。接上 `| Out-Host` 可以等待命令执行完并显示输出。`run` 返回 JSON，也可用 `| ConvertFrom-Json` 读取。

### 接入 MCP 客户端

工作台生成的配置包含 **EXE 和工作区的绝对路径**，可以让客户端读取你刚保存的同一套工具。

| 客户端 | 生成配置 | 放在哪里 |
| --- | --- | --- |
| Codex CLI | `& $kit client codex \| Out-Host` | `~/.codex/config.toml` |
| CodeBuddy CLI | `& $kit client codebuddy \| Out-Host` | 合并到 `~/.codebuddy/.mcp.json` 的 `mcpServers` |
| CodeBuddy IDE | 在 **客户端接入** 复制通用 stdio JSON | IDE 的 MCP 设置 |

Codex CLI 也可以通过命令注册。使用 EXE 自动选中的工作区时，在 PowerShell 执行下面两行即可。

```powershell
codex mcp add local_mcp_kit -- $kit serve
codex mcp list
```

保存已发布工具或工作流的变更后，服务会发出 `notifications/tools/list_changed`。新版客户端需要先订阅，兼容旧握手的客户端在完成初始化后接收通知。若客户端仍显示旧清单，可在客户端刷新或重新连接。

## 从一个命令到一个工作流

| 场景 | 在哪里操作 |
| --- | --- |
| 直接运行 `git --version` 或其他 EXE | **工具库 → 添加本地命令**，程序与参数分开填写，支持查找路径、预览最终命令和试运行 |
| 使用 `dir /b`、PowerShell 内置命令或管道 | 选择 **CMD**、**Windows PowerShell 5.1** 或 **PowerShell 7+**，使用对应 Shell 的语法 |
| 运行 `.py` 或可执行 `.jar` | 选择 Python 或 Java JAR。目标机要有对应运行时，也可以指定解释器路径 |
| 把查询变成工具 | 在 **开发连接** 测试并保存 MySQL 连接，再点 **写查询**，配置 `?` 占位符与参数顺序 |
| 从 AI 生成的定义开始 | **工具库 → 导入工具 JSON** 或 **可视化编排 → AI 提示词与 JSON 导入**。复制提示词给 AI，将结果导回草稿，校验、试运行后保存 |
| 查找并手动调用 | 右上角 **运行命令**，或按 `/`。可按调用名、别名或简介搜索，一键复制调用名和简介 |

调用名支持 1–128 个 ASCII 字母、数字、下划线、短横线和点，区分大小写。别名、简介和参数值可用中文。修改已有工具的调用名时，本机工作流和提示模板的关联会随保存更新。外部脚本若引用旧名，需要改成新名。选填参数可直接输入，清除勾选即可从本次调用省略。

### 实例｜先查人员，再查角色

假设库中已有 `users(id, login, display_name)` 和 `user_roles(user_id, role_name)` 两张表。

1. 注册 `find_user` 和 `list_roles` 两个 MySQL 查询工具。前者声明字符串参数 `login`，后者声明整数参数 `user_id`。每条 SQL 的绑定顺序只填对应参数。
2. 新建工作流 `user_with_roles`，加入两个查询。第一步把 `login` 设为 **工作流输入（调用时填写）**。试运行到第一步，在结果里点 **选择下一步参数**，把 `/first/id` 绑定给第二步的 `user_id`。如需处理查无此人的情况，在第二次查询前加入判断或断言。
3. 在 **最终输出 → 自定义 JSON** 中用第一条查询的 `/first` 作为 `user`，用第二条查询的 `/rows` 作为 `roles`。试运行查看 JSON，再保存。
4. MCP 客户端传入 `{"login":"demo"}` 即可调用 `user_with_roles`。如只想让客户端看到工作流，把两个查询设为 **仅本机**。

```sql
SELECT id, display_name FROM users WHERE login = ? ORDER BY id LIMIT 1;
SELECT role_name FROM user_roles WHERE user_id = ? ORDER BY role_name;
```

当测试数据包含用户和角色时，工作流可以返回如下 JSON。

```json
{
  "user": {"id": 7, "display_name": "示例用户"},
  "roles": [{"role_name": "reader"}]
}
```

MySQL 试运行和工作流内部可以读取 `first`、`rows` 和 `row_count`。直接查询通过 MCP 成功返回时，文本结果只保留 `rows` 和 `row_count`，避免重复返回首行。SQL 的 `LIMIT` 由作者设置，工具另有可配的默认 200 行和 65,536 字节上限。TLS、参数绑定和输出样例见[完整使用指南](docs/USER_GUIDE.md#mysql-查询与最终输出)。

## AI 自主查库和生成查询工具

在 **开发连接 → 编辑连接** 勾选 **允许 AI 整库只读**。默认使用仅获当前业务库 SELECT 权限的专用账号。需要查多个库时，可在 **高级连接选项** 启用 **允许 AI 跨库只读**。AI 可以查看可见数据库的结构，并用 `库名.表名` 查询或关联 MySQL 账号有权读取的表。工具在执行前校验账号授权，再把单条参数化查询交给 MySQL 的只读事务。高级连接选项中的 AI 查询限制默认都是 0，表示不限。

AI 可以试跑并发布自己创建的只读查询工具，更新后可从 **工具库 → AI 查询工具** 恢复上一版。改动已上线工具的参数或返回结构时，工作台会提供人工确认入口。

**SQL 日志**记录语句、连接、耗时和结果行数。SQL 和 MCP 日志按天滚动，默认保留 30 天，在 **设置 → 日志管理** 可以调整或按天清理。[查看完整配置和工具接口](docs/USER_GUIDE.md#ai-自主查库和管理查询工具)

## 技术栈

| 部分 | 用到的技术 | 在项目中做什么 |
| --- | --- | --- |
| 主程序 | Go、Go Modules | 同一个 EXE 提供桌面工作台、命令行和 MCP 服务三个入口。`go.mod` 声明 Go 1.25，发布流水线使用 Go 1.27.x |
| Windows 桌面 | Win32、Microsoft Edge WebView2、`go-webview2`、`golang.org/x/sys/windows` | 创建原生窗口和托盘，管理单实例，在窗口内显示工作台 |
| 工作台前端与 API | HTML、CSS、原生 JavaScript、Go `embed`、`net/http` | 静态文件随 EXE 分发。前端通过本机 HTTP API 加载和保存清单、预览命令、运行工具、查看日志 |
| MCP 服务 | Go 实现的 JSON-RPC 2.0、stdio | 客户端用 `serve` 启动进程，经标准输入输出发现和调用工具、提示模板及资源 |
| 命令与工作流 | `os/exec`、`context`、Go 工作流执行器 | 校验入参、启动本机程序、处理超时和取消，按顺序执行步骤并映射 JSON 字段 |
| 外部数据库 | Go `database/sql`、`go-sql-driver/mysql` | 连接用户配置的 MySQL，执行带参数绑定的只读查询。AI 查询使用专用账号的数据库授权 |
| 应用数据 | Go `encoding/json`、文件锁、临时文件替换、Windows DPAPI | 将配置和记录写入本机文件。若在 Windows 选择保存 MySQL 密码，由 DPAPI 加密后单独存放 |
| 文本编码 | `golang.org/x/text`、Windows 代码页处理 | 识别 UTF-8、UTF-16 及本机代码页，也可手动指定 GBK、GB18030 等编码 |
| 测试与发布 | Go 测试、Python 集成测试、GitHub Actions | 在 Windows 和 Linux 验证程序，测试 MySQL 与工作流，在 Releases 发布 Windows x64 和 ARM64 EXE |

## 整体架构

```mermaid
flowchart TD
    subgraph Access["三个使用入口"]
        direction LR
        UI["桌面工作台 / Win32 + WebView2"] --> API["本机 HTTP API"]
        CLI["终端 / run、check、catalog"]
        Client["MCP 客户端 / Codex / CodeBuddy"] <-->|stdio JSON-RPC| MCP["MCP 服务 / serve"]
    end

    API --> Core["共享逻辑 / 清单校验、参数映射与工作流执行"]
    CLI --> Core
    MCP --> Core

    Core <-->|读写配置文件| Catalog["本地 JSON 清单"]
    Core -->|启动进程| Process["本机 EXE / CMD / PowerShell / Python / JAR"]
    Core -->|只读查询| MySQL["外部 MySQL"]
    Core -->|写入| Runs["运行记录与调用统计"]
    MCP -->|写入| Logs["MCP 协议日志"]
```

- **打开工作台**时，EXE 启动绑定到 `127.0.0.1` 临时端口的 HTTP 服务。WebView2 加载本机页面，API 请求使用启动时生成的会话密钥。
- **接入 MCP** 时，客户端另行启动同一个 EXE 的 `serve` 子命令。兼容旧握手的客户端先发送 `initialize`，再用 `tools/list` 获取工具和参数，用 `tools/call` 执行。实现还支持 `2026-07-28` 的 `server/discover`，以及 `2024-11-05`、`2025-03-26`、`2025-06-18`、`2025-11-25` 的初始化流程。
- **执行工具**时，三个入口共用同一套 Go 实现。只要指向同一份清单，客户端就能使用工作台里保存并发布的工具。工作流负责把前序步骤的结果传给后续步骤。外部程序继承启动它的进程权限。

| 想看哪部分 | 源码入口 |
| --- | --- |
| CLI 入口、清单位置和参数校验 | [main.go](main.go)、[config.go](config.go) |
| 窗口、WebView2 和本地 HTTP API | [desktop_windows.go](desktop_windows.go)、[desktop_webview_windows.go](desktop_webview_windows.go)、[ui.go](ui.go) |
| 编辑器、命令预览和离线手册 | [ui/](ui/) |
| MCP 请求和工具变更通知 | [mcp.go](mcp.go)、[mcp_tool_changes.go](mcp_tool_changes.go) |
| 子进程、工作流执行和循环 | [runner.go](runner.go)、[command_windows.go](command_windows.go)、[loop.go](loop.go) |
| MySQL 连接、结果与 Windows 凭据 | [mysql_source.go](mysql_source.go)、[mysql_secret_windows.go](mysql_secret_windows.go) |
| 记录管理、调用统计与便携工作区 | [record_storage.go](record_storage.go)、[stats.go](stats.go)、[workspace.go](workspace.go) |

## 本地数据怎么存

**Local MCP Kit 没有使用 SQLite。** 应用自己的配置、运行记录、日志和统计都保存在本机 JSON 文件里。MySQL 是用户配置的外部数据源。查询时才连接，业务数据仍留在 MySQL。开启运行详情或完整协议日志后，查询输出可能随记录保存在本机。

配置文件按以下优先级选择。

1. 命令行参数 `--config` 指定的路径。
2. 环境变量 `LOCAL_MCP_KIT_CONFIG` 指定的路径。
3. EXE 所在目录的 `local-mcp-workspace.json`，存在时作为便携工作区。
4. Windows 默认路径 `%APPDATA%\local-mcp-kit\config.json`。

下表以默认的 `config.json` 为例。换成其他清单时，旁边的记录文件会跟着使用新的完整文件名作为前缀。

| 数据 | Windows 默认文件或目录 | 保存内容 |
| --- | --- | --- |
| 工作区清单 | `%APPDATA%\local-mcp-kit\config.json` | 工具、工作流、提示模板、资源文本、MySQL 连接定义、AI 草稿和查询版本记录 |
| 运行记录 | `config.json.history.json` | 最近 50 条，最多 2 MiB。默认保存状态和耗时等摘要，可为工具或工作流开启参数与输出留存 |
| MCP 协议日志 | `config.json.logs/mcp/` | 默认摘要，可暂停或留存 JSON。按天滚动 |
| SQL 调用日志 | `config.json.logs/sql/` | SQL、连接、耗时、返回行数和错误。按天滚动 |
| 日志保留设置 | `config.json.logs/retention.json` | SQL 和 MCP 日志共用保留天数，默认 30 天 |
| MCP 日志设置 | `config.json.mcp-log-settings.json` | 当前日志记录模式及用于区分清理前后报文的版本号 |
| 调用统计 | `config.json.stats.json` | 累计次数、成功失败、耗时，以及最多 256 个入口的明细 |
| 桌面偏好 | `%APPDATA%\local-mcp-kit\preferences.json` | 默认运行方式、输出编码和关闭行为。属于当前 Windows 用户 |
| 工作流包随附文件 | `.mcpkit-packs/`（清单所在目录） | 导入包附带的脚本、JAR 和其他文件。导入时按内容存入子目录 |
| MySQL 本机密码 | `config.json.mysql\` 内的 `.dat` 文件 | 选择本机保存时用 Windows DPAPI 按当前用户加密。也可以只在清单里填环境变量名，由启动进程提供密码 |

写入时使用独立的 `.lock` 文件给进程间的更新加锁，并先写同目录的临时文件，再替换目标文件。工作台保存清单时还会检查读取时的配置修订号，以免把其他进程刚保存的修改覆盖掉。工作台、终端和 MCP 进程使用同一清单路径时，会共用这些记录文件。

## 升级、备份与迁移

- **升级 EXE**。关闭旧工作台后，让新版继续打开原清单。配置、记录和统计会从原清单及同目录文件继续读取。
- **备份已有数据**。保留清单及同目录的历史、日志和统计文件。运行记录和 MCP 日志页面可查看实际路径和占用，也可分别清空。换了工作区后可通过 **导入旧记录** 合并旧文件，程序会去重。滚动日志可以随工作区复制对应的日志目录。
- **搬到另一台电脑**。用 **工作区** 创建便携工作区，复制 EXE、清单和依赖文件。这个操作会复制配置和随包文件，旧历史和统计可单独备份。迁移后重新设置 MySQL 密码并生成客户端接入配置。分享单条流程时可导出 `.mcpkit.json`。详见[迁移和备份](docs/USER_GUIDE.md#迁移和备份)。

## 从源码构建

在装好 Go 的 Windows PowerShell 中执行以下命令。采用与 CI 一致的 Go 1.27.x 可以复现发布流程。Python 和 JDK 用于集成测试及相应示例。

```powershell
git clone https://github.com/lhc44/local-mcp-kit.git
Set-Location local-mcp-kit
go mod verify
go vet ./...
go test ./...
$env:CGO_ENABLED = '0'
go build -trimpath -ldflags '-H=windowsgui -s -w' -o local-mcp-kit.exe .
.\local-mcp-kit.exe version | Out-Host
```

开发时也可以运行 `go run . ui --no-open`，将终端打印的本机链接在浏览器打开。在另一终端运行 `go run . --help` 可以查看 CLI 用法。

[GitHub Actions 发布流程](.github/workflows/build.yml) 会在 Windows 和 Linux 上验证实际二进制。测试覆盖 stdio 请求、工具变更通知、工作流包、MySQL 查询、Windows 窗口及恢复，以及记录导入和清理。主分支构建通过后，会按 [VERSION](VERSION) 发布尚未发布的版本，包含 Windows x64、ARM64、`SHA256SUMS.txt` 和第三方许可说明。下载后可用 `Get-FileHash .\local-mcp-kit-windows-x64.exe -Algorithm SHA256` 比对发布页的校验值。

详细用法见[完整使用指南](docs/USER_GUIDE.md)。第三方依赖信息见 [THIRD-PARTY-NOTICES.txt](THIRD-PARTY-NOTICES.txt)。
