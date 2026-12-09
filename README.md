# Hyper-V VM Assistant

为 **云电脑 / AI Agent 云端运行场景** 打造的 Windows Hyper-V 可视化管理工具。

当 AI Agent 运行在云端 Windows 主机上时，经常需要批量创建、克隆、启动、停止和回收虚拟机。
本项目把原本分散在 PowerShell 脚本里的 Hyper-V 操作，做成一套带任务队列、HTTP API 和网页控制台的
桌面应用：既适合人工在宿主机上操作，也适合业务系统、计费系统和自动化 Agent 通过 API 调用。

> Wails v3 + Go + Vue 3 + Naive UI
> 仓库：<https://github.com/ImYoyoData/HyperV-VMManager>
> 更新日志：<https://github.com/ImYoyoData/HyperV-VMManager/blob/main/CHANGELOG.md>

## 为什么做这个

- 云电脑场景下，虚拟机创建/克隆是**耗时操作**，需要异步执行、排队、查询进度，而不是阻塞脚本。
- AI Agent 和业务系统需要一套**稳定的 HTTP API**，用任务 ID 查询是否完成、失败原因和日志。
- 固定管理运行应用的这台 Hyper-V 主机，避免远程控制台凭据委派导致的连接失败。
- 运维人员需要 GUI，自动化脚本需要 API，两者应该共用同一个任务队列和同一套状态。
- 网页控制台让没有安装桌面端的场景也能通过浏览器管理；配合内网穿透可用于远程运维。

## 主要功能

### 环境检查与权限

- 应用以管理员权限运行（Windows 清单要求 `requireAdministrator`）。
- 启动时检查 Windows 版本、CPU 虚拟化、SLAT、Hyper-V 组件、vmms 服务、增强会话，
  以及**物理内存、磁盘空间、固件模式与安全启动、嵌套虚拟化**。
- 每项检查都给出三样东西：**影响什么**（不修会怎样）、**修复步骤**（按顺序照做）、
  **可复制命令**（管理员 PowerShell，一键复制）。不是只说"不满足条件"。
- 检查项区分「阻断使用」与「可稍后处理」，并按严重程度排序：错误项排最前，通过项沉到最后；
  需要重启才生效的项会单独标注「需重启」。
- 家庭版等不支持 Hyper-V 的系统会说明原因（内核保留了平台组件但微软不支持），
  并给出升级路径与替代方案（服务器端远程管理、WSL2 等）。
- 虚拟化未开启时给出各品牌 BIOS 按键与选项名称；内存或磁盘不足时给出降配与清理方案。
- **一键启用 Hyper-V**：组件未启用时可点击按钮直接安装（需管理员），
  执行前明确告知需要重启；已启用时不会重复安装，家庭版直接拒绝。
- **诊断报告一键复制或下载**：主机、系统、CPU、内存、磁盘、固件、虚拟化、组件与服务状态，
  加全部检查明细，可直接粘给技术支持或 AI 排查；报告不含任何账号或密码。
- 环境检查结果缓存 30 秒，避免每次进入页面都跑一遍较慢的 PowerShell；
  点「重新检查」会跳过缓存强制刷新。

### 本机管理

- 应用固定管理当前这台电脑上的 Hyper-V，不再提供“添加计算机 / 切换计算机 / 远程 VMConnect”入口。
- 侧边栏底部和总览页显示本机名称、Hyper-V 状态和权限；无需先连接主机即可操作。
- 远程 Hyper-V 管理已从界面移除；如果确实需要，请在目标主机上运行本应用，或通过本机 API/网页控制台访问目标主机上的服务。
- 以前的远程主机配置文件 `hosts.json` 不会再被读取或写入，可以安全删除。

### 虚拟机管理

- 列表、搜索、状态过滤、详情、VMConnect 连接。
- 名称按数字自然排序，`虚拟机win10-2` 会排在 `虚拟机win10-10` 前面。
- 多选批量启动 / 批量关机 / 批量删除：不同虚拟机的任务并行执行，不用一台台等；批量删除需要输入「删除」二次确认。
- 硬盘覆盖：选择一台已关机、同代的虚拟机，用它的硬盘内容覆盖目标机，目标机保留名称、内存、网络配置，无需重新克隆。
- 快照（检查点）：创建、列出、恢复到某个快照、删除；运行中可创建，恢复前需关机。
- 电源操作：启动、关机、强制断电、保存、暂停、恢复、重启；强制断电会等待状态转换、尝试 WMI 关闭，必要时终止卡住的虚拟机工作进程。
- 新建向导：代数、目录、空硬盘/差异磁盘/完整复制、ISO、内存、动态内存、CPU、交换机、带宽、检查点。
- 磁盘分配：可选择目标磁盘和独立的虚拟硬盘目录；空硬盘支持动态扩展或固定大小，并显示目标磁盘可用空间。
- 克隆向导：完整复制或差异磁盘两种方式；完整复制可指定临时导出目录，差异磁盘创建快、占用小，但依赖源盘；可同时复制源虚拟机的远程桌面账号密码。
- 硬盘覆盖：选择一台已关机、同代的虚拟机，用它的硬盘内容覆盖目标机，目标机保留名称、内存、网络配置，无需重新克隆；虚拟机列表支持多选后批量覆盖多台目标。
- 嵌套虚拟化：在支持的主机上可于新建、克隆、编辑时开启，开启后自动为虚拟网卡启用 MAC 地址欺骗；不支持的主机会自动隐藏该选项。
- 编辑：内存、CPU、网络、带宽、重命名、检查点、嵌套虚拟化。
- 硬盘编辑：显示每块硬盘的虚拟容量、实际文件占用和最低安全容量，支持扩容/缩容；缩容前二次确认并提示数据丢失风险，可一键使用建议容量。
- 资源建议：新建和克隆时显示 CPU / 内存 / 目标磁盘的“可用、总量、建议值”，用绿 / 橙 / 红区分充足、紧张和不足。
- 删除：输入名称二次确认，可选删除虚拟机文件目录。

### 虚拟机模板与批量创建

- 「虚拟机模板」页把一套建机参数存成模板，两种方式：
  - **空硬盘新建**：代数、内存、CPU、磁盘大小、可选 ISO。
  - **从基准机差异磁盘克隆**：秒级创建，节省磁盘空间。
- 填写数量和名称前缀即可批量创建，提交前预览生成的名称（`web-001`、`web-002` …）。
- 每台生成独立任务并行执行；部分失败不影响其他条目，失败原因逐条列出。
- 模板保存在 `%AppData%\HyperV-VMManager	emplates.json`。

### 实时资源指标

- 后台每 5 秒用 `Measure-VM` 采样一次，每台虚拟机保留最近 10 分钟历史。
- 虚拟机详情抽屉显示 CPU 百分比、内存分配与需求、网络上下行、磁盘读写，
  以及最近 2 分钟的 CPU 趋势折线。
- 采样不可用时给出可读说明（Hyper-V 未安装、服务未启动或权限不足），
  不会把 PowerShell 原文甩到界面上。

### 任务队列

所有写操作（克隆、新建、编辑、删除、电源、快照）进入**按虚拟机分组的任务队列**：

- 任务状态：`queued` / `running` / `succeeded` / `failed` / `canceled`。
- 进度（0-100）、当前步骤、详细日志。
- 支持取消、清理已完成任务。
- **不同虚拟机并行执行**：同时对 10 台虚拟机执行关机，10 个任务同时开始，不需要排队等待。
- **同一虚拟机串行执行**：对同一台机器的多个操作按提交顺序执行，避免磁盘、网络和电源配置互相踩踏。
- **克隆按源机串行**：同一台源虚拟机的多个克隆排队导出，不同源虚拟机的克隆可以并行。
- 并发上限 4 个任务，避免一次性启动过多 PowerShell 进程拖慢宿主机。
- 历史持久化到 `tasks.json`（最近 500 条）；应用异常退出后，中断任务会标记为失败。

### 响应式（手机 / 平板）

- 网页控制台适配手机与平板：窄屏侧栏收起为抽屉，工具栏竖排，表格按断点裁掉次要列。
- **窄屏自动取消表格的左右固定列**，避免固定的操作列把中间内容挤到看不见。
- 手机可完成日常运维：查看虚拟机、启动/关机、批量操作、看任务日志、打开浏览器远程桌面。

### 网页服务端与网页控制台

- 内置 HTTP 服务同时托管前端页面和 API，**打包进同一个二进制**，默认开启。
- 桌面端标题栏右侧提供服务端开关：显示“服务端 17890”时表示正在运行，点击可启动 / 停止；旁边的按钮可直接在浏览器打开。
- 设置页“网页服务端”提供相同的启动 / 停止按钮、监听地址、端口、账号密码和“在浏览器打开”，并说明桌面端与网页端共用同一个任务队列。
- 浏览器访问 `http://127.0.0.1:17890`，登录时需要完成**服务端校验的滑块拼图验证**；登录接口消费一次性 token，直接抓接口无法绕过或爆破密码。
- 网页端的目录、镜像和 ISO 选择使用内置的宿主机目录浏览弹窗，可以在浏览器里直接查看和选择这台电脑上的目录，不再要求手动输入路径。
- 监听地址、端口、用户名和密码只在桌面端显示；浏览器访问时隐藏这组配置，避免改端口后网页服务端自身失联。
- HTTPS：设置页“网页服务端 → HTTPS 证书”支持两类证书：
  - 一键申请免费的 Let's Encrypt 证书（ACME HTTP-01，90 天有效并自动续期）。
    证书只和域名绑定，和网页控制台使用哪个端口无关；申请时只需要让公网 80
    端口访问到本机的“验证端口”（默认 80，可改）。
    通过路由器或 frp 暴露时，增加一条“公网 80 → 本机验证端口”的映射即可；
    网页控制台可以继续使用其他公网端口，启用 HTTPS 后用 `https://域名:端口` 访问。
  - 使用已有证书：填写 PEM/CRT 证书链和私钥文件路径。用 DNS 验证申请的免费证书
    不需要任何端口映射，公网 80 被占用时用这种方式最省事。
  证书没准备好时服务端会继续使用 HTTP，并在设置页显示原因，不会把控制台切到打不开的地址。
- 默认只监听本机；如需公网访问，请启用 HTTPS 或配合反向代理 / 内网穿透，不要直接暴露明文端口。
- 端口转发、内网穿透配置和 API Key 管理在网页端与桌面端通用；VMConnect、打开本机管理工具这类必须依赖桌面进程的操作会在网页端直接隐藏。

### 控制台套壳（Windows / macOS）

Release 里额外提供两个轻量套壳（`HyperV-Console-Shell-*`）：

- 首次启动填写网页控制台地址（例如 `https://vmm.example.com:17890`），保存后记住；
  可以配置多个地址，之后每次打开会自动检测并选择延迟最低且能连通的一台。
- 菜单「服务器 → 切换服务器…」打开服务器列表：每个地址显示实时延迟，点击「连接」
  即可一键切换，也可以添加、删除或重新检测延迟。
- 所有地址都连不上时会直接提示重新配置，而不是停在浏览器的连接错误页。
- 使用系统自带 WebView 实现（Windows WebView2、macOS WKWebView），安装包约 12 MB，
  不再打包 Chromium，也不需要额外运行时。
- 套壳在本机 `127.0.0.1` 启动一个反向代理，由 Go 负责连接远程控制台并接受自签名证书，
  浏览器只访问本机 HTTP 地址。因此自签名 HTTPS、内网穿透的非 443 端口都能直接使用，
  剪贴板、全屏、通知等网页能力也不会受混合内容限制；登录 Cookie 在套壳重启后仍然有效。
- Windows 下载 `*-Windows-x64.exe` 直接运行；macOS 下载 `*-macOS-x64.dmg` 或
  `*-macOS-arm64.dmg`，打开后把应用拖进 Applications。macOS 版本未签名，首次打开
  请右键选择「打开」；若提示已损坏，执行
  `xattr -cr "/Applications/Hyper-V 控制台.app"`。
- 请只连接你自己管理的 Hyper-V 控制台。

### 浏览器远程桌面（无需安装客户端）

浏览器里可以直接操作虚拟机桌面，不需要 VMConnect，也不需要在虚拟机内安装任何软件：

- 虚拟机列表行菜单或详情抽屉中的“浏览器远程桌面”，侧边栏“虚拟机 → 远程桌面”，或直接访问 `/#/vms/console?vm=<虚拟机名>`。
- 「远程桌面」列表每张卡片显示正方形缩略图：运行中的虚拟机由服务端通过 Hyper-V WMI 每 60 秒读取当前画面；打开过远程桌面后优先显示该会话的最后一帧。
- 实现方式：浏览器内用 IronRDP 的 WebAssembly 客户端跑完整 RDP 协议（含 CredSSP/NLA），
  管理服务提供一个 WebSocket 中转端点 `/api/v1/vms/{name}/console`，代替浏览器完成
  TCP + X.224 + TLS 握手并把 TLS 之后的字节流转发进虚拟机。
- **不需要手动配端口转发或内网穿透**：中转由管理服务自己发起，直连虚拟机当前 IPv4 的 3389，
  和你在宿主机上能不能访问虚拟机网络是同一件事。
- 支持键盘、鼠标、滚轮、文字剪贴板（双向）、全屏；会话结束后自动释放按键。鼠标移入桌面会自动聚焦键盘，Ctrl+C / Ctrl+V 不需要先点桌面。
- Windows 键、Alt+Tab、Ctrl+Alt+Del 等会被本机系统截获的快捷键，用远程桌面工具栏的「组合键」发送；全屏时按 `Ctrl+Alt+Shift+K` 打开。
- 前提条件：
  1. 虚拟机**正在运行**，并且已经登录到桌面；
  2. 虚拟机内开启“远程桌面”（Windows 设置 → 系统 → 远程桌面），账号有远程登录权限；
  3. 虚拟机已获取到 IPv4（内部交换机 + NAT 或外部交换机都可以），多网卡时按虚拟交换机选择；
  4. 只支持 RDP（3389），固定端口，不能用来中转其他服务。
- 权限：网页登录会话可用；API Key 需要 `write` 及以上（远程桌面会把键鼠输入送进虚拟机）。
- 通过反代 / 内网穿透暴露网页控制台时，WebSocket 需要一并转发（`Upgrade` 头），否则远程桌面连不上；
  此时建议启用 HTTPS，否则密码与桌面画面都是明文传输。

### API Key 与自动化

- 支持创建多个 API Key，每个 Key 有独立权限。
- 权限：
  - `read`：查询虚拟机、任务和主机状态。
  - `write`：额外允许创建、克隆、编辑、删除、电源操作。
  - `admin`：额外允许修改设置和管理其他 Key。
- Key 配置在桌面端或网页端的“设置 → API 访问”中管理；Token 只在创建或重新生成时完整显示一次。
- 应用固定管理本机，API Key 不再需要配置计算机范围。
- 提交类接口返回 `202 Accepted` 与任务对象，用任务 ID 轮询状态与进度。

### 外观与窗口

- 无边框窗口 + 自定义标题栏，支持拖动、最小化、最大化、关闭。
- 主题跟随系统，也可手动切换浅色 / 暗色；设置立即预览并持久化。
- 第一次关闭窗口时询问“直接关闭”还是“最小化到系统托盘”，选择后记住；设置中可随时修改。
- 系统托盘支持显示主窗口和退出。

### 关于与更新

- 设置页底部“关于”展示应用 logo、版本、Wails 版本、作者和仓库地址。
- “检查更新”会查询 GitHub 最新 Release 并提示是否有新版本。
- 仓库：<https://github.com/ImYoyoData/HyperV-VMManager>

## 环境要求

- Windows 10/11 **专业版、专业工作站版、企业版、教育版**，或 Windows Server；家庭版不包含客户端 Hyper-V。
- CPU 支持硬件虚拟化（Intel VT-x / AMD-V）与 SLAT，BIOS/UEFI 已开启虚拟化。
- 已启用 Hyper-V 功能（Hyper-V 管理工具 + Hyper-V 平台）。
- 管理员权限。

## 开发

```powershell
# 需要管理员终端（应用清单要求管理员权限）
wails3 dev
```

单独调试前端：

```powershell
cd frontend
npm install
npm run dev
```

测试与类型检查：

```powershell
go test ./internal/...
cd frontend
npx vue-tsc --noEmit
```

## 纯服务器模式

桌面端在标题栏提供一键启动 / 停止网页服务端，桌面和浏览器可以同时使用，共用同一个任务队列。

也可以不启动桌面窗口，只运行网页服务端：

```powershell
# 任意构建都支持显式 headless
.\hyperv-vmmanager.exe -headless

# -tags server 构建的二进制默认就是 headless
wails3 task build:server
.\bin\hyperv-vmmanager-server.exe
```

Release 中也提供 `HyperV-VMManager-server.exe`（Windows x64，无窗口），适合服务器或没有桌面的环境。
启动后会打印网页地址、登录用户名和密码（来自 `settings.json`）。浏览器登录需要完成服务端校验的滑块验证；
服务端停止后网页会立即断开，重新启动后原任务历史和配置仍然保留。

服务端默认会在启动时通过 UAC 请求管理员权限：Hyper-V 的所有操作都要求提权，
普通权限下建机、开机、删除会全部失败。自动化环境（CI、容器、由服务管理器以
SYSTEM 身份运行的服务）无法响应 UAC 弹窗，用 `-no-elevate` 跳过：

```powershell
.\bin\hyperv-vmmanager-server.exe -headless -no-elevate
```

## 构建

```powershell
wails3 build                    # 当前架构
wails3 task build ARCH=amd64    # x64
wails3 task build ARCH=arm64    # ARM64
wails3 task build ARCH=386      # x86
```

> Windows 的管理员清单（`build/windows/wails.exe.manifest`，`requireAdministrator`）和 exe 图标
> 通过 `generate:syso` 打包进程序。`wails3 build` / `wails3 task build` 会自动生成 `.syso`；
> 如果直接运行 `go build`，不会嵌入清单和图标，启动时就不会弹出 UAC，任务栏也可能显示默认图标。

安装包（需要 NSIS）：

```powershell
wails3 package
```

## 数据目录

```
%AppData%\HyperV-VMManager\
└── settings.json   # 默认硬件参数、主题、关闭行为、网页服务端、内网穿透、API Key

D:\HyperV-VMManager\logs\          # 默认日志目录，优先使用 D/E/F 等非系统盘
├── tasks.json      # 最近 500 条任务历史
└── app-YYYY-MM-DD.log
```

- 只有 C 盘时自动回退到 `%AppData%\HyperV-VMManager\logs`。
- 日志与任务历史目录可以在“设置 → 日志与任务队列目录”中修改。
- 旧版本遗留的 `hosts.json` 不会再被读取或写入，可以安全删除。

## HTTP API 摘要

在桌面端“设置 → 网页服务端”中查看监听地址与端口；API Key 在“设置 → API 访问”中创建。

```
GET    /api/v1/health                  健康检查（公开）
GET    /api/v1/skill.md                AI 技能包（公开，Markdown）
POST   /api/v1/auth/captcha            获取滑块验证挑战（公开）
POST   /api/v1/auth/captcha/verify     校验滑块位置，返回一次性登录 token（公开）
POST   /api/v1/auth/login              网页登录（必须携带 captchaToken）
GET    /api/v1/host                    本机信息
GET    /api/v1/capabilities            主机能力（TPM / 安全启动 / 嵌套虚拟化等）
GET    /api/v1/capacity                CPU / 内存 / 磁盘容量
GET    /api/v1/switches                虚拟交换机列表
GET    /api/v1/nat                     NAT 网络列表
GET    /api/v1/fs/list?path=...        只读目录浏览（网页端选择路径用）
GET    /api/v1/tunnel                  内网穿透状态
GET    /api/v1/vms                     虚拟机列表
POST   /api/v1/vms                     新建虚拟机
POST   /api/v1/vms/{name}/clone         克隆虚拟机
PATCH  /api/v1/vms/{name}              编辑虚拟机
DELETE /api/v1/vms/{name}?deleteFiles=true
POST   /api/v1/vms/{name}/power        电源操作
GET    /api/v1/vms/{name}/console/check 远程桌面预检（返回虚拟机 RDP 地址）
GET    /api/v1/vms/{name}/console?network=<交换机>
                                       浏览器远程桌面 WebSocket 中转（需 write 权限）
GET    /api/v1/tasks                   任务列表
GET    /api/v1/tasks/{id}              任务详情（状态 / 进度 / 日志）
GET    /api/v1/tasks/stats             任务统计
POST   /api/v1/tasks/{id}/cancel       取消任务
GET    /api/v1/portforwards            端口转发规则
POST   /api/v1/portforwards/reconcile   立即重算端口转发
```

应用内“API 文档”页面还提供 **一键复制 AI 提示词** 与 **下载技能包**，也可以直接访问
`/api/v1/skill.md` 把接口说明交给其他 AI。

示例：

```bash
curl -X POST "http://127.0.0.1:17890/api/v1/vms/win11/clone" \
  -H "Authorization: Bearer <key>" \
  -H "Content-Type: application/json" \
  -d '{"newName":"win11-clone","targetDirectory":"D:\\VMs",
       "stopSourceIfRunning":true,
       "memory":{"startupMB":4096,"dynamic":false,"minimumMB":1024,"maximumMB":8192},
       "cpuCount":4,"switchName":"","bandwidthMbps":100}'

curl -H "Authorization: Bearer <key>" \
  "http://127.0.0.1:17890/api/v1/tasks/T20261126153001A1B2"
```

完整参数说明见应用内“API 文档”页面。

## 内网穿透

内置 **frp 官方客户端库**（fatedier/frp，Apache-2.0），frpc 直接编译进应用，不需要额外下载 `frpc.exe`。
“内网穿透”是一个独立菜单，不再放在设置页里。

### 自建服务器（推荐）

仓库里的 `tunnelserver/` 是一个独立的内网穿透服务端程序：把 frps 包在里面，用
「连接端口 + 密钥 + 允许端口范围」三个配置启动，并额外提供带密钥的检测接口。
支持 Linux（amd64/arm64）和 Windows（amd64/arm64），构建方式见 `tunnelserver/README.md`。

1. 在服务器上运行 `hv-tunnelserver`，首次启动会生成 `hvfrps.toml` 和随机密钥；
2. 在应用里打开“内网穿透 → 新建自建服务器”，填写地址、连接端口（默认 7000）和密钥；
3. 点“检测服务器”确认在线，之后点“添加端口”即可逐个映射。

添加端口时：

- 指定的公网端口会先由服务端检测，已被占用或不可用会直接拒绝；
- 公网端口留空时，服务端会在允许范围内随机分配一个可用端口并固定下来；
- 保存后 frpc 会实际连接一次，失败会自动回滚，不会留下半成品配置；
- 已经连接的端口会显示真实公网端口和运行状态。

### 第三方服务商

“粘贴 frpc 配置”支持整段 TOML，自动识别 `user`、`auth.token`、`serverAddr/serverPort`、
`transport.tls.*` 和 `[[proxies]]`。一条配置里的所有 TCP 代理会归入同一条穿透配置，
每条代理对应一个公网端口；粘贴成功后原始内容立即清空，Token 不会显示在界面上。

### 端口转发与虚拟机 IP

虚拟机端口不再需要手动抄 IP。在独立的“端口转发”页面选择虚拟机和服务端口即可：

- 后台每 20 秒读取一次虚拟机 IPv4，IP 变化后自动更新 Windows portproxy；
- 虚拟机未运行或暂时没有 IP 时规则显示“等待虚拟机”，旧映射会自动移除；
- 端口转发使用 Windows portproxy（仅 TCP），外部端口监听在宿主机所有网卡；
- 内网穿透添加端口时可以直接选择端口转发规则，自动填入 `127.0.0.1:外部端口`；
- 停用或删除规则会立即清理 portproxy；应用重启后也会移除已停用规则的旧映射；
- 只把监听在 `0.0.0.0` 的映射视为已生效，外部工具留下的其他监听地址会被自动纠正；
- 宿主机外部端口不能占用网页服务端端口，避免抢占网页控制台；
- 多网卡虚拟机可以指定跟随哪块虚拟交换机，避免多个 IPv4 时映射到错误网段；
- 虚拟机列表暂时读取失败时，固定 IP 规则仍会继续生效。

需要把网页控制台本身暴露到公网时，在任意一条自建/第三方配置里添加一个本地端口为
网页控制台端口（例如 `127.0.0.1:17890`）的映射即可，不再需要单独的“默认 frps 连接”。

## 目录结构

```
main.go                       Wails 装配、无边框窗口、系统托盘、关闭行为
internal/hyperv/              Hyper-V 客户端、PowerShell 执行层、环境检测、能力探测
internal/tasks/               按虚拟机分组的任务队列与持久化
internal/hosts/               主机配置存储
internal/service/             Wails 绑定门面、任务提交、API Key、设置
internal/portforward/         端口转发规则存储（可绑定虚拟机、跟随 IP）
internal/tunnel/              frpc 客户端封装、粘贴配置解析、自建服务端探测
internal/httpapi/             内置网页控制台 / HTTP API / 登录会话 / 滑块验证
internal/settings/            设置读写与迁移
tunnelserver/                 独立的内网穿透服务端（frps 封装 + 检测接口）
shell/                        Windows / macOS 网页控制台套壳（Wails + 本机反向代理）
frontend/src/pages/           总览、虚拟机、新建、克隆、任务、网络、端口转发、内网穿透、主机、设置、环境、API 文档
docs/architecture.md          总体设计与 API
docs/roadmap.md               端口映射、网页访问、内网穿透设计
```

## 已知限制

- 当前版本固定管理本机，不提供远程主机切换和远程 VMConnect；网页端也不能启动 VMConnect，需要到桌面端连接控制台。
- 浏览器远程桌面只中转 RDP（3389），并且要求虚拟机已运行、已获取 IPv4、虚拟机内已开启远程桌面。
- 克隆使用 `Export-VM` + `Import-VM`，需要足够的临时磁盘空间，耗时会随虚拟硬盘大小增加。
- 取消运行中的任务会终止 PowerShell 进程，可能留下部分导出/导入文件。
- 端口映射使用 Windows NAT + portproxy（仅 TCP），可绑定虚拟机并自动跟随 IP；内置 frp 穿透需要可访问的 frps 服务器或自建 `hv-tunnelserver`。
- 请勿在家庭版 Windows 上使用；应用会提示升级到支持 Hyper-V 的版本。

## CI / 发布

- 推送到 `dev`：构建 Windows x64 / ARM64 / x86，不发布。
- 推送到 `main`：构建三个架构，并按 `build/config.yml` 版本号创建 GitHub Release；同时构建 Linux/Windows 的 `hv-tunnelserver` 服务端和 Windows/macOS 的控制台套壳并附带到 Release。
- 控制台套壳的源码在 `shell/`，本地构建 Windows 版：`.\shell\build.ps1 -Version <版本号>`；macOS 版需要在 macOS 上执行 `./shell/build-macos.sh <版本号>`。
- 详见 `.github/workflows/build.yml`。

## 许可

见 [LICENSE](LICENSE)。
