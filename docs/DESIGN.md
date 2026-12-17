# AgyHub — Antigravity CLI Hub 多机管理与聚合平台设计方案

## 一、项目定位与三种运行形态

AgyHub 采用 **Monorepo + 单核多形态** 架构：同一套 **纯 Go 后端核心** 与同一套 **React Web 前端**，按需编译为多种产物与运行形态：

| 形态 | 产物 | 适用场景 | 核心能力 |
| :--- | :--- | :--- | :--- |
| **Agent 节点** | `agyhub agent`（纯 Go 单文件，零 CGO） | 每台运行 `agy --hub` 的 Windows / Linux / macOS 机器 | 托管本机 `agy` 进程（启停/更新/日志/解析 Token）、向 Server 注册心跳、提供本地反向代理或反向隧道 |
| **Web Server 模式** | `agyhub server`（纯 Go 单文件，内置前端） | NAS、Linux 常驻机、软路由、或任意主机 | 通过 `//go:embed` 内嵌 Web 前端，提供 HTTP/HTTPS 管理控制台、鉴权、汇总所有节点状态与跳转入口；支持 `--with-agent` / `agyhub all` 一体机模式 |
| **Desktop 桌面应用** | `AgyHub.exe` / `AgyHub.app`（**Wails v3**） | Windows / macOS 日常操作主力机 | 包装同一套 Web UI；支持两种模式切换：**① 本机直接作为 Server 运行**，或 **② 连接远程 `agyhub server`**；提供原生多窗口管理与系统托盘快捷切换 |

---

## 二、技术栈选型

1. **后端与内核：Golang（纯 Go，核心零 CGO）**
   - `cmd/agyhub` 保持 100% 纯 Go，可一键交叉编译 Windows / Linux / macOS（`amd64` / `arm64`）单二进制文件。
   - HTTP / WebSocket：`net/http` + `github.com/gorilla/websocket`
   - 配置文件：`gopkg.in/yaml.v3`
   - 系统调用：`golang.org/x/sys`（Windows Job Object / 控制台信号；Unix 进程组信号）
   - 反向隧道多路复用（Phase 2）：`hashicorp/yamux`
   - 持久化存储：Phase 1 使用原子写入 JSON（`data/nodes.json`），Phase 2 升级为纯 Go SQLite（`modernc.org/sqlite`）
   - 前端内嵌：`//go:embed all:dist`

2. **Web 前端：React + TypeScript + Vite + Tailwind CSS**
   - 构建产物输出至 `web/dist`，同时供 **Web Server（`//go:embed`）** 和 **Wails v3 Desktop** 复用，保证界面与交互 100% 一致。

3. **Windows / macOS 桌面打包：Wails v3**
   - 采用新一代 **Wails v3** 架构（面向 Go + WebView 的原生多窗口与系统托盘一级对象模型：`application.New`、`app.Window`、`app.SystemTray`）。
   - 直接复用系统原生 WebView（Windows WebView2 / macOS WKWebView），无需额外维护 Rust/Node 运行时，安装包轻量。
   - 桌面壳独立放在 `cmd/agyhub-desktop` 与 `internal/desktop`，与 `cmd/agyhub` 无头 CLI/Server/Agent 完全解耦，确保无头二进制交叉编译不受任何影响。

---

## 三、系统架构与网络拓扑

```mermaid
flowchart LR
    subgraph Clients["访问端"]
        Browser["浏览器 (Web Server 模式)"]
        Desktop["AgyHub Desktop (Wails v3 Win / macOS)"]
    end

    subgraph Control["主控端 (agyhub server 或 Desktop 内置 Server)"]
        WebUI["内嵌 Web 管理前端 (web/dist)"]
        API["Control API & WS Hub"]
        TunnelGW["隧道网关 (Phase 2: 每节点独立端口)"]
        Store[("Node Store (JSON -> SQLite)")]
    end

    subgraph NodeWin["Windows 节点 (agyhub agent)"]
        SupWin["agy Supervisor"]
        AgyWin["agy --hub (127.0.0.1:18318)"]
        ProxyWin["LAN 反代 / yamux 客户端"]
    end

    subgraph NodeLinux["Linux 节点 (agyhub agent)"]
        SupLin["agy Supervisor"]
        AgyLin["agy --hub (127.0.0.1:18318)"]
        ProxyLin["LAN 反代 / yamux 客户端"]
    end

    Browser --> WebUI
    Desktop --> WebUI
    WebUI <--> API
    API <--> Store
    ProxyWin <-->|"WS 控制 + yamux 隧道"| API
    ProxyLin <-->|"WS 控制 + yamux 隧道"| API
    ProxyWin --> AgyWin
    ProxyLin --> AgyLin
    SupWin -.->|"启停 / 更新 / 抓取 Token"| AgyWin
    SupLin -.->|"启停 / 更新 / 抓取 Token"| AgyLin
    Browser -.->|"打开 Hub (直连或经隧道端口)"| TunnelGW
    TunnelGW -.-> ProxyWin
    TunnelGW -.-> ProxyLin
```

### 为什么不能使用 `/proxy/<node>/` 子路径反代？

`agy --hub` Web UI 属于现代 SPA，内部请求依赖根路径（`/assets/...`、WebSocket 与 RPC 路径）。子路径反代会导致静态资源 404 以及多节点同 Origin 下的本地存储/状态冲突。因此 AgyHub 采用独立 Origin 策略：

1. **Phase 1：局域网直连反代模式（默认，最低延迟）**
   - Agent 在本机启动 Go `httputil.ReverseProxy`（`FlushInterval: -1`，原生支持 WebSocket），将局域网 IP 上的 `proxy_port`（如 `:18319`）转发至 `127.0.0.1:18318`。
   - 代理请求时重写 `Host` 与 `Origin` 为 `localhost:<hubPort>`，使局域网设备或 Tailscale 节点可直接访问。
   - 前端点击「打开 Hub」时按需向 Server 请求 `/api/nodes/{id}/open-url` 拼装 `http://<proxyHost>:<proxyPort>/#t=<token>` 打开新标签页。
2. **Phase 2：Server 反向隧道模式（无需被控机开入站端口）**
   - Agent 主动连向 Server 的长连接上承载 `yamux` 多路复用隧道，Server 为每个节点持久化分配独立端口（如 `:19001`、`:19002`）透明转发至远端 `127.0.0.1:18318`。

---

## 四、核心模块设计

### 1. `agy --hub` 进程托管（`internal/agent/supervisor`）

基于实测 `agy --hub --hub-port=18318` 控制台输出：

```text
Antigravity server is running.

Server version:  2.38.0
CLI version:  1.5.25

➜  Open in your browser:  http://localhost:18318/#t=<token>

Press Ctrl-C to stop the server.
```

- **启动与环境变量**：注入 `AGY_ENABLE_HUB=1`，执行 `agy --hub --hub-port=<port>`；自动探测 `agy` 路径（优先配置路径，其次 `PATH`，Windows 兜底 `%LOCALAPPDATA%\agy\bin\agy.exe`）。
- **日志解析与脱敏**：
  - 剥离 ANSI 转义序列，写入容量 2000 行的内存环形缓冲区（`RingBuffer`），支持按 `Seq` 增量拉取与实时推流。
  - 正则自动提取 `Server version`、`CLI version` 与 `#t=<hex>` 动态鉴权 Token。
  - 实时日志与列表接口中对 `#t=<token>` 做脱敏掩码（`#t=********`），原始 `hubToken` 仅在内存中保存并按需通过 `open-url` 接口返回给已鉴权前端。
- **跨平台分级优雅退出**：
  - **Linux / macOS**：通过 `Setpgid: true` 建立独立进程组；停止时先向进程组发 `SIGINT`（等价 `Ctrl-C`）等待 5 秒 → 超时发 `SIGTERM` 等 2 秒 → 兜底 `SIGKILL`。
  - **Windows**：通过 `CREATE_NEW_PROCESS_GROUP` 启动并绑定 **Job Object**（`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` 防止孤儿进程）；停止时向目标进程组发送 `CTRL_BREAK_EVENT` 等待 5 秒 → 超时则使用 `taskkill /PID <pid> /T /F` 与关闭 Job Object 彻底清理进程树（含 `language_server.exe` 子进程）。
- **安全更新流程（`agy update`）**：
  - 由互斥锁串行保护：记录当前是否运行 → 优雅停止 `agy --hub` → 置状态为 `updating` → 执行 `agy update` 并实时推流日志 → 若之前处于运行状态则自动重新拉起并刷新 `#t=` Token。
- **保活与状态机**：支持 `stopped` / `starting` / `running` / `stopping` / `updating` / `error` 六态流转，支持 `auto_start` 与意外退出的指数退避 `auto_restart`。

### 2. 通信协议与安全模型（`internal/protocol` & `internal/server`）

- **单向主动建连**：Agent 主动发起 WebSocket 连接至 Server `/ws/agent`，携带 `Authorization: Bearer <agent_token>`（服务端使用恒定时间比对 `subtle.ConstantTimeCompare`）。
- **双向消息与 RPC**：支持 `register`、`heartbeat`（5 秒周期）、`status`、`log` 实时上报，以及 Server 下发的 `command`（`start` / `stop` / `restart` / `update` / `get_logs` / `update_config`）与 `command_result` 异步响应。
- **管理前端鉴权**：Web Server 模式配置 `password` 时启用 HMAC-SHA256 签名 `HttpOnly` Session Cookie（`agyhub_session`），保护 `/api/nodes*` 与 `/ws/ui`。

### 3. Web 管理前端（`web/`）

- 技术栈：React 19 + TypeScript + Vite + Tailwind CSS v4 + `lucide-react`。
- 核心页面与组件：
  - **登录页**：当服务端开启密码保护时自动拦截展示。
  - **顶部概览与工具栏**：实时 WS 连接状态、总节点数 / 在线数 / 运行中 Hub 数统计、批量启动/更新、搜索与 OS/状态筛选、卡片/列表视图切换、深色/浅色主题切换、「扩展设置」弹窗、「添加节点」接入向导。
  - **节点卡片与操作**：OS/架构徽章、IP 与端口、状态徽章、Server/CLI 版本号、运行时长；主按钮「打开 Hub」（自动携带最新 `#t=` 打开新标签页）、启停/重启、更新 `agy`、实时日志抽屉、节点配置弹窗、删除离线节点。

### 4. Hub 扩展注入与内置插件系统（`internal/extensions`）

- **配置管理与下发**：由 Server 维护 `ExtensionsConfig`（SQLite 持久化）并通过协议同步至所有 Agent；Web 前端通过 `ExtensionsModal` 提供统一开关与参数配置。
- **HTML 注入与运行时 SDK（`runtime.js`）**：反代层在注入 `/_agyhub/ext/` 资源时于 `<head>` 阶段同步应用主题预设（零 FOUC），并提供共享的 `docked-top` 顶部停靠栏协调器与本地状态存储。
- **内置官方插件**：
  - **`theme`**：提供 `default`、`liquid-glass`（液态玻璃暗色设计系统）、`midnight`、`catppuccin-mocha`、`nord`、`tokyo-night`、`soft-light` 7 种预设及字体缩放（`85%`–`125%`）。
  - **`token-hud`**：通过会话状态与 Fiber 查找（含成本/步数兜底）实时展示上下文用量、阈值预警及每周剩余配额与重置倒计时，默认停靠于 `docked-top` 栏并适配 Liquid Glass 主题。
  - **`node-badge`**：提供节点标识胶囊、顶部色条（`accentBar`）与标签页标题前缀（`updateTitle`），默认停靠于 `docked-top` 栏。

---

## 五、项目目录结构

```text
agyhub/
├── cmd/
│   ├── agyhub/               # 纯 Go CLI 入口：server / agent / all / version
│   └── agyhub-desktop/       # (Phase 3) Wails v3 桌面端入口 (Windows / macOS)
├── docs/
│   └── DESIGN.md             # 架构与设计文档
├── internal/
│   ├── config/               # YAML / 环境变量 / CLI 配置与稳定 NodeID 持久化
│   ├── extensions/           # 内置 Hub 扩展插件资源（theme / token-hud / node-badge）与运行时 SDK
│   ├── protocol/             # Server ↔ Agent / UI 消息与数据模型
│   ├── agent/
│   │   ├── client.go         # WS 建连、心跳、重连、指令执行
│   │   ├── proxy/            # LAN 反向代理与 Host/Origin 重写
│   │   └── supervisor/       # agy 进程托管、解析、环形缓冲、跨平台优雅退出
│   └── server/
│       ├── api.go            # REST API、WS 路由与嵌入前端挂载
│       ├── auth.go           # Agent Token 与 UI Session Cookie 鉴权
│       ├── hub.go            # 节点注册表、RPC 等待器、UI 事件广播
│       └── store.go          # 节点元数据持久化（Phase 1 JSON，Phase 2 SQLite）
├── web/                      # React + TypeScript + Vite + Tailwind CSS
│   └── embed.go              # //go:embed all:dist 供 Server 与 Wails v3 共用
├── scripts/                  # 跨平台构建与自启脚本模板
├── Makefile
└── go.mod
```

---

## 六、分阶段实施路线

- **Phase 1：核心闭环 MVP（当前落地）**
  - 完成 `agyhub server`、`agyhub agent`、`agyhub all` 纯 Go 核心；
  - 完成 `agy --hub` 跨平台托管（优雅 Ctrl-C 退出、`#t=` 自动解析与脱敏、`agy update`）、LAN 反向代理、WebSocket 控制与实时日志；
  - 完成 React + Vite + Tailwind Web 管理前端并内嵌至二进制。
- **Phase 2：反向隧道与运维增强**
  - 接入 `hashicorp/yamux` 反向隧道 + Server 每节点独立端口网关；
  - 升级 `modernc.org/sqlite` 持久化与操作审计日志；
  - 完善 Linux `systemd`、Windows 任务计划程序、macOS `launchd` 一键安装脚本。
- **Phase 3：Windows / macOS 桌面应用（Wails v3）**
  - 基于 **Wails v3** 搭建 `cmd/agyhub-desktop`，复用 `internal/server`、`internal/agent` 与 `web/dist`；
  - 实现 Wails v3 原生系统托盘菜单（展示在线节点并一键打开 Hub）、多窗口管理（主控制台 + 可选独立应用内 Hub 窗口）；
  - 支持桌面端一键切换「本机作为 Server」与「连接远程 `agyhub server`」，输出 Windows（`.exe`）与 macOS（`.app` / `.dmg`）打包脚本。
