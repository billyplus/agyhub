export type HubStatus =
  | 'stopped'
  | 'starting'
  | 'running'
  | 'stopping'
  | 'updating'
  | 'error'

export type AccessMode = 'lan_proxy' | 'tunnel'

export interface NodeInfo {
  id: string
  name: string
  hostname: string
  os: string
  arch: string
  agentVersion: string
  online: boolean
  lastSeen: string
  status: HubStatus
  serverVersion?: string
  cliVersion?: string
  hubPort: number
  proxyPort: number
  proxyHost?: string
  tunnelPort?: number
  tunnelConnected: boolean
  workDir?: string
  autoStart: boolean
  autoRestart: boolean
  startedAt?: string
  lastError?: string
  hasHubToken: boolean
  accessMode: AccessMode
}

export interface NodeConfigPatch {
  name?: string
  workDir?: string
  hubPort?: number
  proxyPort?: number
  proxyHost?: string
  autoStart?: boolean
  autoRestart?: boolean
  accessMode?: AccessMode
}

export interface AuditLogEntry {
  id: number
  timestamp: string
  actor: string
  action: string
  nodeId?: string
  nodeName?: string
  ok: boolean
  detail?: string
}

export interface LogEntry {
  seq: number
  timestamp: string
  stream: string
  line: string
}

export interface AuthState {
  authRequired: boolean
  authenticated: boolean
}

export interface ServerInfo {
  version: string
  agentToken?: string
  mode: string
  tunnelEnabled: boolean
}

export interface PluginConfig {
  enabled: boolean
  source?: 'builtin' | 'custom'
  scope?: 'global' | 'nodes'
  nodeIds?: string[]
  options?: Record<string, unknown>
}

export interface ExtensionsConfig {
  enabled: boolean
  version?: string
  plugins: Record<string, PluginConfig>
}

export interface UIEvent {
  type: 'nodes_snapshot' | 'node_updated' | 'node_removed' | 'node_log' | 'extensions_updated'
  nodeId?: string
  node?: NodeInfo
  nodes?: NodeInfo[]
  log?: LogEntry
  extensions?: ExtensionsConfig
}

export type DesktopMode = 'local' | 'remote'

export interface HubWindowInfo {
  nodeId: string
  title: string
}

export interface DesktopState {
  isDesktop: boolean
  mode: DesktopMode
  remoteUrl: string
  remoteWithAgent: boolean
  hasRemoteAgentToken?: boolean
  remoteAgentStatus?: 'disabled' | 'waiting_auth' | 'connecting' | 'connected' | 'error' | ''
  remoteAgentError?: string
  localListen: string
  localActualPort?: string
  localAgentWsUrl?: string
  localWithAgent: boolean
  localDataDir: string
  localAgentToken?: string
  hasLocalPassword?: boolean
  openHubInApp: boolean
  minimizeToTray: boolean
  runtimeError?: string
  openWindows?: HubWindowInfo[]
}

export interface DesktopConfigPayload {
  mode: DesktopMode
  remoteUrl: string
  remoteWithAgent: boolean
  remoteAgentToken?: string
  clearRemoteAgentToken?: boolean
  localListen: string
  localWithAgent: boolean
  localDataDir: string
  localAgentToken?: string
  localPassword?: string
  clearLocalPassword?: boolean
  openHubInApp: boolean
  minimizeToTray: boolean
}
