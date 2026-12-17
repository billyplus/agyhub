<div align="center">

# AgyHub

**面向 Antigravity CLI (`agy --hub`) 的统一控制面板与跨网段反向隧道管理平台（支持 Windows / Linux / macOS）。**

[English](./README.md) | 简体中文

[![Release](https://img.shields.io/github/v/release/billyplus/agyhub?include_prereleases&style=flat-square)](https://github.com/billyplus/agyhub/releases)
[![Build and Release](https://img.shields.io/github/actions/workflow/status/billyplus/agyhub/release.yml?style=flat-square)](https://github.com/billyplus/agyhub/actions/workflows/release.yml)
[![Go Version](https://img.shields.io/github/go-mod/go-version/billyplus/agyhub?style=flat-square)](./go.mod)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg?style=flat-square)](./LICENSE)
![Platforms](https://img.shields.io/badge/platform-Windows%20%7C%20Linux%20%7C%20macOS-lightgrey?style=flat-square)

<br />
<br />

<img src="./docs/assets/demo.gif" alt="AgyHub Web 控制台演示" width="900" />

</div>

---

## 为什么做 AgyHub？

当你同时在主力工作站、家里 NAS / 测试机、云服务器以及笔记本上跑 `agy --hub` 时，往往会遇到端口记不住、Token 到处散落、SSH 端口转发繁琐、NAT 后的机器无法直接访问等问题。

**AgyHub** 用一套纯 Go 单核架构 + 原生桌面端解决这些问题：

- **所有节点一屏总览**：集中查看多台机器的在线状态，远程启停 / 重启 `agy --hub`，查看实时日志，一键直达目标节点 Web 界面。
- **被控节点零入站端口**：节点通过 WebSocket 出站连接主控端，并复用 `hashicorp/yamux` 反向隧道（默认 `access_mode: tunnel`），机器在 NAT 或防火墙后也能直接穿透访问。
- **支持局域网 / Tailscale 直连**：可按节点切换为 `lan_proxy` 模式，在可信局域网或 Tailscale 组网下走低延迟本地反代直连。
- **单文件零 CGO 依赖**：通过 `//go:embed` 内嵌 React 前端，采用纯 Go SQLite（`modernc.org/sqlite`）持久化，交叉编译与部署零外部依赖。
- **原生桌面客户端**：基于 Wails v3 构建，支持 Windows / macOS / Linux 系统托盘、多窗口管理，并可在「本地内置 Server」与「远程 Server」间自由切换。

## 界面预览

| 多机节点总览（Windows / Linux / macOS） | 实时日志流（Token 自动脱敏） |
| --- | --- |
| ![控制台总览](./docs/assets/dashboard.png) | ![实时日志](./docs/assets/logs.png) |
| **单节点网络与隧道配置** | **操作审计日志（SQLite）** |
| ![节点配置](./docs/assets/node-settings.png) | ![操作审计日志](./docs/assets/audit.png) |

<div align="center">
  <p><strong>在 AgyHub Desktop 中一键打开远程节点（<code>agy --hub</code>）</strong></p>
  <img src="./docs/assets/node-hub-desktop.jpg" alt="在 AgyHub Desktop 原生窗口中打开远程节点" width="680" />
</div>

## 架构概览

```mermaid
flowchart LR
    U["浏览器 / 桌面客户端"] -->|"HTTPS / WSS（一次性 Ticket 鉴权）"| S["AgyHub Server（控制面板 + 隧道网关）"]
    S <-->|"yamux-over-WebSocket 反向隧道"| A1["Agent（位于 NAT / 防火墙后）"]
    A1 -->|"本地回环"| H1["agy --hub"]
    U -.->|"可选 lan_proxy（局域网 / Tailscale）"| A2["Agent（本地直连反代）"]
    A2 -->|"本地回环"| H2["agy --hub"]
```

## 核心特性

- **单核多形态**：同一套纯 Go 后端内核与 React Web 前端，覆盖多种部署形态：
  - `agyhub server`：纯 Go 单文件服务端（内嵌 Web UI），适合部署在 NAS、云服务器或 Docker 主机。
  - `agyhub agent`：轻量级节点守护程序，托管本机 `agy --hub` 进程（启停、异常自动重启、Token 解析、实时日志流）。
  - `agyhub all`（或 `server --with-agent`）：一体机模式，在单进程内同时启动 Server 与本地 Agent。
  - **AgyHub Desktop**（Wails v3）：原生桌面端，支持系统托盘、多窗口及本地/远程模式切换。
- **双模式网络访问**：
  - **Server 反向隧道（`tunnel`，默认）**：基于 `hashicorp/yamux` 的多路复用反向隧道，被控机无需开放入站端口，由 Server 为每个节点分配独立网关端口转发。
  - **LAN 直连反代（`lan_proxy`）**：Agent 内置支持 WebSocket 的反向代理，适合局域网或 Tailscale 设备低延迟直连。
- **默认强安全（Secure-by-Default）**：
  - 默认仅监听回环地址 `127.0.0.1`；未显式配置密码或 Token 时启动自动生成强随机密钥；内置登录失败限速保护；反代访问强制经过一次性 Ticket 换取短期 `HttpOnly` Session Cookie 后才放行流量。
- **内置 Hub 扩展插件系统**：
  - 由 Server 统一管理（SQLite 持久化）并实时同步至所有 Agent，通过 `/_agyhub/ext/` 无侵入注入被代理的 `agy --hub` 页面，可在 Web 控制台「扩展设置」弹窗中一键配置：
  - **`theme`（主题外观）**：内置 7 款预设（含 **Liquid Glass 液态玻璃**、`midnight`、`catppuccin-mocha`、`nord`、`tokyo-night`、`soft-light` 与原生默认），支持零闪烁（Zero-FOUC）首屏应用及 `85%`–`125%` 字体缩放。
  - **`token-hud`（用量监控）**：读取当前会话状态实时展示上下文与 Token 用量、可配置阈值预警，并支持**每周剩余配额（Weekly Quota）**与重置倒计时展示。
  - **`node-badge`（节点标识）**：展示当前节点名称胶囊、顶部主题色条，并支持自动为浏览器标签页标题添加节点前缀，多窗口切换不混淆。
  - **共享 `docked-top` 顶部停靠栏（默认）**：`token-hud` 与 `node-badge` 默认协同停靠在统一的顶部栏中避免遮挡页面，也可按需切换为悬浮角落布局。

## 安装方式

### 方式一：一键安装与自动更新（Linux / macOS，推荐）

脚本会自动识别系统与 CPU 架构、检查本机已安装版本、从 GitHub Releases 下载并校验 SHA256 后原地替换二进制文件：

```bash
curl -fsSL https://raw.githubusercontent.com/billyplus/agyhub/main/scripts/install.sh | sh
```

常用参数（通过 `sh -s --` 传入）：

```bash
# 安装指定版本
curl -fsSL https://raw.githubusercontent.com/billyplus/agyhub/main/scripts/install.sh | sh -s -- --version v0.1.0

# 安装到指定目录
curl -fsSL https://raw.githubusercontent.com/billyplus/agyhub/main/scripts/install.sh | sh -s -- --install-dir ~/.local/bin

# 允许安装预发布版 / 强制重装
curl -fsSL https://raw.githubusercontent.com/billyplus/agyhub/main/scripts/install.sh | sh -s -- --prerelease --force

# 安装每日滚动测试版 (Nightly)
curl -fsSL https://raw.githubusercontent.com/billyplus/agyhub/main/scripts/install.sh | sh -s -- --nightly --force
```

> [!NOTE]
> 若 `agyhub` 通过 `systemd`（系统服务或 `--user` 服务）运行，更新后脚本会自动重启服务（会同步重启托管的 `agy --hub` 进程，可加 `--no-restart` 跳过）。建议在没有 `agy` 任务运行时执行升级。

### 方式二：下载预编译二进制 / 桌面端安装包

前往 [GitHub Releases](https://github.com/billyplus/agyhub/releases) 下载对应平台产物：

| 组件 | Windows (`amd64` / `arm64`) | macOS (`arm64` / `amd64`) | Linux (`amd64` / `arm64`) |
| --- | --- | --- | --- |
| **CLI（`server` / `agent` / `all`）** | `agyhub-<ver>-windows-*.zip` | `agyhub-<ver>-darwin-*.tar.gz` | `agyhub-<ver>-linux-*.tar.gz` |
| **桌面客户端（Wails v3）** | `AgyHub-desktop-<ver>-windows-*.zip` | `AgyHub-<ver>-darwin-*.dmg` | `AgyHub-desktop-<ver>-linux-*.tar.gz` |

> 基于 `main` 分支的每日测试版会同步滚动发布至 [`releases/tag/nightly`](https://github.com/billyplus/agyhub/releases/tag/nightly)。

### 方式三：Docker / Docker Compose 部署服务端

GitHub Container Registry 提供预构建的多架构（`linux/amd64`、`linux/arm64`）镜像：

```bash
# 最新正式版
docker pull ghcr.io/billyplus/agyhub:latest

# 每日滚动测试版 (Nightly)
docker pull ghcr.io/billyplus/agyhub:nightly
```

也可以使用仓库根目录的 [Dockerfile](./Dockerfile) 与 [docker-compose.yml](./docker-compose.yml) 在 VPS / NAS 上自行构建并拉起 `agyhub server`：

```bash
git clone https://github.com/billyplus/agyhub.git
cd agyhub

# 建议先设置持久化强密钥
export AGYHUB_AGENT_TOKEN="$(openssl rand -hex 24)"
export AGYHUB_SERVER_PASSWORD="your-strong-ui-password"
# 默认仅绑定宿主机 127.0.0.1（防 Docker 绕过防火墙暴露明文端口）；可信内网/Tailscale 可按需指定网卡 IP：
# export AGYHUB_BIND_IP="100.x.y.z"

docker compose up -d
```

启动后在本机访问 `http://127.0.0.1:18300`（公网环境请前置 Nginx / Caddy / Tailscale Serve 终止 HTTPS）。
如果未设置 `AGYHUB_AGENT_TOKEN` 或 `AGYHUB_SERVER_PASSWORD`，可通过 `docker compose logs agyhub` 查看启动时自动生成的随机密钥。

### 方式四：从源码构建

需要 **Go 1.27+**（见 [go.mod](./go.mod)）和 **Node.js 18+**（`npm`）。

```bash
# 构建前端并编译单文件服务端/CLI (bin/agyhub)
make build

# 全平台交叉编译 (Windows / Linux / macOS)
make build-all

# 运行单元测试
make test
```

`scripts/` 目录下还提供了各平台打包脚本：

- `scripts/build.ps1`：Windows 下构建前端与 `agyhub` CLI/Server
- `scripts/build-desktop.ps1`：构建 Windows 桌面端 `AgyHub.exe`
- `scripts/build-desktop-mac.sh`：构建 macOS 桌面端 `AgyHub.app` 与 `.dmg`

## 快速开始

### 1. 启动主控端（Server）

使用命令行参数直接启动：

```bash
agyhub server \
  --listen :18300 \
  --agent-token "your-secret-token" \
  --password "your-web-ui-password"
```

或使用 YAML 配置文件启动（参考 [agyhub.example.yaml](./agyhub.example.yaml)）：

```bash
cp agyhub.example.yaml agyhub.yaml
chmod 600 agyhub.yaml
agyhub server --config agyhub.yaml
```

启动后访问 `http://<server-ip>:18300` 即可打开 Web 控制台。

### 2. 在各机器上连接节点（Agent）

在运行 `agy` 的 Windows / Linux / macOS 机器上执行（默认启用出站反向隧道，无需节点开放入站端口）：

```bash
agyhub agent \
  --server "ws://your-server:18300/ws/agent" \
  --token "your-secret-token" \
  --name "my-workstation" \
  --access-mode tunnel \
  --auto-start
```

如果所有节点都在同一局域网或 Tailscale 网络内且希望低延迟直连，可改用 `--access-mode lan_proxy`（按需配合 `--proxy-bind` / `--proxy-host`）。

### 3. 一体机模式（All-in-One）

在一台机器上同时启动 Server 和本地 Agent：

```bash
agyhub all --listen :18300 --agent-token "your-secret-token"
```

## 安全机制与公网部署指南

> [!IMPORTANT]
> **默认安全加固与公网部署要求**
>
> AgyHub 采用 **Secure-by-Default（默认强安全）** 配置，防止直接复制默认配置造成安全暴露：
> - **默认仅绑定回环地址（`127.0.0.1`）**：`server.listen`（`127.0.0.1:18300`）与 `agent.proxy_bind`（`127.0.0.1`）默认仅监听本机回环；`server.tunnel_bind` 默认自动跟随 `server.listen`（`listen` 为回环地址时绑定 `127.0.0.1`，显式配置非回环 `listen` 如 `--listen :18300` 时自动绑定 `0.0.0.0` 或对应网卡 IP，也可通过 `--tunnel-bind 127.0.0.1` 强制锁定回环）。
> - **默认启用出站反向隧道（`access_mode: tunnel`）**：被控节点默认无需开放任何入站端口。
> - **默认强制控制台密码与随机 Token**：未配置 `--password` 或 `--agent-token` 时会在启动时自动生成强随机密钥（并拒绝 `change-me-*` 等常见弱占位符）；登录接口内置单 IP 失败限速保护。
> - **反代强制一次性 Ticket 预校验**：无论是 `tunnel` 还是 `lan_proxy`，所有反代请求必须先经过一次性的 `/_agyhub/auth?ticket=...` 校验换取短期 `HttpOnly` Session Cookie 后才会转发 HTTP/WebSocket 流量；不支持未校验的脚本直连或浏览器直开反代端口。
>
> **公网安全使用要求：**
> 1. 必须由 Nginx / Caddy / Tailscale Serve 在 `127.0.0.1:18300` 与 `127.0.0.1:<tunnel_port>` 前终止 **HTTPS / WSS**，严禁直接将明文 HTTP/WS 端口暴露到公网。
> 2. Agent 连接公网 Server 必须使用 `wss://`，并通过 `AGYHUB_TOKEN` 环境变量或 `0600` 权限 YAML 文件传入密钥。
> 3. Server 在检测到 `HTTPS`（`X-Forwarded-Proto: https` 或 `--tunnel-scheme https`）时会自动签发 `https://` 节点访问链接并启用 `Secure` Cookie。

## 目录结构

```text
.
├── cmd/
│   ├── agyhub/           # CLI / Server / Agent 主入口
│   └── agyhub-desktop/   # Wails v3 桌面应用入口
├── internal/
│   ├── agent/            # Agent 客户端、agy 进程托管 (supervisor) 与本地反代
│   ├── config/           # YAML 配置、环境变量与版本定义
│   ├── desktop/          # 桌面端托盘、多窗口与模式管理
│   ├── extensions/       # 内置 Hub 扩展插件资源与运行时 SDK
│   ├── protocol/         # Server <-> Agent 通信协议定义
│   ├── server/           # Web API、WebSocket Hub、鉴权、SQLite 存储与隧道网关
│   └── tunnel/           # yamux over WebSocket 隧道封装
├── web/                  # React + TypeScript + Tailwind CSS 前端（内嵌至二进制）
├── docs/                 # 架构设计文档
├── scripts/              # 一键安装脚本与跨平台构建脚本
├── Dockerfile            # 服务端多阶段容器构建文件
├── docker-compose.yml    # VPS / NAS 开箱即用编排文件
└── agyhub.example.yaml   # 示例配置文件
```

## 更多文档

- 架构与网络拓扑设计：[docs/DESIGN.md](./docs/DESIGN.md)
- 完整配置项示例：[agyhub.example.yaml](./agyhub.example.yaml)

## License

本项目基于 [MIT License](./LICENSE) 开源。
