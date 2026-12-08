# AgyHub

[English](./README.md) | 简体中文

**AgyHub** 是一个面向 **Antigravity CLI (`agy --hub`)** 的多机管理与聚合平台。通过一个中心控制台，统一托管分布在 Windows / Linux / macOS 上的多个 `agy` 节点，提供进程生命周期管理、实时日志、状态聚合以及一键直连/反向隧道访问。

> [!IMPORTANT]
> **默认安全加固与公网部署指南**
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

## 核心特性

- **单核多形态**：同一套纯 Go 后端内核与 React Web 前端，支持三种运行形态：
  - `agyhub server`：纯 Go 单文件服务端（通过 `//go:embed` 内嵌 Web UI），适合部署在 NAS、云服务器或常驻主机。
  - `agyhub agent`：零 CGO 节点守护程序，托管本机 `agy --hub` 进程（启停、自动重启、Token 解析、日志流上报）。
  - `agyhub all`（或 `server --with-agent`）：一体机模式，在单进程内同时启动 Server 与本地 Agent。
  - **AgyHub Desktop**（Wails v3）：Windows / macOS 原生桌面客户端，支持系统托盘、多窗口管理，以及在「本地内置 Server」和「连接远程 Server」之间自由切换。
- **双模式网络访问**：
  - **LAN 直连反代（`lan_proxy`）**：Agent 内置支持 WebSocket 的反向代理，局域网或 Tailscale 设备低延迟直连节点独立 Origin。
  - **Server 反向隧道（`tunnel`）**：基于 `hashicorp/yamux` 的多路复用反向隧道，被控机无需开放入站端口，由 Server 为每个节点分配独立网关端口透明转发。
- **零外部依赖持久化**：基于纯 Go SQLite（`modernc.org/sqlite`）持久化节点与审计数据，交叉编译无需 CGO。

## 快速开始

### 1. 启动主控端（Server）

使用命令行参数直接启动：

```bash
agyhub server \
  --listen :18300 \
  --agent-token "your-secret-token" \
  --password "your-web-ui-password"
```

或者使用配置文件启动（参考 [agyhub.example.yaml](./agyhub.example.yaml)）：

```bash
cp agyhub.example.yaml agyhub.yaml
agyhub server --config agyhub.yaml
```

启动后访问 `http://<server-ip>:18300` 即可打开 Web 控制台。

### 2. 在各机器上启动节点（Agent）

在运行 `agy` 的 Windows / Linux / macOS 机器上执行：

```bash
agyhub agent \
  --server "ws://192.168.1.10:18300/ws/agent" \
  --token "your-secret-token" \
  --name "my-workstation" \
  --auto-start
```

如果节点位于 NAT 后方且无法通过局域网 / Tailscale 直连，可启用反向隧道模式：

```bash
agyhub agent \
  --server "ws://your-server:18300/ws/agent" \
  --token "your-secret-token" \
  --access-mode tunnel \
  --auto-start
```

### 3. 一体机模式（All-in-One）

在一台机器上同时启动 Server 和本地 Agent：

```bash
agyhub all --listen :18300 --agent-token "your-secret-token"
```

## 从源码构建

### 环境要求

- Go 1.24+（见 [go.mod](./go.mod)）
- Node.js 18+ 与 npm

### 构建步骤

```bash
# 构建前端与无头二进制 (bin/agyhub)
make build

# 全平台交叉编译 (Windows / Linux / macOS)
make build-all

# 构建桌面客户端 (Wails v3)
make build-desktop
```

在 Windows PowerShell 下也可以使用 `scripts/` 目录中的构建脚本：

- `scripts/build.ps1`：构建前端与 `agyhub` CLI/Server
- `scripts/build-desktop.ps1`：构建 Windows 桌面端 `AgyHub.exe`
- `scripts/build-desktop-mac.sh`：构建 macOS 桌面端 `AgyHub.app`

### 运行测试

```bash
make test
```

## 目录结构

```text
.
├── cmd/
│   ├── agyhub/           # CLI / Server / Agent 主入口
│   └── agyhub-desktop/   # Wails v3 桌面应用入口
├── internal/
│   ├── agent/            # Agent 客户端、agy 进程托管 (supervisor) 与本地反代
│   ├── config/           # YAML 配置与版本定义
│   ├── desktop/          # 桌面端托盘、多窗口与模式管理
│   ├── protocol/         # Server <-> Agent 通信协议定义
│   ├── server/           # Web API、WebSocket Hub、鉴权、SQLite 存储与隧道网关
│   └── tunnel/           # yamux over WebSocket 隧道封装
├── web/                  # React + TypeScript + Tailwind CSS 前端（内嵌至二进制）
├── docs/                 # 架构设计文档
├── scripts/              # 跨平台构建脚本
└── agyhub.example.yaml   # 示例配置文件
```

## 更多文档

- 架构与网络拓扑设计：[docs/DESIGN.md](./docs/DESIGN.md)

## License

本项目基于 [MIT License](./LICENSE) 开源。
