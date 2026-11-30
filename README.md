# Local MCP Kit

把现成的 Windows CLI、Python 脚本和可执行 JAR 注册成 MCP 工具。几条命令就能接入已有程序。Codex 和 CodeBuddy 只需配置一个 MCP 服务入口，也可以通过一次工具调用执行整个工作流。

Local MCP Kit is a portable stdio MCP server for Windows. It wraps command-line programs and exposes local workflows as MCP tools.

## 本地可视化工作台

Windows 双击 EXE 即可打开桌面工作台。窗口在鼠标所在屏幕居中打开，并按可用工作区和缩放比例选择初始大小。窗口内嵌 WebView2，启动时没有黑色控制台。关闭窗口时可选择最小化到托盘或直接退出，并可记住选择。点击托盘图标或再次双击 EXE 可恢复已打开的工作台。命令行和 MCP 服务可以独立启动。右键菜单中的 **设置** 可修改关闭行为、新工具的默认启动方式与输出编码。

工作台只监听本机回环地址。窗口需要系统的 [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/)。桌面加载失败或系统未安装 WebView2 Runtime 时，可以点击窗口或托盘里的 **用浏览器打开**。终端可以用 `ui --browser` 直接使用浏览器，或用 `ui --no-open` 只打印访问链接。支持 `--config 路径 ui` 打开指定清单。

| 页面 | 可以做什么 |
| --- | --- |
| 工具库 | 搜索、添加和编辑原生 CLI、Python、JAR。可临时试运行并查看输出、退出码和本次耗时。 |
| 可视化编排 | 从积木栏拖入工具、判断、循环和变量赋值。拖动积木或用箭头调整执行顺序，点击积木设置参数。也可切换自由画布布局。 |
| 工具或工作流 → 模板与资源 | 关联提示模板，勾选共用的文本、Markdown、JSON 资料，也可以管理独立模板和资源。 |
| 调用统计 | 查看工具和工作流的调用次数、成功与失败、平均耗时和最近耗时。 |
| 客户端接入 | 生成 Codex TOML 和通用 stdio JSON 配置，可复制到 CodeBuddy 或其他兼容客户端。 |
| 高级模式 | 导入、导出、格式化和校验完整配置文件。工具表单中的高级选项可编辑工作目录、解释器、stdin、编码、超时与精确参数数组。 |

第一次使用可以点 **载入示例**，试运行自带的文本整理和词数统计工作流。重复载入会补齐缺少的示例条目。若与自己的工具同名，工作台会为示例选择新名称。页面右上角的 **使用手册** 可离线阅读。顶部的 **运行命令** 可以按调用名、别名、简介速查工具和工作流，并一键复制调用名与简介。工具库也可直接复制。编辑已有工具时可改 MCP 调用名，保存时会更新本机工作流和提示词里的引用。保存已发布工具或工作流的变更后，服务会通知已连接的客户端重新拉取工具清单。新版 MCP 客户端需要先订阅变更通知。客户端若不处理通知，可以手动刷新或重连。

## Windows 命令与 AI 导入

| 想运行什么 | 启动方式 |
| --- | --- |
| `git --version`、`whoami.exe` | **直接运行 EXE / CLI**，填写程序和逐行参数 |
| `dir /b`、使用 CMD 语法的管道 | **CMD · 自由命令**，填写单行命令 |
| `Get-ChildItem`、PowerShell 管道 | 选 **Windows PowerShell 5.1** 或已安装的 **PowerShell 7+**，填写命令原文 |

在程序或解释器旁点击 **查找路径**，可从 PATH、Windows 系统位置和应用注册信息中选取路径。编辑时右侧显示启动命令与工作目录，**试运行** 中会把具体参数代入后显示实际命令。自由命令可在编辑器中修改，也可在试运行窗口临时修改。带入参的自由命令可使用标准输入模板。输出、错误、退出码和耗时在 **运行结果** 页签查看，可分别复制输出或错误。PowerShell 自由命令先显示可阅读的原文，展开 **启动详情** 可查看进程命令行和标准输入。表单的必填项以星号标记，缺项时会定位到对应字段。

工作台会显示当前 Windows 权限。试运行继承工作台的权限，MCP 调用继承启动 MCP 进程的权限。需要管理系统服务等操作时，可从 Windows 以管理员身份启动相应程序。

**工具库 → 导入工具 JSON** 提供可复制给 AI 的提示词和示例。将生成的单个工具 JSON 粘贴或从文件读入，校验后可在草稿里编辑和检查。新工具保存后默认发布给 MCP。可以在 **分组与发布** 中勾选仅本机，或在导入定义里显式设置 `localOnly: true`。

本地命令和 MySQL 查询可在保存前试运行。工具和工作流用同一名称供 MCP 调用，支持 1–128 个 ASCII 字母、数字、下划线、短横线和点，区分大小写。工具说明、参数值和结果可以使用中文。

在工具库编辑工具时可填写 **别名**。别名支持中文，在工具名称旁显示，也可以用来搜索。导入工具 JSON 时可用可选字段 `title` 填写别名。

## 导入、调试和分享工作流

1. 在 **可视化编排 → AI 提示词与 JSON 导入** 可以复制本机工具清单与工作流格式给 AI。粘贴生成的 JSON 后，校验并打开草稿，试运行后再保存。编辑现有流程时可用 **AI 编辑 / 导入** 把当前草稿放进提示词。
2. 导入他人分享的 `.mcpkit.json` 时，打开 **导入工作流包**，选择文件并预览依赖。有 MySQL 查询时选择本机连接，再确认导入。
3. 试运行时可展开积木的输入、输出、耗时与条件跳过原因，失败时可定位积木。结果可下载。
4. 在工作流卡片点 **导出包**，生成 `.mcpkit.json`。包包含依赖工具、Python 脚本或 JAR、可选的附加文件、提示模板、资源和示例参数。数据文件与脚本一起放在包目录。MySQL 连接及其密码在新机器重新配置。工作区内的包文件会随工作区迁移。
5. 在工具或工作流卡片点 **分组与发布**，可添加标签、按分组查找条目，或设为 **仅本机**。旧清单里的条目默认发布。仅本机工具仍可由已发布工作流在内部调用。
6. **运行记录**保留最近 50 次工具和工作流调用，文件上限为 2 MiB。默认记录入口、来源、配置版本、耗时、状态和退出码。可按名称、类型与状态筛选。在该工具或工作流的 **分组与发布** 开启详情留存后，参数及输出会写入清单旁的 `.history.json`，并可从记录中带入试运行。重新执行使用当前配置，执行前可以检查和修改参数。工作流包不包含历史，也不携带留存设置。

工具库的 **工具预设** 提供 PowerShell、Python、JAR 和 MySQL 表单模板。**依赖检查** 展示程序、运行时和工作目录问题，数据库连通性在 **开发连接** 测试。外部程序和脚本解释器仍需在目标机可用。导入预览可重绑路径。

CLI 操作如下。示例用 `$kit` 指代 EXE 路径。

```powershell
& $kit pack sample | Set-Content -Encoding utf8 orders.mcpkit.json
& $kit pack inspect orders.mcpkit.json | Out-Host
& $kit pack import orders.mcpkit.json | Out-Host
& $kit pack export order_reconcile_demo | Out-Host
& $kit dependencies | Out-Host
& $kit history | Out-Host
```

`pack sample mysql` 生成 MySQL 版。导入时在文件之后加 `orders=本机连接名`，连接名使用清单中实际的英文标识。

## 将 MySQL 查询导入为工具

在 **工具库 → 导入工具 JSON** 选择 **MySQL 查询**，复制 AI 提示词，把相关表的建表语句或字段说明以及查询需求填进去。将生成的 JSON 粘贴回来，绑定已保存的 MySQL 连接。导入打开查询草稿，可查看 SQL、参数和绑定顺序，再试运行、保存。查询沿用本机连接的凭据和只读事务。导入的查询保存后默认发布给 MCP，可在 **分组与发布** 中设为仅本机。

可视化编排保存后的工作流默认发布为一个 MCP 工具。假设工作流标识为 `check_order`，客户端用 `tools/call` 调用 `check_order`，传入工作流定义的参数，MCP 服务按编排运行内部步骤。把内部工具设为「仅本机」后，它还能被工作流使用，在 MCP 客户端中会隐藏这个内部工具的单独入口。

在工具的 **MCP 入参** 或 **工作流设置 → 工作流输入参数**，把「是否必填」改为 **选填** 或 **选填并设默认值**。已有入参保持必填。JSON 可以写成 `{"type":"integer","optional":true,"default":100}`。直接调用时可省略这个键，桌面试运行时可以直接填写，填写后自动勾选，也可以取消勾选省略该参数。省略且没有默认值时，命令模板中的占位符展开为空字符串，工作流会省略传给下游工具的对应绑定。下游参数也应设为选填，或为上游工作流参数设置默认值。

## MCP 日志

工作台侧栏的 **MCP 日志** 记录同一清单的原语名称、请求 ID、结果状态和耗时，可筛选工具、提示词和资源。默认只存摘要。在 **记录模式** 选择 **记录请求和响应 JSON** 并保存后，刷新即可查看和复制新报文。JSON 可能含工具输入或查询结果。常见凭据字段会被遮罩，正文中嵌入的敏感字符串仍可能出现。可暂停记录或清空日志。每个清单最多保留 100 条或 2 MiB，日志文件保存在该清单旁。

**运行记录**和 **MCP 日志**均显示文件位置和实际占用，也可独立清空。升级时用原工作区打开新 EXE，就能继续查看旧记录。换过工作区时，可分别选择 **导入旧记录** 读取原配置文件旁的 `.history.json` 和 `.mcp-log.json`。导入会合并去重，并按当前页面的条数和空间上限保留最近的记录。

## 在工作流里设置最终输出

要让客户端为第一步传值，在步骤参数的「数据来源」选择 **工作流输入（调用时填写）**，点击 **设为工作流输入**。工具的参数类型和说明会带入工作流输入列表。随后可以在 **工作流设置 → 工作流输入参数** 修改说明、必填项或默认值。

打开工作流编辑器，先试运行一次获取样例。配置到一半时，可以选中某一步，点 **试运行到此步**，只执行该步及其前置步骤。点击 **最终输出 → 自定义 JSON → 添加输出字段**，填写返回的键名，选择前序步骤、工作流输入、工作流变量或固定值。选择步骤的 JSON 输出时，可以从试运行结果里选择字段，也可以手动填写 JSON Pointer。试运行某一步后，可从结果点 **选择下一步参数**。参数里可搜索并绑定样例字段，点 **绑定并试运行** 会带入上次填写的工作流入参，再执行到当前步骤。

例如，把人员查询的 `/first` 绑定到 `person`，把角色查询的 `/rows` 绑定到 `roles`。字段较多时，在自定义 JSON 中展开 **从试运行批量选字段**，按名称或路径筛选、勾选并添加。右侧 JSON 样例会随设置更新，字段名可以直接修改。返回的 JSON 保留对象、数组和数值类型。跳过的步骤和省略的工作流输入在最终输出中显示为 `null`。成功的 MCP 响应在 `content[0].text` 包含一份自定义 JSON。没有配置输出字段时，工作流返回最后一个已执行步骤的结果。

## 开发连接与流程判断

1. 在 **开发连接 → MySQL 连接** 填主机、库名和账号，测试后保存。建议使用仅有 SELECT 权限的账号。默认验证服务器证书。可信内网数据库没有启用 TLS 时，可在连接表单的 **TLS 模式** 里选 **关闭 TLS（内网）**，填写内网或回环 IP 后测试并保存。关闭后数据库连接不加密。Windows 可保存当前用户加密的本机密码，也可通过环境变量提供密码。密码不写入导出的配置。
2. 点 **写查询**，例如 `SELECT total_cents FROM orders WHERE id = ?`。添加整数入参 `order_id`，SQL 参数顺序填 `order_id`。查询在只读事务里执行，工作台试运行返回 `rows`、`row_count` 和 `first`。
3. 在画布添加查询和「判断 / 断言」。例如，左值选择查询输出的 JSON Pointer `/first/total_cents`，运算符选「大于」，右值填 `1000`。后续工具可选择「判断为真」或「判断为假」时执行，也可以把判断设为断言，结果为假就结束工作流。
4. 试运行后可以查看完成、跳过和失败的步骤。查询和工作流都能通过 MCP 调用。

MCP 调用成功时，直接执行 MySQL 查询或以单次 MySQL 查询作为最终输出的工作流，在 `content[0].text` 返回一份 JSON，例如 `{"row_count":1,"rows":[{"total_cents":1299}]}`。读取首行时使用 `rows[0]`。工作流内部的 JSON Pointer 可以继续读取 `/first`。每行包含 SQL 选择的列。

省略没有默认值的选填入参时，MySQL 会收到 SQL `NULL`。例如用 `WHERE (? IS NULL OR id = ?)` 实现可选筛选，并在 SQL 参数顺序中填 `order_id, order_id`。

每个查询可在 **高级选项** 单独设置 **返回行数上限** 和 **结果大小上限（字节）**。留空时分别使用 200 行和 65,536 字节，填 `0` 可关闭对应上限。导入 JSON 时对应字段为 `maxRows` 和 `maxResultBytes`。SQL 自己写的 `LIMIT` 仍按原语句执行。关闭应用上限后，结果仍会整体载入内存，MCP 客户端也可能有自己的接收限制。工作流的循环输出另有 64 KiB 上限。

### 在画布处理一批数据

在 **积木** 视图，从左侧拖入或点击添加积木，从上向下执行。拖动积木的手柄到另一块前面，也可用上下箭头排序。选择 **自由画布** 后，拖动节点改变位置，实线显示执行顺序，虚线显示条件来源。点 **自动排列** 可整理画布。

### 使用工作流变量

1. 点 **管理变量**，新建文本、整数、数字或布尔变量，例如 `order_id`。每次调用会从空文本、零或 `false` 开始。
2. 放一块 **设置变量** 积木。可将常量、工作流入参、前序输出或另一个变量写入它。比如从查询的 JSON Pointer `/first/id` 取值。
3. 在后续工具参数或判断的「数据来源」选择 **工作流变量**。循环也可以读取内容为 JSON 数组的文本变量。

导出的清单用 `variables` 声明变量，用 `{"variable":"order_id"}` 引用它。赋值积木示例：

```json
{"id":"save_order","assign":{"variable":"order_id","value":{"step":"query","output":"json","pointer":"/first/id"}}}
```


例如，先查出待处理订单，再加一个 **循环 / 逐项执行** 节点。

1. 循环的列表来源选查询步骤，列表路径填 `/rows`。
2. 选一个接受订单 ID 的本地工具。指定要填入的参数为 `order_id`，从每项取字段填 `/id`。
3. 有其他必填参数时，像普通工具步骤一样绑定。循环按输入顺序逐项执行，最多 50 项。下一步可以用 JSON Pointer `/0/json` 读取第一项解析后的 JSON 输出。

循环成功时返回 JSON 数组，每项含 `stdout`，有诊断时含 `stderr`，stdout 是合法 JSON 时另含 `json`。空数组返回 `[]`。单项失败会结束循环并报告项号。已经完成的外部操作由相应工具自行管理。循环也可以遍历固定数组，或接受一个内容为 JSON 数组的文本入参。

### 让提示模板带上工具资料

在工具卡片或工作流卡片点 **模板与资源**。新建提示模板时可以生成带入参的调用模板。模板通过 MCP `prompts/get` 返回已填好的文本，并在选用时带上关联工具名和勾选资源的内容。模型或客户端可以接着调用工具。兼容客户端可以把这个入口显示在斜杠菜单。资源也可通过 MCP `resources/read` 单独读取，同一份资料可复用。直接调用工具仍传工具参数并读取执行结果。

工具库的 **管理全部模板与资源** 可以处理共用资料和独立提示。完整清单的可视化设置也能通过 CLI 导出和应用。应用时会校验并替换整个清单。

```text
local-mcp-kit catalog export
local-mcp-kit catalog apply catalog.json
local-mcp-kit flow add flow.json --replace
```

### 迁移工作区

在工作台进入 **工作区 → 在 EXE 旁创建便携工作区**，或用 `local-mcp-kit workspace create`。如果需要指定另外一个文件夹，也可用 `workspace create 目录`，并将 EXE 放入该目录。程序把当前工具配置复制到 `local-mcp-workspace.json`。置于 EXE 同目录时，重新打开会自动使用它。`--config` 和 `LOCAL_MCP_KIT_CONFIG` 仍优先。

注册时，工作区内程序、脚本、解释器和工作目录的路径可保存为相对路径。迁移时复制 EXE、配置、脚本和 JAR。参数里的路径由程序自行解释，工作区外的绝对路径需自行调整。迁移到新机器后按需安装运行时、配置数据库密码，并重新生成客户端配置。

第三方组件及源码链接见 [THIRD-PARTY-NOTICES.txt](THIRD-PARTY-NOTICES.txt)。

## 1. 下载并试跑

在 [Releases](https://github.com/lhc44/local-mcp-kit/releases) 下载与 Windows 架构对应的 EXE。常见 Intel 和 AMD 电脑选 **x64**。把 EXE 放在固定位置，再用 PowerShell 打开所在目录。

```powershell
$kit = (Resolve-Path .\local-mcp-kit-windows-x64.exe).Path
& $kit version | Out-Host
& $kit add who_am_i --description '显示当前 Windows 用户' -- whoami.exe | Out-Host
& $kit run who_am_i | Out-Host
```

PowerShell 中管道会等待 GUI 子系统的 EXE 执行完成。用 `| Out-Host` 可直接查看输出，用 `| ConvertFrom-Json` 可读取 `run` 的 JSON 结果。

第一次注册会创建配置文件。Windows 默认路径是 `%APPDATA%\local-mcp-kit\config.json`。希望把配置和程序放在一起时，可以使用 `& $kit --config .\catalog.json add ...`。所有使用该清单的命令都需要同一个 `--config` 路径，也可以通过 `LOCAL_MCP_KIT_CONFIG` 环境变量指定。命令行参数优先。

服务本体只有一个 EXE，通过标准输入输出通信，由客户端启动。CLI 工具需要它自己的可执行文件，Python 和 JAR 分别使用机器上已有的 Python 和 Java。

## 2. 注册自己的程序

在工作台注册 `git --version` 时，选「命令行程序」，程序填 `git`，参数填一行 `--version`，MCP 入参留空。已在 PATH 上的可执行程序只需要填名称。其他程序可填完整路径，例如 `C:\Tools\tool.exe`。表单中的 **检查启动配置** 会显示找到的程序、参数和工作目录。

PowerShell 别名、内置命令、管道和重定向由 Shell 解释。可以把操作写到 `.ps1`，再通过 `powershell.exe -NoProfile -File` 调用。每个选项和脚本路径各占一行参数。

Python 和 JAR 也是通过命令行启动的程序。选择 Python 类型时只填脚本路径，选择 JAR 类型时只填 JAR 路径，工具会补好运行器和启动参数。像 `python -m my_package`、`java -cp ...` 这样的特殊启动方式，可以选「命令行程序」自行填写参数。


| 类型 | 写法 |
| --- | --- |
| 原生 CLI | `add 工具名 --description 描述 -- 程序.exe 参数...` |
| Python | `add 工具名 --kind python --description 描述 -- 脚本.py 参数...` |
| JAR | `add 工具名 --kind jar --description 描述 -- 程序.jar 参数...` |

`--param 'text:string:要处理的文本'` 声明一个 MCP 参数。`{{input.text}}` 将其传入指定的命令行参数，也可以传入 `--stdin` 所指定的标准输入模板。参数类型有 `string`、`integer`（64 位有符号）、`number` 和 `boolean`，参数名以小写字母开头，可包含数字、下划线、短横线，最长 64 字符。工具名使用 1–128 个 ASCII 字母、数字、下划线、短横线或点。

下面的示例使用仓库内的 [Python 脚本和 Java 源文件](examples)。构建示例 JAR 需要 JDK 17 或更新版本。

```powershell
& $kit add normalize_text --kind python --description '整理文本中的空白' --param 'text:string:原始文本' -- .\examples\normalize_text.py '{{input.text}}' | Out-Host

javac -encoding UTF-8 .\examples\WordCount.java
jar --create --file .\examples\word-count.jar --main-class WordCount -C .\examples WordCount.class
& $kit add word_count --kind jar --description '按空白统计词数' --param 'text:string:要统计的文本' --stdin '{{input.text}}' -- .\examples\word-count.jar | Out-Host

& $kit list | Out-Host
& $kit check | Out-Host
'{"text":"hello   local MCP"}' | & $kit run normalize_text --input -
```

`--runtime 'C:\path\to\python.exe'` 可指定虚拟环境里的解释器，JAR 可同样指定 `java.exe`。JAR 需要能通过 `java -jar` 启动。原生 CLI 是可直接启动的 EXE 或 COM，PowerShell 脚本可通过 `powershell.exe -NoProfile -File` 接入。注册时，带目录的程序路径、脚本路径和 `--cwd` 相对于当前 PowerShell 目录解析。手动编辑 JSON 时，相对路径按清单所在目录解析。默认工作目录也是清单所在目录。

部分 Windows Java 启动器会用系统代码页读取 JAR 路径。遇到中文路径时，工具会在 Windows 提供纯 ASCII 短路径的情况下使用该路径。如果启动器仍报 `Unable to access jarfile`，可将 JAR 和同目录依赖放到如 `C:\Tools` 的目录。需要把中文文本交给 JAR 时，可以用 `--stdin` 传入 UTF-8。

子进程的 stdout 和 stderr 默认自动识别 UTF-8 与 UTF-16，并在 Windows 上识别本机旧代码页。如果旧工具使用固定的 GBK、GB18030 或 UTF-16 编码，可在工具的 **高级选项 → 输出编码** 指定，也可在注册时使用 `--encoding gbk`、`--encoding gb18030` 或 `--encoding utf-16le`。此前明确配置了 UTF-8 的工具可改为 **自动识别**。Windows PowerShell 5.1 自由命令默认使用 UTF-8。CMD 自由命令的简单内置输出支持 Unicode，含管道或重定向的命令保持原有 CMD 编码行为。JSON 输入文件使用 UTF-8，支持文件开头的 BOM。Windows PowerShell 5.1 传中文时可以将输入保存成 UTF-8 文件，再用 `--input .\input.json`。

## 3. 编排成一个工具

工作流依次运行已注册的工具。示例 [text_pipeline.json](examples/text_pipeline.json) 将用户的 `text` 交给 Python，读取 Python 返回的 JSON 字段 `normalized`，再把它传给 JAR 计数。

```powershell
& $kit flow add .\examples\text_pipeline.json | Out-Host
'{"text":"hello   local MCP"}' | & $kit run text_pipeline --input -
```

工作流的 `with` 用来给该步工具的每个必填参数赋值。

| 写法 | 传入的值 |
| --- | --- |
| `"hello"`、`42`、`true` | 固定值 |
| `{"input":"text"}` | 调用工作流时传入的参数 |
| `{"step":"normalize","output":"stdout"}` | 指定前序步骤的标准输出原文 |
| `{"step":"normalize","output":"stderr"}` | 指定前序步骤的标准错误原文 |
| `{"step":"normalize","output":"json","field":"normalized"}` | 指定前序步骤 stdout 的一个顶层 JSON 字段 |
| `{"step":"normalize","output":"json"}` | 指定前序步骤 stdout 里的单个 JSON 字符串、数字或布尔值 |

中途失败会停止执行，并返回失败步骤和已经完成的步骤。成功返回最后一步的输出。本地命令默认超时 30 秒，MySQL 查询默认超时 20 秒，工作流默认总超时 120 秒。工具可用 `--timeout` 或编辑器调整，工作流可用 JSON 中的 `timeoutSeconds` 调整。命令的每个输出流最多保留 64 KiB，被截断的流无法作为后续步骤输入。超时和取消会结束直接子进程，子进程自行启动的其他进程由该程序管理。

## 4. 接入 Codex 和 CodeBuddy

先使用 `client` 生成包含本机绝对路径的配置片段。

| 客户端 | 生成命令 | 配置位置 |
| --- | --- | --- |
| Codex | `& $kit client codex` | `~/.codex/config.toml`，添加生成的表 |
| CodeBuddy CLI | `& $kit client codebuddy` | `~/.codebuddy/.mcp.json`，合并到现有 `mcpServers` |
| CodeBuddy IDE | `& $kit client codebuddy` | CodeBuddy 设置的 MCP 配置编辑器 |

Codex CLI 也可以直接添加默认清单。

```powershell
codex mcp add local_mcp_kit -- $kit serve
codex mcp list
```

重新启动或重连 MCP 后，可以在会话中说「用 `text_pipeline` 统计 `hello local MCP` 的词数」。服务每次列出或调用时读取最新有效配置。已开始的工作流使用调用开始时读取的配置。服务以 `notifications/tools/list_changed` 提醒已初始化的旧版客户端和已订阅的新版客户端；客户端收到通知后需要重新请求 `tools/list`。

[Codex 接入说明](https://learn.chatgpt.com/docs/extend/mcp?surface=cli) · [CodeBuddy CLI 接入说明](https://www.codebuddy.cn/docs/cli/mcp) · [MCP stdio 规范](https://modelcontextprotocol.io/specification/2026-07-28/basic/transports/stdio)

## 手动调用、提示模板与资源

在工作台按 `/`，输入名称后选择工具或工作流，填写参数并执行。也可以在 PowerShell 直接运行同名入口。

```powershell
'{"text":"hello local MCP"}' | & $kit /text_pipeline --input -
& $kit stats | Out-Host
```

- **Tools** 提供已注册的 CLI、Python、JAR 和顺序工作流。
- **Prompts** 提供带字符串参数的模板。正文可用 `{{input.text}}`，兼容的 CodeBuddy CLI 可选 `/local_mcp_kit:text_count` 一类入口。选择模板会把提示交给客户端，实际工具调用由客户端发起。
- **Resources** 提供你保存的 UTF-8 文本快照。可以从本机文件导入纯文本、Markdown 或 JSON。客户端只能读取已登记的 `local-mcp-kit://resource/<名称>`，资源 URI 本身不会被解释为本地路径。

工作台和终端的固定调用入口共享相同的执行逻辑。MCP、终端和工作台试运行都写入本地统计，记录次数、结果类别和耗时，不记录参数或输出。工作流按一次顶层调用统计，单独执行某个步骤工具时才计入该工具。统计文件在配置文件同目录，后缀为 `.stats.json`，保留最近 256 个入口的明细和累计总数。

v0.5 清单可由 v1.0 直接读取。打开旧工作流会按原执行顺序显示积木，原节点位置可以在「自由画布」中查看。

## 维护与构建

- `add ... --replace -- TARGET ...` 更新同名工具。完整参数见 `add --help`。
- `flow add FILE --replace` 更新同名工作流。
- `remove NAME` 删除入口。工作流引用的工具需要先修改对应工作流。
- `check` 检查清单、启动程序和工作目录。`run` 会实际执行工具并返回 JSON。
- 工具按当前 Windows 用户的权限执行。程序路径和参数模板由本地清单定义。注册接受模型输入的工具时，按目标程序的规则固定子命令并限制可变参数。

源码使用 Go 1.25 或更新版本。Windows 构建命令如下。

```powershell
$env:CGO_ENABLED = '0'
go build -trimpath -ldflags '-H=windowsgui -s -w' -o local-mcp-kit.exe .
```

GitHub Actions 会在 Windows x64 和 Linux 运行实际流程测试，并在 Windows 上确认桌面页面完成渲染、加载 EXE 图标、显示浏览器备用入口及正常退出。存在系统托盘时，还会验证关窗隐藏和托盘恢复。每个新版本发布 Windows x64、ARM64 以及 SHA-256 校验文件。MCP 服务支持 `2026-07-28` 的发现方式和 `2024-11-05` 至 `2025-11-25` 的初始化握手方式。

[MIT License](LICENSE)
