import type {
  AccessMode,
  AuditLogEntry,
  AuthState,
  DesktopConfigPayload,
  DesktopState,
  ExtensionsConfig,
  LogEntry,
  NodeConfigPatch,
  NodeInfo,
  ServerInfo,
} from './types'

async function request<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, {
    credentials: 'same-origin',
    ...init,
    headers: {
      'Content-Type': 'application/json',
      ...(init?.headers ?? {}),
    },
  })
  const data = await res.json().catch(() => ({}))
  if (!res.ok) {
    throw new Error(data?.error || `HTTP ${res.status}`)
  }
  return data as T
}

export const api = {
  getAuthMe: () => request<AuthState>('/api/auth/me'),
  login: (password: string) =>
    request<{ ok: boolean }>('/api/auth/login', {
      method: 'POST',
      body: JSON.stringify({ password }),
    }),
  logout: () =>
    request<{ ok: boolean }>('/api/auth/logout', {
      method: 'POST',
    }),
  getInfo: () => request<ServerInfo>('/api/info'),
  listNodes: () => request<{ nodes: NodeInfo[] }>('/api/nodes'),
  nodeAction: (id: string, action: 'start' | 'stop' | 'restart' | 'update') =>
    request<{ ok: boolean; node?: NodeInfo }>(`/api/nodes/${encodeURIComponent(id)}/${action}`, {
      method: 'POST',
    }),
  batchAction: (action: 'start' | 'stop' | 'restart' | 'update', nodeIds?: string[]) =>
    request<{ results: Array<{ nodeId: string; ok: boolean; error?: string }> }>('/api/nodes/batch', {
      method: 'POST',
      body: JSON.stringify({ action, nodeIds }),
    }),
  getOpenUrl: (id: string, mode?: AccessMode) =>
    request<{ url: string }>(
      `/api/nodes/${encodeURIComponent(id)}/open-url${mode ? `?mode=${encodeURIComponent(mode)}` : ''}`,
      { method: 'POST' },
    ),
  getLogs: (id: string) =>
    request<{ logs: LogEntry[]; cached?: boolean }>(`/api/nodes/${encodeURIComponent(id)}/logs`),
  getAuditLogs: (limit = 100, nodeId?: string) => {
    const params = new URLSearchParams({ limit: String(limit) })
    if (nodeId) params.set('nodeId', nodeId)
    return request<{ logs: AuditLogEntry[] }>(`/api/audit?${params.toString()}`)
  },
  getExtensions: () => request<{ config: ExtensionsConfig }>('/api/extensions'),
  saveExtensions: (cfg: ExtensionsConfig) =>
    request<{ ok: boolean; config: ExtensionsConfig }>('/api/extensions', {
      method: 'PUT',
      body: JSON.stringify(cfg),
    }),
  updateConfig: (id: string, patch: NodeConfigPatch) =>
    request<{ ok: boolean; node?: NodeInfo }>(`/api/nodes/${encodeURIComponent(id)}/config`, {
      method: 'PATCH',
      body: JSON.stringify(patch),
    }),
  deleteNode: (id: string) =>
    request<{ ok: boolean }>(`/api/nodes/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  getDesktopState: async (): Promise<DesktopState | null> => {
    try {
      const res = await fetch('/_desktop/state', { credentials: 'same-origin' })
      const ct = res.headers.get('content-type') || ''
      if (!res.ok || !ct.includes('application/json')) return null
      const data = (await res.json()) as DesktopState
      return data?.isDesktop ? data : null
    } catch {
      return null
    }
  },
  saveDesktopConfig: (cfg: DesktopConfigPayload) =>
    request<DesktopState>('/_desktop/config', {
      method: 'POST',
      body: JSON.stringify(cfg),
    }),
  openDesktopHub: (nodeId: string, nodeName: string, url: string, inApp?: boolean) =>
    request<{ ok: boolean; state?: DesktopState }>('/_desktop/open-hub', {
      method: 'POST',
      body: JSON.stringify({ nodeId, nodeName, url, inApp }),
    }),
  focusDesktopWindow: (nodeId: string) =>
    request<{ ok: boolean }>('/_desktop/windows/focus', {
      method: 'POST',
      body: JSON.stringify({ nodeId }),
    }),
  closeDesktopWindow: (nodeId: string) =>
    request<{ ok: boolean; state?: DesktopState }>('/_desktop/windows/close', {
      method: 'POST',
      body: JSON.stringify({ nodeId }),
    }),
}
