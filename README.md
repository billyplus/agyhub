<div align="center">

# AgyHub

**A unified control plane and NAT-friendly reverse tunnel for managing multiple Antigravity CLI (`agy --hub`) instances across Windows, Linux, and macOS.**

English | [简体中文](./README_CN.md)

[![Release](https://img.shields.io/github/v/release/billyplus/agyhub?include_prereleases&style=flat-square)](https://github.com/billyplus/agyhub/releases)
[![Build and Release](https://img.shields.io/github/actions/workflow/status/billyplus/agyhub/release.yml?style=flat-square)](https://github.com/billyplus/agyhub/actions/workflows/release.yml)
[![Go Version](https://img.shields.io/github/go-mod/go-version/billyplus/agyhub?style=flat-square)](./go.mod)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg?style=flat-square)](./LICENSE)
![Platforms](https://img.shields.io/badge/platform-Windows%20%7C%20Linux%20%7C%20macOS-lightgrey?style=flat-square)

<br />
<br />

<img src="./docs/assets/demo.gif" alt="AgyHub Web Console Demo" width="900" />

</div>

---

## Why AgyHub?

Running `agy --hub` across a workstation, a home server/NAS, and a laptop quickly gets messy: different ports, forgotten tokens, SSH port-forwarding gymnastics, and machines stuck behind NAT.

**AgyHub** solves this with a single pure-Go binary (and an optional native Desktop app):

- **One dashboard for every machine**: Monitor online status, start/stop/restart `agy --hub`, stream live logs, and open any node's Web UI with one click.
- **Zero inbound ports needed on nodes**: Managed agents connect outbound to the server over WebSocket + multiplexed `yamux` reverse tunnels (`access_mode: tunnel`), working cleanly behind NAT and firewalls.
- **Direct LAN / Tailscale mode too**: Switch per node to `lan_proxy` for low-latency direct WebSocket reverse proxying inside trusted LANs or Tailscale networks.
- **Single binary, zero CGO**: React Web UI embedded via `//go:embed` and pure-Go SQLite (`modernc.org/sqlite`) — deployable anywhere with zero runtime dependencies.
- **Native Desktop App**: Built with Wails v3 for Windows, macOS, and Linux with system tray, multi-window management, and seamless switching between a local embedded server and a remote server.

## Screenshots

| Multi-Host Dashboard | Live Logs (Auto-Masked Tokens) |
| --- | --- |
| ![Dashboard](./docs/assets/dashboard.png) | ![Live Logs](./docs/assets/logs.png) |
| **Per-Node Tunnel & Proxy Settings** | **SQLite Audit Log** |
| ![Node Settings](./docs/assets/node-settings.png) | ![Audit Log](./docs/assets/audit.png) |

<div align="center">
  <p><strong>Opening a Remote Node (<code>agy --hub</code>) inside AgyHub Desktop</strong></p>
  <img src="./docs/assets/node-hub-desktop.jpg" alt="Remote agy --hub opened in AgyHub Desktop window" width="680" />
</div>

## Architecture

```mermaid
flowchart LR
    U["Browser / Desktop App"] -->|"HTTPS / WSS (One-Time Ticket Auth)"| S["AgyHub Server (Control Plane + Tunnel Gateway)"]
    S <-->|"yamux-over-WebSocket Reverse Tunnel"| A1["Agent (Behind NAT / Firewall)"]
    A1 -->|"Local Loopback"| H1["agy --hub"]
    U -.->|"Optional lan_proxy (LAN / Tailscale)"| A2["Agent (Direct Proxy)"]
    A2 -->|"Local Loopback"| H2["agy --hub"]
```

## Key Features

- **Single Core, Multiple Form Factors**:
  - `agyhub server`: Single-binary control plane with embedded React Web UI (`//go:embed`), ideal for NAS, cloud VMs, or Docker hosts.
  - `agyhub agent`: Lightweight node daemon that supervises local `agy --hub` processes (start/stop/restart, auto-restart, token parsing, and live log streaming).
  - `agyhub all` (or `server --with-agent`): All-in-one mode running both Server and a local Agent in one process.
  - **AgyHub Desktop** (Wails v3): Native desktop client with system tray integration, multi-window support, and switching between a built-in local Server and a remote Server.
- **Dual-Mode Network Access**:
  - **Server Reverse Tunnel (`tunnel`, default)**: Multiplexed reverse tunnel via `hashicorp/yamux`. Nodes behind NAT require zero open inbound ports; the Server allocates dedicated gateway ports per node.
  - **LAN Reverse Proxy (`lan_proxy`)**: Built-in WebSocket-capable reverse proxy on each Agent for direct low-latency access over LAN or Tailscale.
- **Secure by Default**:
  - Loopback-only default bindings (`127.0.0.1`), auto-generated strong random credentials when omitted, login failure rate limiting, and mandatory single-use ticket exchange (`/_agyhub/auth?ticket=...`) before forwarding proxy traffic.
- **Built-in Hub Extensions**:
  - Server-managed plugin configuration persisted in SQLite and synced to all Agents (`Extensions` modal in the Web Console), injected cleanly into proxied `agy --hub` pages via `/_agyhub/ext/`.
  - **`theme`**: 7 built-in presets (including **Liquid Glass**, `midnight`, `catppuccin-mocha`, `nord`, `tokyo-night`, `soft-light`, and `default`) with zero-FOUC bootstrap and configurable font scaling (`85%`–`125%`).
  - **`token-hud`**: Live context & token usage HUD from active conversation state, configurable warning threshold, and **weekly remaining quota** with reset countdown.
  - **`node-badge`**: Per-node identification pill, top accent bar, and optional browser tab title prefix to distinguish multiple Hub windows.
  - **Shared `docked-top` Bar (Default)**: `token-hud` and `node-badge` dock into a coordinated top bar by default, with optional floating corner positions.

## Installation

### Option 1: One-Line Install & Update (Linux / macOS, Recommended)

Automatically detects your OS/architecture, checks the installed version, downloads & verifies the latest release from GitHub, and updates `agyhub` in place:

```bash
curl -fsSL https://raw.githubusercontent.com/billyplus/agyhub/main/scripts/install.sh | sh
```

Common options (passed via `sh -s --`):

```bash
# Install a specific version
curl -fsSL https://raw.githubusercontent.com/billyplus/agyhub/main/scripts/install.sh | sh -s -- --version v0.1.0

# Install to a custom directory
curl -fsSL https://raw.githubusercontent.com/billyplus/agyhub/main/scripts/install.sh | sh -s -- --install-dir ~/.local/bin

# Include pre-releases / force reinstall
curl -fsSL https://raw.githubusercontent.com/billyplus/agyhub/main/scripts/install.sh | sh -s -- --prerelease --force

# Install the rolling nightly test build
curl -fsSL https://raw.githubusercontent.com/billyplus/agyhub/main/scripts/install.sh | sh -s -- --nightly --force
```

> [!NOTE]
> If `agyhub` is running as a `systemd` service (`agyhub.service`), the script restarts it automatically after upgrading (which also restarts its managed `agy --hub` process; pass `--no-restart` to skip). Plan upgrades when no `agy` tasks are active.

### Option 2: Prebuilt Binaries & Desktop Installers

Download the archive or installer for your platform from [GitHub Releases](https://github.com/billyplus/agyhub/releases):

| Component | Windows (`amd64` / `arm64`) | macOS (`arm64` / `amd64`) | Linux (`amd64` / `arm64`) |
| --- | --- | --- | --- |
| **CLI (`server` / `agent` / `all`)** | `agyhub-<ver>-windows-*.zip` | `agyhub-<ver>-darwin-*.tar.gz` | `agyhub-<ver>-linux-*.tar.gz` |
| **Desktop App (Wails v3)** | `AgyHub-desktop-<ver>-windows-*.zip` | `AgyHub-<ver>-darwin-*.dmg` | `AgyHub-desktop-<ver>-linux-*.tar.gz` |

> Daily test builds from `main` are also published as a rolling pre-release at [`releases/tag/nightly`](https://github.com/billyplus/agyhub/releases/tag/nightly).

### Option 3: Docker / Docker Compose (Control Plane)

Pre-built multi-arch (`linux/amd64`, `linux/arm64`) images are published to GitHub Container Registry:

```bash
# Latest stable release
docker pull ghcr.io/billyplus/agyhub:latest

# Daily rolling nightly test build
docker pull ghcr.io/billyplus/agyhub:nightly
```

Or build and deploy `agyhub server` on a VPS, NAS, or homelab host using [Dockerfile](./Dockerfile) and [docker-compose.yml](./docker-compose.yml):

```bash
git clone https://github.com/billyplus/agyhub.git
cd agyhub

# Recommended: set strong credentials before starting
export AGYHUB_AGENT_TOKEN="$(openssl rand -hex 24)"
export AGYHUB_SERVER_PASSWORD="your-strong-ui-password"
# Ports bind to 127.0.0.1 on the host by default; set AGYHUB_BIND_IP to a Tailscale/LAN IP if needed:
# export AGYHUB_BIND_IP="100.x.y.z"

docker compose up -d
```

Open `http://127.0.0.1:18300` locally (or place Nginx / Caddy / Tailscale Serve in front for remote HTTPS access).
If `AGYHUB_AGENT_TOKEN` or `AGYHUB_SERVER_PASSWORD` is left empty, check `docker compose logs agyhub` for the auto-generated credentials.

### Option 4: Build from Source

Requires **Go 1.27+** (see [go.mod](./go.mod)) and **Node.js 18+** (`npm`).

```bash
# Build embedded Web UI and CLI/Server binary (bin/agyhub)
make build

# Cross-compile CLI binaries for Windows / Linux / macOS
make build-all

# Run unit tests
make test
```

Desktop & platform build scripts in `scripts/`:

- `scripts/build.ps1`: Build Web UI and `agyhub` CLI/Server on Windows
- `scripts/build-desktop.ps1`: Build Windows Desktop app (`AgyHub.exe`)
- `scripts/build-desktop-mac.sh`: Build macOS Desktop app (`AgyHub.app` + `.dmg`)

## Quick Start

### 1. Start the Control Plane (Server)

Using CLI flags:

```bash
agyhub server \
  --listen :18300 \
  --agent-token "your-secret-token" \
  --password "your-web-ui-password"
```

Or using a YAML configuration file (see [agyhub.example.yaml](./agyhub.example.yaml)):

```bash
cp agyhub.example.yaml agyhub.yaml
chmod 600 agyhub.yaml
agyhub server --config agyhub.yaml
```

Open `http://<server-ip>:18300` in your browser to access the Web Console.

### 2. Connect Nodes (Agent)

On each Windows / Linux / macOS machine running `agy`, connect via outbound reverse tunnel (no inbound node ports required):

```bash
agyhub agent \
  --server "ws://your-server:18300/ws/agent" \
  --token "your-secret-token" \
  --name "my-workstation" \
  --access-mode tunnel \
  --auto-start
```

If all nodes are on a trusted LAN or Tailscale mesh and you prefer direct low-latency proxying, use `--access-mode lan_proxy` (with `--proxy-bind` / `--proxy-host` as needed).

### 3. All-in-One Mode

Run both the Server and a local Agent in a single process:

```bash
agyhub all --listen :18300 --agent-token "your-secret-token"
```

## Security & Public Internet Deployment

> [!IMPORTANT]
> **Secure-by-Default Configuration**
>
> AgyHub ships with **secure-by-default** settings so copying or running the default configuration never exposes unauthenticated plaintext services:
> - **Loopback-only bindings by default**: `server.listen` (`127.0.0.1:18300`) and `agent.proxy_bind` (`127.0.0.1`) bind to loopback by default. `server.tunnel_bind` defaults to auto (`127.0.0.1` when `server.listen` is loopback, or follows a non-loopback `server.listen` such as `0.0.0.0` for `--listen :18300` unless explicitly pinned via `--tunnel-bind`).
> - **Outbound reverse tunnel by default (`access_mode: tunnel`)**: Managed nodes require zero inbound ports by default.
> - **Always-on authentication**: Omitting `--password` or `--agent-token` auto-generates strong random credentials at startup (known placeholder strings are rejected), and `/api/auth/login` enforces per-IP failure rate limiting.
> - **Mandatory one-time ticket verification on reverse proxy**: Both `tunnel` and `lan_proxy` require exchanging a single-use ticket (`/_agyhub/auth?ticket=...`) for a short-lived `HttpOnly` session cookie before forwarding any HTTP/WebSocket traffic. Direct unauthenticated proxy/script access is disabled.
>
> **Public Internet Requirements:**
> 1. Always terminate **HTTPS / WSS** via Nginx, Caddy, or Tailscale Serve in front of `127.0.0.1:18300` and `127.0.0.1:<tunnel_port>`. Never expose plaintext HTTP/WS ports directly to the public Internet.
> 2. Connect remote agents over `wss://` and pass secrets via `AGYHUB_TOKEN` or a `0600`-permission YAML file.
> 3. When accessed over HTTPS (`X-Forwarded-Proto: https` or `--tunnel-scheme https`), `open-url` automatically issues `https://` URLs and `Secure` cookies.

## Project Structure

```text
.
├── cmd/
│   ├── agyhub/           # CLI / Server / Agent entrypoint
│   └── agyhub-desktop/   # Wails v3 Desktop application entrypoint
├── internal/
│   ├── agent/            # Agent client, agy process supervisor, and local proxy
│   ├── config/           # YAML configuration, env vars, and version info
│   ├── desktop/          # Desktop tray, multi-window, and mode management
│   ├── extensions/       # Built-in Hub extension assets & runtime SDK
│   ├── protocol/         # Server <-> Agent protocol definitions
│   ├── server/           # Web API, WebSocket hub, auth, SQLite store, and tunnel gateway
│   └── tunnel/           # yamux-over-WebSocket tunnel wrapper
├── web/                  # React + TypeScript + Tailwind CSS frontend (embedded in binary)
├── docs/                 # Architecture and design documentation
├── scripts/              # Install script and cross-platform build scripts
├── Dockerfile            # Multi-stage container build for agyhub server
├── docker-compose.yml    # Ready-to-run Compose stack for VPS / NAS
└── agyhub.example.yaml   # Example configuration file
```

## Documentation

- Architecture & Network Topology: [docs/DESIGN.md](./docs/DESIGN.md)
- Configuration Reference: [agyhub.example.yaml](./agyhub.example.yaml)

## License

This project is licensed under the [MIT License](./LICENSE).
