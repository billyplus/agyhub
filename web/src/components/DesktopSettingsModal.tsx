import React, { useEffect, useState } from 'react'
import { Check, Copy, ExternalLink, Globe, Laptop, Server, X } from 'lucide-react'
import type { DesktopConfigPayload, DesktopMode, DesktopState } from '../types'

interface DesktopSettingsModalProps {
  open: boolean
  state: DesktopState | null
  onClose: () => void
  onSave: (cfg: DesktopConfigPayload) => Promise<DesktopState>
  onFocusWindow: (nodeId: string) => Promise<void>
  onCloseWindow: (nodeId: string) => Promise<void>
}

export const DesktopSettingsModal: React.FC<DesktopSettingsModalProps> = ({
  open,
  state,
  onClose,
  onSave,
  onFocusWindow,
  onCloseWindow,
}) => {
  const [mode, setMode] = useState<DesktopMode>('local')
  const [remoteUrl, setRemoteUrl] = useState('')
  const [remoteWithAgent, setRemoteWithAgent] = useState(true)
  const [remoteAgentToken, setRemoteAgentToken] = useState('')
  const [clearRemoteAgentToken, setClearRemoteAgentToken] = useState(false)
  const [localListen, setLocalListen] = useState('127.0.0.1:18300')
  const [localWithAgent, setLocalWithAgent] = useState(true)
  const [localDataDir, setLocalDataDir] = useState('')
  const [localPassword, setLocalPassword] = useState('')
  const [clearLocalPassword, setClearLocalPassword] = useState(false)
  const [openHubInApp, setOpenHubInApp] = useState(true)
  const [minimizeToTray, setMinimizeToTray] = useState(true)
  const [saving, setSaving] = useState(false)
  const [copiedToken, setCopiedToken] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    if (open && state) {
      setMode(state.mode)
      setRemoteUrl(state.remoteUrl ?? '')
      setRemoteWithAgent(state.remoteWithAgent ?? true)
      setRemoteAgentToken('')
      setClearRemoteAgentToken(false)
      setLocalListen(state.localListen || '127.0.0.1:18300')
      setLocalWithAgent(state.localWithAgent)
      setLocalDataDir(state.localDataDir ?? '')
      setLocalPassword('')
      setClearLocalPassword(false)
      setOpenHubInApp(state.openHubInApp)
      setMinimizeToTray(state.minimizeToTray)
      setError('')
    }
  }, [open, state])

  if (!open || !state) return null

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    setSaving(true)
    setError('')
    try {
      await onSave({
        mode,
        remoteUrl: remoteUrl.trim(),
        remoteWithAgent,
        remoteAgentToken: clearRemoteAgentToken ? '' : remoteAgentToken.trim(),
        clearRemoteAgentToken,
        localListen: localListen.trim() || '127.0.0.1:18300',
        localWithAgent,
        localDataDir: localDataDir.trim(),
        localAgentToken: state.localAgentToken,
        localPassword: clearLocalPassword ? '' : localPassword,
        clearLocalPassword,
        openHubInApp,
        minimizeToTray,
      })
      onClose()
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存设置失败')
    } finally {
      setSaving(false)
    }
  }

  const copyToken = async () => {
    if (!state.localAgentToken) return
    await navigator.clipboard.writeText(state.localAgentToken)
    setCopiedToken(true)
    setTimeout(() => setCopiedToken(false), 1500)
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 backdrop-blur-xs px-4">
      <div className="w-full max-w-xl max-h-[90vh] overflow-y-auto rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 shadow-2xl">
        <div className="flex items-center justify-between border-b border-slate-200 dark:border-slate-800 px-5 py-4">
          <div className="flex items-center gap-2.5">
            <Laptop className="h-5 w-5 text-indigo-500" />
            <div>
              <h2 className="text-base font-semibold text-slate-900 dark:text-slate-100">
                AgyHub Desktop 模式与窗口设置
              </h2>
              <p className="text-xs text-slate-500 dark:text-slate-400">
                一键切换「本机作为 Server」或「连接远程 Server」，并管理桌面窗口与托盘行为
              </p>
            </div>
          </div>
          <button
            onClick={onClose}
            className="rounded-lg p-1.5 text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
          >
            <X className="h-5 w-5" />
          </button>
        </div>

        <form onSubmit={handleSubmit} className="p-5 space-y-4 text-sm">
          <div>
            <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1.5">
              运行模式
            </label>
            <div className="grid grid-cols-2 gap-2.5">
              <button
                type="button"
                onClick={() => setMode('local')}
                className={`flex items-start gap-2.5 rounded-xl border p-3 text-left transition cursor-pointer ${
                  mode === 'local'
                    ? 'border-indigo-500 bg-indigo-500/10 text-indigo-600 dark:text-indigo-300'
                    : 'border-slate-200 dark:border-slate-700 text-slate-600 dark:text-slate-300'
                }`}
              >
                <Server className="h-4 w-4 mt-0.5 shrink-0" />
                <div>
                  <div className="text-xs font-semibold">本机直接作为 Server</div>
                  <div className="text-[11px] opacity-75">内嵌控制端 + SQLite + 可选本机 Agent</div>
                </div>
              </button>
              <button
                type="button"
                onClick={() => setMode('remote')}
                className={`flex items-start gap-2.5 rounded-xl border p-3 text-left transition cursor-pointer ${
                  mode === 'remote'
                    ? 'border-violet-500 bg-violet-500/10 text-violet-600 dark:text-violet-300'
                    : 'border-slate-200 dark:border-slate-700 text-slate-600 dark:text-slate-300'
                }`}
              >
                <Globe className="h-4 w-4 mt-0.5 shrink-0" />
                <div>
                  <div className="text-xs font-semibold">连接远程 agyhub server</div>
                  <div className="text-[11px] opacity-75">接入 NAS / VPS 上常驻的主控端</div>
                </div>
              </button>
            </div>
          </div>

          {mode === 'local' ? (
            <div className="space-y-3 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50 dark:bg-slate-950/60 p-4">
              <div className="grid grid-cols-2 gap-3">
                <div>
                  <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1">
                    Server 监听地址
                  </label>
                  <input
                    type="text"
                    value={localListen}
                    onChange={(e) => setLocalListen(e.target.value)}
                    placeholder=":18300"
                    className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-2 font-mono text-xs text-slate-900 dark:text-slate-100 focus:border-indigo-500 focus:outline-none"
                  />
                </div>
                <div>
                  <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1">
                    Web 登录密码（可选）
                  </label>
                  <input
                    type="password"
                    value={localPassword}
                    disabled={clearLocalPassword}
                    onChange={(e) => setLocalPassword(e.target.value)}
                    placeholder={state.hasLocalPassword ? '已设置密码（留空保持不变）' : '留空则免密访问'}
                    className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-2 font-mono text-xs text-slate-900 dark:text-slate-100 focus:border-indigo-500 focus:outline-none disabled:opacity-50"
                  />
                  {state.hasLocalPassword && (
                    <label className="mt-1 inline-flex items-center gap-1.5 text-[11px] text-slate-500 dark:text-slate-400 cursor-pointer">
                      <input
                        type="checkbox"
                        checked={clearLocalPassword}
                        onChange={(e) => setClearLocalPassword(e.target.checked)}
                        className="rounded accent-rose-500"
                      />
                      清除现有密码
                    </label>
                  )}
                </div>
              </div>

              <div>
                <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1">
                  本地数据目录 (SQLite & NodeID)
                </label>
                <input
                  type="text"
                  value={localDataDir}
                  onChange={(e) => setLocalDataDir(e.target.value)}
                  className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-2 font-mono text-xs text-slate-900 dark:text-slate-100 focus:border-indigo-500 focus:outline-none"
                />
              </div>

              {state.localAgentToken && (
                <div className="flex items-center justify-between gap-2 rounded-lg border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 px-3 py-2 text-xs">
                  <div className="min-w-0">
                    <div className="text-[11px] text-slate-500">Agent 接入 Token</div>
                    <div className="truncate font-mono text-slate-800 dark:text-slate-200">
                      {state.localAgentToken}
                    </div>
                  </div>
                  <button
                    type="button"
                    onClick={() => void copyToken()}
                    className="inline-flex shrink-0 items-center gap-1 rounded-lg bg-slate-100 dark:bg-slate-800 px-2.5 py-1 text-[11px] text-slate-700 dark:text-slate-200 cursor-pointer"
                  >
                    {copiedToken ? <Check className="h-3 w-3 text-emerald-500" /> : <Copy className="h-3 w-3" />}
                    {copiedToken ? '已复制' : '复制'}
                  </button>
                </div>
              )}

              <label className="inline-flex items-center gap-2 text-xs text-slate-700 dark:text-slate-300 cursor-pointer">
                <input
                  type="checkbox"
                  checked={localWithAgent}
                  onChange={(e) => setLocalWithAgent(e.target.checked)}
                  className="rounded accent-indigo-600"
                />
                同时在本机运行内置 Agent（自动纳管当前电脑的 agy --hub）
              </label>
            </div>
          ) : (
            <div className="space-y-3 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50 dark:bg-slate-950/60 p-4">
              <div>
                <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1">
                  远程 AgyHub Server 地址
                </label>
                <input
                  type="text"
                  value={remoteUrl}
                  onChange={(e) => setRemoteUrl(e.target.value)}
                  placeholder="例如 http://192.168.1.10:18300 或 https://agyhub.example.com"
                  required
                  className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-2 font-mono text-xs text-slate-900 dark:text-slate-100 focus:border-violet-500 focus:outline-none"
                />
              </div>

              <label className="inline-flex items-center gap-2 text-xs text-slate-700 dark:text-slate-300 cursor-pointer">
                <input
                  type="checkbox"
                  checked={remoteWithAgent}
                  onChange={(e) => setRemoteWithAgent(e.target.checked)}
                  className="rounded accent-violet-600"
                />
                同时在本机运行内置 Agent（自动接入远程 Server，纳管当前电脑的 agy --hub）
              </label>

              {remoteWithAgent && (
                <div>
                  <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1">
                    远程 Agent 接入 Token（可选，留空则在登录后自动获取）
                  </label>
                  <input
                    type="password"
                    value={remoteAgentToken}
                    disabled={clearRemoteAgentToken}
                    onChange={(e) => setRemoteAgentToken(e.target.value)}
                    placeholder={
                      state.hasRemoteAgentToken
                        ? '已保存 Token（留空保持不变，或登录后自动同步）'
                        : '留空将在连接 / 登录远程 Server 后自动获取'
                    }
                    className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-2 font-mono text-xs text-slate-900 dark:text-slate-100 focus:border-violet-500 focus:outline-none disabled:opacity-50"
                  />
                  {state.hasRemoteAgentToken && (
                    <label className="mt-1 inline-flex items-center gap-1.5 text-[11px] text-slate-500 dark:text-slate-400 cursor-pointer">
                      <input
                        type="checkbox"
                        checked={clearRemoteAgentToken}
                        onChange={(e) => setClearRemoteAgentToken(e.target.checked)}
                        className="rounded accent-rose-500"
                      />
                      清除已保存的远程 Agent Token
                    </label>
                  )}
                </div>
              )}

              {state.mode === 'remote' && state.remoteWithAgent && state.remoteAgentStatus && (
                <div
                  className={`rounded-lg border px-3 py-2 text-[11px] ${
                    state.remoteAgentStatus === 'connected'
                      ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-600 dark:text-emerald-300'
                      : state.remoteAgentStatus === 'error'
                        ? 'border-rose-500/30 bg-rose-500/10 text-rose-500'
                        : 'border-violet-500/30 bg-violet-500/10 text-violet-600 dark:text-violet-300'
                  }`}
                >
                  {state.remoteAgentStatus === 'connected' && '本机内置 Agent 已连接远程 Server'}
                  {state.remoteAgentStatus === 'connecting' && '本机内置 Agent 正在连接远程 Server...'}
                  {state.remoteAgentStatus === 'waiting_auth' &&
                    '等待在主窗口登录远程 Server，登录后将自动获取 Agent Token 并接入'}
                  {state.remoteAgentStatus === 'error' &&
                    `本机内置 Agent 连接异常: ${state.remoteAgentError || '未知错误'}`}
                </div>
              )}

              <p className="text-[11px] text-slate-500 dark:text-slate-400">
                切换后若远程 Server 开启了密码保护，会在主窗口弹出登录页，登录态与 Agent Token 将自动同步至本机 Agent 与系统托盘菜单。
              </p>
            </div>
          )}

          <div className="space-y-2 pt-1">
            <label className="flex items-center gap-2 text-xs text-slate-700 dark:text-slate-300 cursor-pointer">
              <input
                type="checkbox"
                checked={openHubInApp}
                onChange={(e) => setOpenHubInApp(e.target.checked)}
                className="rounded accent-indigo-600"
              />
              在 AgyHub 应用内独立原生窗口打开 Hub（取消勾选则调用系统默认浏览器）
            </label>
            <label className="flex items-center gap-2 text-xs text-slate-700 dark:text-slate-300 cursor-pointer">
              <input
                type="checkbox"
                checked={minimizeToTray}
                onChange={(e) => setMinimizeToTray(e.target.checked)}
                className="rounded accent-indigo-600"
              />
              关闭主窗口时最小化到系统托盘（保持后台服务与隧道在线）
            </label>
          </div>

          {state.openWindows && state.openWindows.length > 0 && (
            <div className="rounded-xl border border-slate-200 dark:border-slate-800 p-3 space-y-2">
              <div className="text-xs font-medium text-slate-600 dark:text-slate-300">
                当前已打开的应用内 Hub 窗口 ({state.openWindows.length})
              </div>
              <div className="space-y-1.5">
                {state.openWindows.map((win) => (
                  <div
                    key={win.nodeId}
                    className="flex items-center justify-between gap-2 rounded-lg bg-slate-50 dark:bg-slate-950/70 px-3 py-1.5 text-xs"
                  >
                    <span className="truncate font-medium text-slate-800 dark:text-slate-200">
                      {win.title}
                    </span>
                    <div className="flex items-center gap-1.5 shrink-0">
                      <button
                        type="button"
                        onClick={() => void onFocusWindow(win.nodeId)}
                        className="inline-flex items-center gap-1 rounded-md bg-indigo-500/15 px-2 py-0.5 text-[11px] text-indigo-600 dark:text-indigo-300 cursor-pointer"
                      >
                        <ExternalLink className="h-3 w-3" />
                        前置
                      </button>
                      <button
                        type="button"
                        onClick={() => void onCloseWindow(win.nodeId)}
                        className="rounded-md bg-rose-500/15 px-2 py-0.5 text-[11px] text-rose-500 cursor-pointer"
                      >
                        关闭
                      </button>
                    </div>
                  </div>
                ))}
              </div>
            </div>
          )}

          {(error || state.runtimeError) && (
            <div className="rounded-lg bg-rose-500/10 border border-rose-500/20 px-3 py-2 text-xs text-rose-500">
              {error || state.runtimeError}
            </div>
          )}

          <div className="flex justify-end gap-2 pt-2">
            <button
              type="button"
              onClick={onClose}
              className="rounded-xl border border-slate-200 dark:border-slate-700 px-4 py-2 text-xs font-medium text-slate-600 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
            >
              取消
            </button>
            <button
              type="submit"
              disabled={saving}
              className="rounded-xl bg-indigo-600 hover:bg-indigo-500 disabled:opacity-50 px-4 py-2 text-xs font-medium text-white cursor-pointer"
            >
              {saving ? '应用中...' : '应用并保存'}
            </button>
          </div>
        </form>
      </div>
    </div>
  )
}
