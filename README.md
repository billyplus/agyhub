# AgyHub

English | [简体中文](./README_CN.md)

**AgyHub** is a multi-host management and aggregation platform for **Antigravity CLI (`agy --hub`)**. It provides a unified control plane to manage `agy` nodes across Windows, Linux, and macOS—covering process lifecycle supervision, live log streaming, status aggregation, and one-click access via LAN reverse proxy or reverse tunnels.

> [!IMPORTANT]
> **Secure-by-Default & Public Internet Deployment Guide**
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

## Key Features

- **Single Core, Multiple Form Factors**: Built from one pure-Go backend core and one React Web UI:
  - `agyhub server`: Single-binary Go server with embedded Web UI (`//go:embed`), ideal for NAS, cloud VMs, or always-on hosts.
  - `agyhub agent`: Zero-CGO node daemon that supervises local `agy --hub` processes (start/stop, auto-restart, token parsing, and log streaming).
  - `agyhub all` (or `server --with-agent`): All-in-one mode running both Server and local Agent in a single process.
  - **AgyHub Desktop** (Wails v3): Native Windows / macOS desktop app with system tray integration, multi-window support, and switching between a built-in local Server and a remote Server.
- **Dual-Mode Network Access**:
  - **LAN Reverse Proxy (`lan_proxy`)**: Built-in WebSocket-capable reverse proxy on each Agent for low-latency direct access over LAN or Tailscale using per-node origins.
  - **Server Reverse Tunnel (`tunnel`)**: Multiplexed reverse tunnel powered by `hashicorp/yamux`. Nodes behind NAT need no inbound ports—the Server allocates dedicated gateway ports per node.
- **Zero-CGO Persistence**: Uses pure-Go SQLite (`modernc.org/sqlite`) for node and audit state, keeping cross-compilation 100% CGO-free.

## Quick Start

### 1. Start the Control Plane (Server)

Using CLI flags:

```bash
agyhub server \
  --listen :18300 \
  --agent-token "your-secret-token" \
  --password "your-web-ui-password"
```

Or using a configuration file (see [agyhub.example.yaml](./agyhub.example.yaml)):

```bash
cp agyhub.example.yaml agyhub.yaml
agyhub server --config agyhub.yaml
```

Open `http://<server-ip>:18300` in your browser to access the Web Console.

### 2. Connect Nodes (Agent)

On each Windows / Linux / macOS machine running `agy`:

```bash
agyhub agent \
  --server "ws://192.168.1.10:18300/ws/agent" \
  --token "your-secret-token" \
  --name "my-workstation" \
  --auto-start
```

If the node is behind NAT and cannot be reached directly via LAN or Tailscale, enable reverse tunnel mode:

```bash
agyhub agent \
  --server "ws://your-server:18300/ws/agent" \
  --token "your-secret-token" \
  --access-mode tunnel \
  --auto-start
```

### 3. All-in-One Mode

Run both the Server and a local Agent in a single process:

```bash
agyhub all --listen :18300 --agent-token "your-secret-token"
```

## Building from Source

### Prerequisites

- Go 1.24+ (see [go.mod](./go.mod))
- Node.js 18+ and npm

### Build Commands

```bash
# Build frontend and headless binary (bin/agyhub)
make build

# Cross-compile for Windows / Linux / macOS
make build-all

# Build Desktop App (Wails v3)
make build-desktop
```

On Windows PowerShell, you can also use the scripts in `scripts/`:

- `scripts/build.ps1`: Build frontend and `agyhub` CLI/Server
- `scripts/build-desktop.ps1`: Build Windows desktop app (`AgyHub.exe`)
- `scripts/build-desktop-mac.sh`: Build macOS desktop app (`AgyHub.app`)

### Run Tests

```bash
make test
```

## Project Structure

```text
.
├── cmd/
│   ├── agyhub/           # CLI / Server / Agent entrypoint
│   └── agyhub-desktop/   # Wails v3 Desktop application entrypoint
├── internal/
│   ├── agent/            # Agent client, agy process supervisor, and local proxy
│   ├── config/           # YAML configuration and version info
│   ├── desktop/          # Desktop tray, multi-window, and mode management
│   ├── protocol/         # Server <-> Agent protocol definitions
│   ├── server/           # Web API, WebSocket hub, auth, SQLite store, and tunnel gateway
│   └── tunnel/           # yamux-over-WebSocket tunnel wrapper
├── web/                  # React + TypeScript + Tailwind CSS frontend (embedded in binary)
├── docs/                 # Architecture and design documentation
├── scripts/              # Cross-platform build scripts
└── agyhub.example.yaml   # Example configuration file
```

## Documentation

- Architecture & Network Topology: [docs/DESIGN.md](./docs/DESIGN.md)

## License

This project is licensed under the [MIT License](./LICENSE).
