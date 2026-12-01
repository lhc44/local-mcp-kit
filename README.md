# Local MCP Kit

把 Windows 上已有的 **命令行程序、PowerShell、Python、可执行 JAR 和 MySQL 查询** 注册成 MCP 工具。可以先在桌面工作台调试，再交给 Codex、CodeBuddy 等支持 stdio 的 MCP 客户端调用。多个步骤也可以发布成一个工具。

[下载 Windows EXE](https://github.com/lhc44/local-mcp-kit/releases/latest) · [完整使用指南](docs/USER_GUIDE.md) · [构建与发布](#从源码构建) · [MIT 许可证](LICENSE)

本文对应 [v1.9.2](https://github.com/lhc44/local-mcp-kit/releases/tag/v1.9.2)。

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

## 技术栈

| 层 | 实现 | 负责什么 |
| --- | --- | --- |
| 程序入口与后端 | Go。`go.mod` 声明 1.25，CI 使用 1.27.x | 同一个二进制提供桌面工作台、CLI 和 MCP 服务。使用 `net/http` 提供本机工作台 API |
| Windows 桌面 | Win32、Microsoft Edge WebView2、`go-webview2`、`golang.org/x/sys/windows` | 原生窗口、托盘、单实例、Windows 程序路径发现，以及本机凭据加密 |
| 工作台界面 | HTML、CSS、原生 JavaScript，使用 Go `embed` 打包 | 工具编辑、命令预览、试运行、可视化编排、调用统计和日志浏览 |
| MCP 传输 | Go 实现的 JSON-RPC 2.0，使用 stdin/stdout | 工具、提示模板、资源的发现和调用，工具清单变更通知 |
| 执行与编排 | Go 的 `os/exec`、`context`，工作流执行器 | 参数校验和映射、子进程启动、超时、逐步运行、判断、循环、变量和 JSON 输出 |
| 数据库 | `database/sql`、`go-sql-driver/mysql` | 预编译参数绑定、只读事务、查询结果序列化。Windows 密码可用 DPAPI 保存，也可从环境变量读取 |
| 本地存储 | JSON 文件、文件锁和原子写入 | 保存清单、记录和统计。便携工作区可随 EXE、脚本和 JAR 一起迁移 |
| 中文输出 | `golang.org/x/text`、Windows 代码页处理 | 自动识别常见输出编码，也可为旧程序手工选择 GBK、GB18030 或 UTF-16 |
| 测试与发布 | Go 测试、Python 集成测试、GitHub Actions | Windows 与 Linux 验证、MySQL 集成测试以及 x64、ARM64 发布包 |

### 一次调用经过哪里

```mermaid
flowchart TD
    UI["桌面工作台 / WebView2"] --> API["本机 HTTP API"]
    CLI["终端命令 run"] --> EXEC["校验参数与执行"]
    MCP["MCP 客户端"] --> STDIO["stdio JSON-RPC"]
    API --> EXEC
    STDIO --> EXEC
    STORE["工作区 JSON 清单"] --> EXEC
    EXEC --> PROC["本地程序 / 脚本"]
    EXEC --> SQL["MySQL 查询"]
```

桌面工作台的 HTTP API 绑定到 `127.0.0.1` 的临时端口，并使用启动时生成的会话密钥。MCP 客户端通过 `serve` 启动独立的 stdio 进程。桌面、终端和 MCP 复用相同的清单及执行逻辑，调用权限继承自各自的启动进程。

兼容旧流程的客户端先发 `initialize`，服务返回协议版本、服务端信息和能力声明。客户端随后请求 `tools/list` 获取工具和参数定义，并以 `tools/call` 执行。代码也实现了 `2026-07-28` 发现流程的 `server/discover`，以及 `2024-11-05`、`2025-03-26`、`2025-06-18`、`2025-11-25` 的旧版初始化流程。工具是否暴露由清单中的发布设置决定。

| 想看哪部分 | 源码入口 |
| --- | --- |
| 命令行入口、清单选择和客户端配置 | [main.go](main.go)、[config.go](config.go) |
| 窗口、WebView2、托盘 | [desktop_windows.go](desktop_windows.go)、[desktop_webview_windows.go](desktop_webview_windows.go) |
| 工作台 API、界面和离线手册 | [ui.go](ui.go)、[ui/](ui/) |
| MCP 请求处理和工具变更订阅 | [mcp.go](mcp.go)、[mcp_tool_changes.go](mcp_tool_changes.go) |
| 执行命令和编排工作流 | [runner.go](runner.go)、[command_windows.go](command_windows.go)、[loop.go](loop.go) |
| MySQL 连接与查询、Windows 凭据 | [mysql_source.go](mysql_source.go)、[mysql_secret_windows.go](mysql_secret_windows.go) |
| 历史、协议日志和便携包 | [history.go](history.go)、[mcp_log.go](mcp_log.go)、[record_storage.go](record_storage.go)、[workspace.go](workspace.go)、[pack.go](pack.go) |

## 工作区、日志与升级

配置文件按以下顺序选择。`--config` → `LOCAL_MCP_KIT_CONFIG` → EXE 同目录的 `local-mcp-workspace.json` → Windows 默认 `%APPDATA%\local-mcp-kit\config.json`。工作台与 MCP 客户端要指向同一份清单才能看到同一套工具。

| 数据 | 保存在哪里 | 如何查看 |
| --- | --- | --- |
| 工具、工作流、提示模板和资源 | 当前 JSON 清单 | **工具库**、**可视化编排**、**高级模式** |
| 运行记录 | 清单文件名后加 `.history.json` | **运行记录**。最近 50 条，上限 2 MiB，可选择保留参数和输出 |
| MCP 协议日志 | 清单文件名后加 `.mcp-log.json` | **MCP 日志**。最近 100 条，上限 2 MiB，默认摘要，可切换为完整 JSON |
| 调用统计 | 清单文件名后加 `.stats.json` | **调用统计**。记录次数、状态和耗时 |

升级时退出旧工作台，用新版 EXE 打开原工作区。运行记录和 MCP 日志可在对应页面看文件路径和占用、清空或导入旧文件。导入会合并去重，并按留存上限保留最近的记录。

若要把工作区迁到另一台机器，在 **工作区** 创建便携工作区，再复制目录。若只想分享某条流程，可导出 `.mcpkit.json`，在目标机检查外部依赖、选择本机数据库连接，再导入。具体步骤见[迁移和备份](docs/USER_GUIDE.md#迁移和备份)。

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
