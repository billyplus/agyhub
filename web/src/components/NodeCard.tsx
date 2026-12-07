import React from 'react'
import {
  ArrowUpCircle,
  ExternalLink,
  Monitor,
  Play,
  RotateCw,
  ScrollText,
  Server,
  Settings,
  Square,
  Terminal,
  Trash2,
} from 'lucide-react'
import type { HubStatus, NodeInfo } from '../types'

interface NodeCardProps {
  node: NodeInfo
  viewMode: 'grid' | 'list'
  busyAction?: string
  onOpenHub: (node: NodeInfo) => void
  onAction: (node: NodeInfo, action: 'start' | 'stop' | 'restart' | 'update') => void
  onOpenLogs: (node: NodeInfo) => void
  onOpenSettings: (node: NodeInfo) => void
  onDelete: (node: NodeInfo) => void
}

const statusStyles: Record<HubStatus, { label: string; dot: string; badge: string }> = {
  running: {
    label: '运行中',
    dot: 'bg-emerald-400 animate-pulse',
    badge: 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-400 border-emerald-500/30',
  },
  starting: {
    label: '启动中',
    dot: 'bg-amber-400 animate-pulse',
    badge: 'bg-amber-500/15 text-amber-600 dark:text-amber-400 border-amber-500/30',
  },
  stopping: {
    label: '停止中',
    dot: 'bg-amber-400',
    badge: 'bg-amber-500/15 text-amber-600 dark:text-amber-400 border-amber-500/30',
  },
  updating: {
    label: '更新中',
    dot: 'bg-sky-400 animate-pulse',
    badge: 'bg-sky-500/15 text-sky-600 dark:text-sky-400 border-sky-500/30',
  },
  error: {
    label: '异常',
    dot: 'bg-rose-400',
    badge: 'bg-rose-500/15 text-rose-600 dark:text-rose-400 border-rose-500/30',
  },
  stopped: {
    label: '已停止',
    dot: 'bg-slate-400',
    badge: 'bg-slate-500/10 text-slate-600 dark:text-slate-400 border-slate-500/20',
  },
}

function osLabel(os: string): { text: string; icon: React.ReactNode } {
  switch (os.toLowerCase()) {
    case 'windows':
      return { text: 'Windows', icon: <Monitor className="h-4 w-4 text-sky-500" /> }
    case 'darwin':
      return { text: 'macOS', icon: <Monitor className="h-4 w-4 text-slate-400" /> }
    default:
      return { text: 'Linux', icon: <Server className="h-4 w-4 text-amber-500" /> }
  }
}

function formatUptime(startedAt?: string): string {
  if (!startedAt) return '-'
  const diff = Math.max(0, Math.floor((Date.now() - new Date(startedAt).getTime()) / 1000))
  const h = Math.floor(diff / 3600)
  const m = Math.floor((diff % 3600) / 60)
  const s = diff % 60
  if (h > 0) return `${h}h ${m}m`
  if (m > 0) return `${m}m ${s}s`
  return `${s}s`
}

export const NodeCard: React.FC<NodeCardProps> = ({
  node,
  viewMode,
  busyAction,
  onOpenHub,
  onAction,
  onOpenLogs,
  onOpenSettings,
  onDelete,
}) => {
  const st = statusStyles[node.status] ?? statusStyles.stopped
  const osInfo = osLabel(node.os)
  const isBusy = Boolean(busyAction) || node.status === 'starting' || node.status === 'stopping' || node.status === 'updating'
  const isTunnelMode = node.accessMode === 'tunnel'
  const tunnelReady = !isTunnelMode || (node.tunnelConnected && Boolean(node.tunnelPort))
  const canOpen = node.online && node.status === 'running' && node.hasHubToken && tunnelReady
  const isRunning = node.status === 'running' || node.status === 'starting'

  const hostDisplay = node.proxyHost || node.hostname
  const addrDisplay = isTunnelMode
    ? `Tunnel :${node.tunnelPort || '-'}`
    : `${hostDisplay}:${node.proxyPort || node.hubPort}`

  if (viewMode === 'list') {
    return (
      <div className="flex flex-wrap items-center justify-between gap-4 rounded-xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/90 px-4 py-3 shadow-xs transition hover:border-slate-300 dark:hover:border-slate-700">
        <div className="flex items-center gap-3 min-w-[220px]">
          <div className="flex h-9 w-9 items-center justify-center rounded-lg bg-slate-100 dark:bg-slate-800">
            {osInfo.icon}
          </div>
          <div>
            <div className="flex items-center gap-2">
              <span className="font-medium text-slate-900 dark:text-slate-100">{node.name}</span>
              <span
                className={`inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium ${
                  node.online
                    ? 'bg-emerald-500/10 text-emerald-600 dark:text-emerald-400'
                    : 'bg-slate-500/15 text-slate-500'
                }`}
              >
                <span className={`h-1.5 w-1.5 rounded-full ${node.online ? 'bg-emerald-500' : 'bg-slate-400'}`} />
                {node.online ? '在线' : '离线'}
              </span>
            </div>
            <div className="text-xs text-slate-500 dark:text-slate-400 font-mono">
              {osInfo.text}/{node.arch} · {addrDisplay}
            </div>
          </div>
        </div>

        <div className="flex items-center gap-3 text-xs text-slate-500 dark:text-slate-400">
          <span className={`inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 font-medium ${st.badge}`}>
            <span className={`h-1.5 w-1.5 rounded-full ${st.dot}`} />
            {st.label}
          </span>
          {node.serverVersion && <span className="hidden md:inline font-mono">Srv v{node.serverVersion}</span>}
          {node.cliVersion && <span className="hidden lg:inline font-mono">CLI v{node.cliVersion}</span>}
          {node.status === 'running' && (
            <span className="hidden sm:inline font-mono">运行 {formatUptime(node.startedAt)}</span>
          )}
        </div>

        <div className="flex items-center gap-1.5">
          <button
            onClick={() => onOpenHub(node)}
            disabled={!canOpen}
            className="inline-flex items-center gap-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 disabled:bg-slate-200 dark:disabled:bg-slate-800 disabled:text-slate-400 px-3 py-1.5 text-xs font-medium text-white transition cursor-pointer disabled:cursor-not-allowed"
          >
            <ExternalLink className="h-3.5 w-3.5" />
            打开 Hub
          </button>
          {!isRunning ? (
            <IconBtn title="启动 agy --hub" disabled={!node.online || isBusy} onClick={() => onAction(node, 'start')}>
              <Play className="h-4 w-4 text-emerald-500" />
            </IconBtn>
          ) : (
            <IconBtn title="优雅停止" disabled={!node.online || isBusy} onClick={() => onAction(node, 'stop')}>
              <Square className="h-4 w-4 text-rose-500" />
            </IconBtn>
          )}
          <IconBtn title="重启" disabled={!node.online || isBusy} onClick={() => onAction(node, 'restart')}>
            <RotateCw className={`h-4 w-4 ${busyAction === 'restart' ? 'animate-spin' : ''}`} />
          </IconBtn>
          <IconBtn title="更新 agy" disabled={!node.online || isBusy} onClick={() => onAction(node, 'update')}>
            <ArrowUpCircle className={`h-4 w-4 text-sky-500 ${node.status === 'updating' ? 'animate-bounce' : ''}`} />
          </IconBtn>
          <IconBtn title="实时日志" onClick={() => onOpenLogs(node)}>
            <ScrollText className="h-4 w-4" />
          </IconBtn>
          <IconBtn title="节点设置" disabled={!node.online} onClick={() => onOpenSettings(node)}>
            <Settings className="h-4 w-4" />
          </IconBtn>
          {!node.online && (
            <IconBtn title="删除离线节点" onClick={() => onDelete(node)}>
              <Trash2 className="h-4 w-4 text-rose-500" />
            </IconBtn>
          )}
        </div>
      </div>
    )
  }

  return (
    <div className="flex flex-col justify-between rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/90 p-5 shadow-sm transition hover:border-slate-300 dark:hover:border-slate-700">
      <div>
        <div className="flex items-start justify-between gap-3">
          <div className="flex items-center gap-3 min-w-0">
            <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl bg-slate-100 dark:bg-slate-800 border border-slate-200/70 dark:border-slate-700/70">
              {osInfo.icon}
            </div>
            <div className="min-w-0">
              <div className="flex items-center gap-2">
                <h3 className="truncate font-semibold text-slate-900 dark:text-slate-100">{node.name}</h3>
              </div>
              <p className="truncate text-xs text-slate-500 dark:text-slate-400">
                {osInfo.text} ({node.arch}) · {node.hostname}
              </p>
            </div>
          </div>

          <span
            className={`inline-flex shrink-0 items-center gap-1.5 rounded-full px-2.5 py-1 text-xs font-medium ${
              node.online
                ? 'bg-emerald-500/10 text-emerald-600 dark:text-emerald-400'
                : 'bg-slate-500/15 text-slate-500 dark:text-slate-400'
            }`}
          >
            <span className={`h-1.5 w-1.5 rounded-full ${node.online ? 'bg-emerald-500' : 'bg-slate-400'}`} />
            {node.online ? '在线' : '离线'}
          </span>
        </div>

        <div className="mt-4 flex flex-wrap items-center gap-2">
          <span className={`inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-xs font-medium ${st.badge}`}>
            <span className={`h-1.5 w-1.5 rounded-full ${st.dot}`} />
            {st.label}
          </span>
          <span
            className={`inline-flex items-center gap-1 rounded-md px-2 py-0.5 text-[11px] font-medium ${
              isTunnelMode
                ? 'bg-violet-500/15 text-violet-600 dark:text-violet-300'
                : 'bg-slate-100 dark:bg-slate-800 text-slate-600 dark:text-slate-300'
            }`}
          >
            <span
              className={`h-1.5 w-1.5 rounded-full ${
                isTunnelMode
                  ? node.tunnelConnected
                    ? 'bg-emerald-400'
                    : 'bg-amber-400'
                  : 'bg-sky-400'
              }`}
            />
            {isTunnelMode ? `反向隧道 :${node.tunnelPort || '-'}` : 'LAN 直连'}
          </span>
          {node.serverVersion && (
            <span className="rounded-md bg-slate-100 dark:bg-slate-800 px-2 py-0.5 text-[11px] font-mono text-slate-600 dark:text-slate-300">
              Server v{node.serverVersion}
            </span>
          )}
          {node.cliVersion && (
            <span className="rounded-md bg-slate-100 dark:bg-slate-800 px-2 py-0.5 text-[11px] font-mono text-slate-600 dark:text-slate-300">
              CLI v{node.cliVersion}
            </span>
          )}
        </div>

        <div className="mt-4 space-y-1.5 rounded-xl bg-slate-50 dark:bg-slate-950/70 border border-slate-200/70 dark:border-slate-800/80 p-3 text-xs">
          <div className="flex items-center justify-between text-slate-600 dark:text-slate-400">
            <span>{isTunnelMode ? '访问方式 (yamux 隧道)' : '访问地址 (LAN Proxy)'}</span>
            <span className="font-mono text-slate-900 dark:text-slate-200">{addrDisplay}</span>
          </div>
          {Boolean(node.tunnelPort) && (
            <div className="flex items-center justify-between text-slate-600 dark:text-slate-400">
              <span>Server 隧道端口</span>
              <span className="font-mono text-slate-900 dark:text-slate-200">
                :{node.tunnelPort}{' '}
                <span className={node.tunnelConnected ? 'text-emerald-500' : 'text-slate-400'}>
                  ({node.tunnelConnected ? '已连通' : '未连接'})
                </span>
              </span>
            </div>
          )}
          <div className="flex items-center justify-between text-slate-600 dark:text-slate-400">
            <span>本地 Hub 端口</span>
            <span className="font-mono text-slate-900 dark:text-slate-200">127.0.0.1:{node.hubPort}</span>
          </div>
          {node.workDir && (
            <div className="flex items-center justify-between gap-3 text-slate-600 dark:text-slate-400">
              <span className="shrink-0">工作目录</span>
              <span className="truncate font-mono text-slate-900 dark:text-slate-200" title={node.workDir}>
                {node.workDir}
              </span>
            </div>
          )}
          {node.status === 'running' && (
            <div className="flex items-center justify-between text-slate-600 dark:text-slate-400">
              <span>运行时长</span>
              <span className="font-mono text-emerald-600 dark:text-emerald-400">{formatUptime(node.startedAt)}</span>
            </div>
          )}
        </div>

        {node.lastError && (
          <div className="mt-3 rounded-lg bg-rose-500/10 border border-rose-500/20 px-3 py-2 text-xs text-rose-500 break-words">
            {node.lastError}
          </div>
        )}
      </div>

      <div className="mt-4 pt-3 border-t border-slate-100 dark:border-slate-800 flex flex-wrap items-center justify-between gap-2">
        <button
          onClick={() => onOpenHub(node)}
          disabled={!canOpen}
          title={canOpen ? '在新标签页打开该节点 Hub（自动附带最新 Token）' : '请先启动 agy --hub 并等待 Token 就绪'}
          className="inline-flex flex-1 items-center justify-center gap-1.5 rounded-xl bg-indigo-600 hover:bg-indigo-500 disabled:bg-slate-200 dark:disabled:bg-slate-800 disabled:text-slate-400 px-3 py-2 text-xs font-medium text-white shadow-sm transition cursor-pointer disabled:cursor-not-allowed"
        >
          <ExternalLink className="h-3.5 w-3.5" />
          打开 Hub
        </button>

        <div className="flex items-center gap-1">
          {!isRunning ? (
            <IconBtn title="启动 agy --hub" disabled={!node.online || isBusy} onClick={() => onAction(node, 'start')}>
              <Play className="h-4 w-4 text-emerald-500" />
            </IconBtn>
          ) : (
            <IconBtn title="优雅停止 (Ctrl-C)" disabled={!node.online || isBusy} onClick={() => onAction(node, 'stop')}>
              <Square className="h-4 w-4 text-rose-500" />
            </IconBtn>
          )}
          <IconBtn title="重启" disabled={!node.online || isBusy} onClick={() => onAction(node, 'restart')}>
            <RotateCw className={`h-4 w-4 ${busyAction === 'restart' ? 'animate-spin' : ''}`} />
          </IconBtn>
          <IconBtn title="执行 agy update" disabled={!node.online || isBusy} onClick={() => onAction(node, 'update')}>
            <ArrowUpCircle className={`h-4 w-4 text-sky-500 ${node.status === 'updating' ? 'animate-bounce' : ''}`} />
          </IconBtn>
          <IconBtn title="查看实时日志" onClick={() => onOpenLogs(node)}>
            <Terminal className="h-4 w-4" />
          </IconBtn>
          <IconBtn title="节点配置" disabled={!node.online} onClick={() => onOpenSettings(node)}>
            <Settings className="h-4 w-4" />
          </IconBtn>
          {!node.online && (
            <IconBtn title="删除离线节点" onClick={() => onDelete(node)}>
              <Trash2 className="h-4 w-4 text-rose-500" />
            </IconBtn>
          )}
        </div>
      </div>
    </div>
  )
}

const IconBtn: React.FC<{
  title: string
  disabled?: boolean
  onClick: () => void
  children: React.ReactNode
}> = ({ title, disabled, onClick, children }) => (
  <button
    type="button"
    title={title}
    disabled={disabled}
    onClick={onClick}
    className="flex h-8 w-8 items-center justify-center rounded-lg border border-slate-200 dark:border-slate-700/80 bg-white dark:bg-slate-800/70 text-slate-600 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-700 disabled:opacity-40 transition cursor-pointer disabled:cursor-not-allowed"
  >
    {children}
  </button>
)
