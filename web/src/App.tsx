import React, { useCallback, useEffect, useMemo, useState } from 'react'
import {
  ArrowUpCircle,
  Globe,
  Laptop,
  LayoutGrid,
  List,
  LogOut,
  Moon,
  Orbit,
  Play,
  Plus,
  Puzzle,
  Search,
  ShieldCheck,
  Sun,
  Wifi,
  WifiOff,
} from 'lucide-react'
import { api } from './api'
import { AddNodeModal } from './components/AddNodeModal'
import { AuditDrawer } from './components/AuditDrawer'
import { DesktopSettingsModal } from './components/DesktopSettingsModal'
import { ExtensionsModal } from './components/ExtensionsModal'
import { LoginScreen } from './components/LoginScreen'
import { LogsDrawer } from './components/LogsDrawer'
import { NodeCard } from './components/NodeCard'
import { NodeSettingsModal } from './components/NodeSettingsModal'
import { useAgyHubWS } from './hooks/useAgyHubWS'
import type {
  AuthState,
  DesktopConfigPayload,
  DesktopState,
  ExtensionsConfig,
  LogEntry,
  NodeConfigPatch,
  NodeInfo,
  ServerInfo,
} from './types'

export const App: React.FC = () => {
  const [auth, setAuth] = useState<AuthState | null>(null)
  const [serverInfo, setServerInfo] = useState<ServerInfo | null>(null)
  const [dark, setDark] = useState(true)
  const [viewMode, setViewMode] = useState<'grid' | 'list'>('grid')
  const [search, setSearch] = useState('')
  const [osFilter, setOsFilter] = useState<'all' | 'windows' | 'linux' | 'darwin'>('all')
  const [busyMap, setBusyMap] = useState<Record<string, string>>({})
  const [toast, setToast] = useState<{ type: 'ok' | 'err'; text: string } | null>(null)

  const [addOpen, setAddOpen] = useState(false)
  const [auditOpen, setAuditOpen] = useState(false)
  const [extensionsOpen, setExtensionsOpen] = useState(false)
  const [extensionsCfg, setExtensionsCfg] = useState<ExtensionsConfig | null>(null)
  const [desktopState, setDesktopState] = useState<DesktopState | null>(null)
  const [desktopSettingsOpen, setDesktopSettingsOpen] = useState(false)
  const [settingsNode, setSettingsNode] = useState<NodeInfo | null>(null)
  const [logsNode, setLogsNode] = useState<NodeInfo | null>(null)
  const [logsMap, setLogsMap] = useState<Record<string, LogEntry[]>>({})
  const [logsLoading, setLogsLoading] = useState(false)

  useEffect(() => {
    document.documentElement.classList.toggle('dark', dark)
  }, [dark])

  const showToast = useCallback((type: 'ok' | 'err', text: string) => {
    setToast({ type, text })
    window.setTimeout(() => setToast(null), 3500)
  }, [])

  const refreshAuth = useCallback(async () => {
    try {
      const a = await api.getAuthMe()
      setAuth(a)
      if (!a.authRequired || a.authenticated) {
        const [info, extRes] = await Promise.all([
          api.getInfo(),
          api.getExtensions().catch(() => null),
        ])
        setServerInfo(info)
        if (extRes?.config) setExtensionsCfg(extRes.config)
      }
    } catch {
      setAuth({ authRequired: false, authenticated: true })
    }
    const ds = await api.getDesktopState()
    if (ds) setDesktopState(ds)
  }, [])

  useEffect(() => {
    void refreshAuth()
  }, [refreshAuth])

  const wsEnabled = Boolean(auth && (!auth.authRequired || auth.authenticated))

  const handleIncomingLog = useCallback((nodeId: string, entry: LogEntry) => {
    setLogsMap((prev) => {
      const existing = prev[nodeId] ?? []
      if (existing.some((e) => e.seq === entry.seq && e.timestamp === entry.timestamp)) {
        return prev
      }
      const next = [...existing, entry]
      return {
        ...prev,
        [nodeId]: next.length > 2000 ? next.slice(next.length - 2000) : next,
      }
    })
  }, [])

  const handleExtensionsUpdated = useCallback((cfg: ExtensionsConfig) => {
    setExtensionsCfg(cfg)
  }, [])

  const { nodes, connected, setNodes } = useAgyHubWS(wsEnabled, handleIncomingLog, handleExtensionsUpdated)

  const filteredNodes = useMemo(() => {
    const q = search.trim().toLowerCase()
    return nodes.filter((n) => {
      if (osFilter !== 'all' && n.os.toLowerCase() !== osFilter) return false
      if (!q) return true
      return (
        n.name.toLowerCase().includes(q) ||
        n.hostname.toLowerCase().includes(q) ||
        (n.proxyHost ?? '').toLowerCase().includes(q) ||
        n.id.toLowerCase().includes(q)
      )
    })
  }, [nodes, search, osFilter])

  const stats = useMemo(() => {
    const total = nodes.length
    const online = nodes.filter((n) => n.online).length
    const running = nodes.filter((n) => n.online && n.status === 'running').length
    return { total, online, running }
  }, [nodes])

  const handleOpenHub = async (node: NodeInfo) => {
    try {
      const { url } = await api.getOpenUrl(node.id)
      if (desktopState?.isDesktop) {
        const res = await api.openDesktopHub(node.id, node.name, url)
        if (res.state) setDesktopState(res.state)
      } else {
        window.open(url, '_blank', 'noopener,noreferrer')
      }
    } catch (err) {
      showToast('err', err instanceof Error ? err.message : '无法打开 Hub')
    }
  }

  const handleSaveDesktopConfig = async (cfg: DesktopConfigPayload): Promise<DesktopState> => {
    const prevMode = desktopState?.mode
    const prevRemote = desktopState?.remoteUrl
    const prevListen = desktopState?.localListen
    const prevHasPassword = desktopState?.hasLocalPassword
    const next = await api.saveDesktopConfig(cfg)
    setDesktopState(next)
    const runtimeChanged =
      prevMode !== next.mode ||
      prevRemote !== next.remoteUrl ||
      prevListen !== next.localListen ||
      prevHasPassword !== next.hasLocalPassword ||
      Boolean(cfg.localPassword)
    if (runtimeChanged) {
      window.location.reload()
    } else {
      showToast('ok', '桌面端偏好已更新')
    }
    return next
  }

  const handleAction = async (node: NodeInfo, action: 'start' | 'stop' | 'restart' | 'update') => {
    setBusyMap((prev) => ({ ...prev, [node.id]: action }))
    try {
      const res = await api.nodeAction(node.id, action)
      if (res.node) {
        setNodes((prev) => prev.map((n) => (n.id === res.node!.id ? res.node! : n)))
      }
      showToast('ok', `${node.name}: ${action} 指令已执行`)
    } catch (err) {
      showToast('err', `${node.name}: ${err instanceof Error ? err.message : '操作失败'}`)
    } finally {
      setBusyMap((prev) => {
        const next = { ...prev }
        delete next[node.id]
        return next
      })
    }
  }

  const handleBatch = async (action: 'start' | 'update') => {
    try {
      const { results } = await api.batchAction(action)
      const okCount = results.filter((r) => r.ok).length
      showToast('ok', `批量 ${action} 完成：${okCount}/${results.length} 成功`)
    } catch (err) {
      showToast('err', err instanceof Error ? err.message : '批量执行失败')
    }
  }

  const handleOpenLogs = async (node: NodeInfo) => {
    setLogsNode(node)
    setLogsLoading(true)
    try {
      const { logs } = await api.getLogs(node.id)
      setLogsMap((prev) => ({ ...prev, [node.id]: logs ?? [] }))
    } catch (err) {
      showToast('err', err instanceof Error ? err.message : '加载日志失败')
    } finally {
      setLogsLoading(false)
    }
  }

  const handleSaveExtensions = async (cfg: ExtensionsConfig): Promise<ExtensionsConfig> => {
    const res = await api.saveExtensions(cfg)
    setExtensionsCfg(res.config)
    showToast('ok', '页面增强配置已同步至所有节点（刷新 Hub 页面生效）')
    return res.config
  }

  const handleSaveConfig = async (nodeId: string, patch: NodeConfigPatch) => {
    const res = await api.updateConfig(nodeId, patch)
    if (res.node) {
      setNodes((prev) => prev.map((n) => (n.id === res.node!.id ? res.node! : n)))
    }
    showToast('ok', '节点配置已更新')
  }

  const handleDeleteNode = async (node: NodeInfo) => {
    try {
      await api.deleteNode(node.id)
      setNodes((prev) => prev.filter((n) => n.id !== node.id))
      showToast('ok', `已移除离线节点 ${node.name}`)
    } catch (err) {
      showToast('err', err instanceof Error ? err.message : '移除失败')
    }
  }

  const handleLogout = async () => {
    await api.logout()
    await refreshAuth()
  }

  if (auth === null) {
    return (
      <div className="min-h-screen flex items-center justify-center bg-slate-50 dark:bg-slate-950 text-sm text-slate-400">
        正在连接 AgyHub...
      </div>
    )
  }

  if (auth.authRequired && !auth.authenticated) {
    return (
      <>
        {desktopState?.isDesktop && (
          <div className="fixed top-4 right-4 z-40">
            <button
              onClick={() => setDesktopSettingsOpen(true)}
              className="inline-flex items-center gap-1.5 rounded-xl border border-slate-700 bg-slate-900/90 px-3 py-1.5 text-xs font-medium text-slate-200 hover:bg-slate-800 cursor-pointer"
            >
              <Laptop className="h-3.5 w-3.5 text-indigo-400" />
              切换本机 / 远程 Server
            </button>
          </div>
        )}
        <LoginScreen onSuccess={() => void refreshAuth()} />
        <DesktopSettingsModal
          open={desktopSettingsOpen}
          state={desktopState}
          onClose={() => setDesktopSettingsOpen(false)}
          onSave={handleSaveDesktopConfig}
          onFocusWindow={async (id) => {
            await api.focusDesktopWindow(id)
          }}
          onCloseWindow={async (id) => {
            const res = await api.closeDesktopWindow(id)
            if (res.state) setDesktopState(res.state)
          }}
        />
      </>
    )
  }

  return (
    <div className="min-h-screen bg-slate-50 dark:bg-slate-950 text-slate-900 dark:text-slate-100 transition-colors">
      {/* Top Navbar */}
      <header className="sticky top-0 z-30 border-b border-slate-200 dark:border-slate-800/80 bg-white/85 dark:bg-slate-950/85 backdrop-blur-md">
        <div className="mx-auto flex max-w-7xl items-center justify-between gap-4 px-4 sm:px-6 py-3.5">
          <div className="flex items-center gap-3">
            <div className="flex h-9 w-9 items-center justify-center rounded-xl bg-indigo-600 text-white shadow-md shadow-indigo-500/20">
              <Orbit className="h-5 w-5" />
            </div>
            <div>
              <div className="flex items-center gap-2">
                <span className="font-semibold tracking-tight">AgyHub</span>
                <span className="rounded-md bg-slate-100 dark:bg-slate-800 px-1.5 py-0.5 text-[10px] font-mono text-slate-500 dark:text-slate-400">
                  {serverInfo?.version ?? 'dev'}
                </span>
              </div>
              <p className="hidden sm:block text-xs text-slate-500 dark:text-slate-400">
                Antigravity Hub 多机管理控制台
              </p>
            </div>
          </div>

          <div className="flex items-center gap-2">
            {desktopState?.isDesktop && (
              <button
                onClick={async () => {
                  const fresh = await api.getDesktopState()
                  if (fresh) setDesktopState(fresh)
                  setDesktopSettingsOpen(true)
                }}
                title="切换本机 Server / 远程 Server 与桌面窗口设置"
                className={`inline-flex items-center gap-1.5 rounded-xl border px-2.5 py-1.5 text-xs font-medium transition cursor-pointer ${
                  desktopState.runtimeError
                    ? 'border-rose-500/40 bg-rose-500/10 text-rose-500'
                    : desktopState.mode === 'remote'
                      ? 'border-violet-500/30 bg-violet-500/10 text-violet-600 dark:text-violet-300'
                      : 'border-indigo-500/30 bg-indigo-500/10 text-indigo-600 dark:text-indigo-300'
                }`}
              >
                {desktopState.mode === 'remote' ? (
                  <Globe className="h-3.5 w-3.5" />
                ) : (
                  <Laptop className="h-3.5 w-3.5" />
                )}
                <span className="hidden sm:inline">
                  {desktopState.mode === 'remote'
                    ? `远程: ${desktopState.remoteUrl.replace(/^https?:\/\//, '')}`
                    : `本机 Server${desktopState.localActualPort ? ` :${desktopState.localActualPort}` : ''}`}
                </span>
              </button>
            )}

            <span
              className={`inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs font-medium ${
                connected
                  ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400'
                  : 'border-rose-500/30 bg-rose-500/10 text-rose-500'
              }`}
            >
              {connected ? <Wifi className="h-3.5 w-3.5" /> : <WifiOff className="h-3.5 w-3.5" />}
              <span className="hidden sm:inline">{connected ? '实时同步' : '重连中'}</span>
            </span>

            <button
              onClick={() => setAddOpen(true)}
              className="inline-flex items-center gap-1.5 rounded-xl bg-indigo-600 hover:bg-indigo-500 px-3 py-1.5 text-xs font-medium text-white shadow-sm transition cursor-pointer"
            >
              <Plus className="h-4 w-4" />
              添加节点
            </button>

            <button
              onClick={async () => {
                setExtensionsOpen(true)
                try {
                  const res = await api.getExtensions()
                  if (res?.config) setExtensionsCfg(res.config)
                } catch {
                  // keep cached state
                }
              }}
              title="管理 Hub 页面增强插件（主题 / Token HUD / 节点标识）"
              className="inline-flex items-center gap-1.5 rounded-xl border border-slate-200 dark:border-slate-800 px-2.5 py-1.5 text-xs font-medium text-slate-600 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
            >
              <Puzzle className={`h-4 w-4 ${extensionsCfg?.enabled === false ? 'text-slate-400' : 'text-violet-500'}`} />
              <span className="hidden md:inline">页面增强</span>
            </button>

            <button
              onClick={() => setAuditOpen(true)}
              title="操作审计日志"
              className="inline-flex items-center gap-1.5 rounded-xl border border-slate-200 dark:border-slate-800 px-2.5 py-1.5 text-xs font-medium text-slate-600 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
            >
              <ShieldCheck className="h-4 w-4 text-indigo-500" />
              <span className="hidden md:inline">审计日志</span>
            </button>

            <button
              onClick={() => setDark((d) => !d)}
              title="切换明暗主题"
              className="flex h-8 w-8 items-center justify-center rounded-xl border border-slate-200 dark:border-slate-800 text-slate-600 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
            >
              {dark ? <Sun className="h-4 w-4" /> : <Moon className="h-4 w-4" />}
            </button>

            {auth.authRequired && (
              <button
                onClick={() => void handleLogout()}
                title="退出登录"
                className="flex h-8 w-8 items-center justify-center rounded-xl border border-slate-200 dark:border-slate-800 text-slate-600 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
              >
                <LogOut className="h-4 w-4" />
              </button>
            )}
          </div>
        </div>
      </header>

      <main className="mx-auto max-w-7xl px-4 sm:px-6 py-6 space-y-6">
        {desktopState?.runtimeError && (
          <div className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-rose-500/30 bg-rose-500/10 px-4 py-3 text-xs text-rose-500">
            <span>{desktopState.runtimeError}</span>
            <button
              onClick={() => setDesktopSettingsOpen(true)}
              className="rounded-lg bg-rose-500 px-3 py-1 text-white font-medium cursor-pointer"
            >
              修改桌面模式设置
            </button>
          </div>
        )}

        {/* Stats + Batch Controls */}
        <section className="grid grid-cols-1 gap-4 sm:grid-cols-3">
          <StatCard label="已纳管节点" value={stats.total} hint="Windows / Linux / macOS" />
          <StatCard label="在线节点" value={stats.online} accent="text-emerald-500" hint="心跳实时在线" />
          <StatCard label="运行中 Hub" value={stats.running} accent="text-indigo-500" hint="点击卡片直接打开网页" />
        </section>

        {/* Filter & View Toolbar */}
        <section className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-wrap items-center gap-2 flex-1">
            <div className="relative min-w-[220px] flex-1 max-w-sm">
              <Search className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-slate-400" />
              <input
                type="text"
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder="搜索节点名、主机名或 IP..."
                className="w-full rounded-xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 pl-9 pr-3 py-2 text-xs text-slate-900 dark:text-slate-100 focus:border-indigo-500 focus:outline-none"
              />
            </div>

            <div className="flex items-center rounded-xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 p-1 text-xs">
              {(['all', 'windows', 'linux', 'darwin'] as const).map((osKey) => (
                <button
                  key={osKey}
                  onClick={() => setOsFilter(osKey)}
                  className={`rounded-lg px-2.5 py-1 font-medium transition cursor-pointer ${
                    osFilter === osKey
                      ? 'bg-indigo-600 text-white'
                      : 'text-slate-600 dark:text-slate-400 hover:text-slate-900 dark:hover:text-slate-200'
                  }`}
                >
                  {osKey === 'all' ? '全部' : osKey === 'darwin' ? 'macOS' : osKey.toUpperCase()}
                </button>
              ))}
            </div>
          </div>

          <div className="flex items-center gap-2">
            <button
              onClick={() => void handleBatch('start')}
              disabled={stats.online === 0}
              className="inline-flex items-center gap-1.5 rounded-xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 hover:bg-slate-100 dark:hover:bg-slate-800 disabled:opacity-40 px-3 py-2 text-xs font-medium cursor-pointer disabled:cursor-not-allowed"
            >
              <Play className="h-3.5 w-3.5 text-emerald-500" />
              全部启动
            </button>
            <button
              onClick={() => void handleBatch('update')}
              disabled={stats.online === 0}
              className="inline-flex items-center gap-1.5 rounded-xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 hover:bg-slate-100 dark:hover:bg-slate-800 disabled:opacity-40 px-3 py-2 text-xs font-medium cursor-pointer disabled:cursor-not-allowed"
            >
              <ArrowUpCircle className="h-3.5 w-3.5 text-sky-500" />
              全部更新
            </button>

            <div className="flex items-center rounded-xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 p-1">
              <button
                onClick={() => setViewMode('grid')}
                title="卡片视图"
                className={`rounded-lg p-1.5 cursor-pointer ${
                  viewMode === 'grid' ? 'bg-slate-100 dark:bg-slate-800 text-indigo-500' : 'text-slate-400'
                }`}
              >
                <LayoutGrid className="h-4 w-4" />
              </button>
              <button
                onClick={() => setViewMode('list')}
                title="列表视图"
                className={`rounded-lg p-1.5 cursor-pointer ${
                  viewMode === 'list' ? 'bg-slate-100 dark:bg-slate-800 text-indigo-500' : 'text-slate-400'
                }`}
              >
                <List className="h-4 w-4" />
              </button>
            </div>
          </div>
        </section>

        {/* Nodes Grid / List */}
        {filteredNodes.length === 0 ? (
          <div className="rounded-2xl border border-dashed border-slate-300 dark:border-slate-800 p-12 text-center">
            <Orbit className="mx-auto h-10 w-10 text-slate-400 mb-3" />
            <h3 className="text-sm font-medium text-slate-700 dark:text-slate-200">
              {nodes.length === 0 ? '还没有节点接入' : '没有匹配的节点'}
            </h3>
            <p className="mt-1 text-xs text-slate-500 dark:text-slate-400">
              {nodes.length === 0
                ? '点击右上角「添加节点」，在你的 Windows / Linux / macOS 电脑上启动 agyhub agent 即可。'
                : '尝试清空搜索条件或切换系统筛选器。'}
            </p>
          </div>
        ) : viewMode === 'grid' ? (
          <div className="grid grid-cols-1 gap-4 md:grid-cols-2 lg:grid-cols-3">
            {filteredNodes.map((node) => (
              <NodeCard
                key={node.id}
                node={node}
                viewMode="grid"
                busyAction={busyMap[node.id]}
                onOpenHub={(n) => void handleOpenHub(n)}
                onAction={(n, act) => void handleAction(n, act)}
                onOpenLogs={(n) => void handleOpenLogs(n)}
                onOpenSettings={(n) => setSettingsNode(n)}
                onDelete={(n) => void handleDeleteNode(n)}
              />
            ))}
          </div>
        ) : (
          <div className="space-y-2.5">
            {filteredNodes.map((node) => (
              <NodeCard
                key={node.id}
                node={node}
                viewMode="list"
                busyAction={busyMap[node.id]}
                onOpenHub={(n) => void handleOpenHub(n)}
                onAction={(n, act) => void handleAction(n, act)}
                onOpenLogs={(n) => void handleOpenLogs(n)}
                onOpenSettings={(n) => setSettingsNode(n)}
                onDelete={(n) => void handleDeleteNode(n)}
              />
            ))}
          </div>
        )}
      </main>

      {/* Modals & Drawers */}
      <AddNodeModal open={addOpen} agentToken={serverInfo?.agentToken} onClose={() => setAddOpen(false)} />

      <AuditDrawer open={auditOpen} onClose={() => setAuditOpen(false)} />

      <ExtensionsModal
        open={extensionsOpen}
        config={extensionsCfg}
        onClose={() => setExtensionsOpen(false)}
        onSave={handleSaveExtensions}
      />

      <DesktopSettingsModal
        open={desktopSettingsOpen}
        state={desktopState}
        onClose={() => setDesktopSettingsOpen(false)}
        onSave={handleSaveDesktopConfig}
        onFocusWindow={async (id) => {
          await api.focusDesktopWindow(id)
        }}
        onCloseWindow={async (id) => {
          const res = await api.closeDesktopWindow(id)
          if (res.state) setDesktopState(res.state)
        }}
      />

      <NodeSettingsModal
        node={settingsNode}
        onClose={() => setSettingsNode(null)}
        onSave={handleSaveConfig}
      />

      <LogsDrawer
        node={logsNode}
        logs={logsNode ? logsMap[logsNode.id] ?? [] : []}
        loading={logsLoading}
        onClose={() => setLogsNode(null)}
        onClear={() => {
          if (logsNode) {
            setLogsMap((prev) => ({ ...prev, [logsNode.id]: [] }))
          }
        }}
      />

      {toast && (
        <div
          className={`fixed bottom-5 right-5 z-50 rounded-xl border px-4 py-2.5 text-xs font-medium shadow-lg ${
            toast.type === 'ok'
              ? 'border-emerald-500/30 bg-emerald-950/90 text-emerald-200'
              : 'border-rose-500/30 bg-rose-950/90 text-rose-200'
          }`}
        >
          {toast.text}
        </div>
      )}
    </div>
  )
}

const StatCard: React.FC<{ label: string; value: number; hint: string; accent?: string }> = ({
  label,
  value,
  hint,
  accent,
}) => (
  <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/80 px-5 py-4 shadow-xs">
    <div className="text-xs font-medium text-slate-500 dark:text-slate-400">{label}</div>
    <div className={`mt-1 text-2xl font-bold tracking-tight ${accent ?? 'text-slate-900 dark:text-slate-100'}`}>
      {value}
    </div>
    <div className="mt-1 text-[11px] text-slate-400 dark:text-slate-500">{hint}</div>
  </div>
)

export default App
