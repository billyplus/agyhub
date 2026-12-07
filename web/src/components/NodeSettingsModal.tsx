import React, { useEffect, useState } from 'react'
import { X } from 'lucide-react'
import type { AccessMode, NodeConfigPatch, NodeInfo } from '../types'

interface NodeSettingsModalProps {
  node: NodeInfo | null
  onClose: () => void
  onSave: (nodeId: string, patch: NodeConfigPatch) => Promise<void>
}

export const NodeSettingsModal: React.FC<NodeSettingsModalProps> = ({ node, onClose, onSave }) => {
  const [name, setName] = useState('')
  const [workDir, setWorkDir] = useState('')
  const [hubPort, setHubPort] = useState(18318)
  const [proxyPort, setProxyPort] = useState(18319)
  const [proxyHost, setProxyHost] = useState('')
  const [accessMode, setAccessMode] = useState<AccessMode>('lan_proxy')
  const [autoStart, setAutoStart] = useState(false)
  const [autoRestart, setAutoRestart] = useState(true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    if (node) {
      setName(node.name)
      setWorkDir(node.workDir ?? '')
      setHubPort(node.hubPort || 18318)
      setProxyPort(node.proxyPort || 18319)
      setProxyHost(node.proxyHost ?? '')
      setAccessMode(node.accessMode === 'tunnel' ? 'tunnel' : 'lan_proxy')
      setAutoStart(node.autoStart)
      setAutoRestart(node.autoRestart)
      setError('')
    }
  }, [node])

  if (!node) return null

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    setSaving(true)
    setError('')
    try {
      await onSave(node.id, {
        name: name.trim(),
        workDir: workDir.trim(),
        hubPort: Number(hubPort),
        proxyPort: Number(proxyPort),
        proxyHost: proxyHost.trim(),
        accessMode,
        autoStart,
        autoRestart,
      })
      onClose()
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存失败')
    } finally {
      setSaving(false)
    }
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 backdrop-blur-xs px-4">
      <div className="w-full max-w-lg rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 shadow-2xl">
        <div className="flex items-center justify-between border-b border-slate-200 dark:border-slate-800 px-5 py-4">
          <h2 className="text-base font-semibold text-slate-900 dark:text-slate-100">
            节点配置 · {node.name}
          </h2>
          <button
            onClick={onClose}
            className="rounded-lg p-1.5 text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
          >
            <X className="h-5 w-5" />
          </button>
        </div>

        <form onSubmit={handleSubmit} className="p-5 space-y-4 text-sm">
          <div>
            <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1">
              节点显示名称
            </label>
            <input
              type="text"
              value={name}
              onChange={(e) => setName(e.target.value)}
              required
              className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-950 px-3 py-2 text-slate-900 dark:text-slate-100 focus:border-indigo-500 focus:outline-none"
            />
          </div>

          <div>
            <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1">
              工作目录（可选，修改后下次重启 agy 生效）
            </label>
            <input
              type="text"
              value={workDir}
              onChange={(e) => setWorkDir(e.target.value)}
              placeholder="例如 C:\\projects 或 /home/user/projects"
              className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-950 px-3 py-2 font-mono text-xs text-slate-900 dark:text-slate-100 focus:border-indigo-500 focus:outline-none"
            />
          </div>

          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1">
                本地 Hub 端口
              </label>
              <input
                type="number"
                value={hubPort}
                onChange={(e) => setHubPort(Number(e.target.value))}
                min={1024}
                max={65535}
                className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-950 px-3 py-2 font-mono text-xs text-slate-900 dark:text-slate-100 focus:border-indigo-500 focus:outline-none"
              />
            </div>
            <div>
              <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1">
                LAN 代理端口
              </label>
              <input
                type="number"
                value={proxyPort}
                onChange={(e) => setProxyPort(Number(e.target.value))}
                min={1024}
                max={65535}
                className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-950 px-3 py-2 font-mono text-xs text-slate-900 dark:text-slate-100 focus:border-indigo-500 focus:outline-none"
              />
            </div>
          </div>

          <div>
            <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1">
              通告访问 IP / 域名（留空则自动探测局域网 IP）
            </label>
            <input
              type="text"
              value={proxyHost}
              onChange={(e) => setProxyHost(e.target.value)}
              placeholder="例如 192.168.1.20 或 tailscale-hostname"
              className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-950 px-3 py-2 font-mono text-xs text-slate-900 dark:text-slate-100 focus:border-indigo-500 focus:outline-none"
            />
          </div>

          <div>
            <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1.5">
              打开 Hub 访问方式
            </label>
            <div className="grid grid-cols-2 gap-2">
              <button
                type="button"
                onClick={() => setAccessMode('lan_proxy')}
                className={`rounded-xl border px-3 py-2 text-left text-xs transition cursor-pointer ${
                  accessMode === 'lan_proxy'
                    ? 'border-indigo-500 bg-indigo-500/10 text-indigo-600 dark:text-indigo-300'
                    : 'border-slate-200 dark:border-slate-700 text-slate-600 dark:text-slate-300'
                }`}
              >
                <div className="font-medium">LAN 直连代理</div>
                <div className="text-[11px] opacity-75">最低延迟 · 需局域网/Tailscale 可达</div>
              </button>
              <button
                type="button"
                onClick={() => setAccessMode('tunnel')}
                className={`rounded-xl border px-3 py-2 text-left text-xs transition cursor-pointer ${
                  accessMode === 'tunnel'
                    ? 'border-violet-500 bg-violet-500/10 text-violet-600 dark:text-violet-300'
                    : 'border-slate-200 dark:border-slate-700 text-slate-600 dark:text-slate-300'
                }`}
              >
                <div className="font-medium">
                  yamux 反向隧道 {node.tunnelPort ? `(:${node.tunnelPort})` : ''}
                </div>
                <div className="text-[11px] opacity-75">穿透 NAT · 无需节点开入站端口</div>
              </button>
            </div>
          </div>

          <div className="flex flex-col gap-2 pt-1">
            <label className="inline-flex items-center gap-2 text-xs text-slate-700 dark:text-slate-300 cursor-pointer">
              <input
                type="checkbox"
                checked={autoStart}
                onChange={(e) => setAutoStart(e.target.checked)}
                className="rounded accent-indigo-600"
              />
              Agent 启动时自动拉起 agy --hub
            </label>
            <label className="inline-flex items-center gap-2 text-xs text-slate-700 dark:text-slate-300 cursor-pointer">
              <input
                type="checkbox"
                checked={autoRestart}
                onChange={(e) => setAutoRestart(e.target.checked)}
                className="rounded accent-indigo-600"
              />
              agy 意外退出时自动指数退避重启
            </label>
          </div>

          {error && (
            <div className="rounded-lg bg-rose-500/10 border border-rose-500/20 px-3 py-2 text-xs text-rose-500">
              {error}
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
              {saving ? '保存中...' : '保存配置'}
            </button>
          </div>
        </form>
      </div>
    </div>
  )
}
