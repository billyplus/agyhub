import React, { useEffect, useState } from 'react'
import { RefreshCw, ShieldCheck, X } from 'lucide-react'
import { api } from '../api'
import type { AuditLogEntry } from '../types'

interface AuditDrawerProps {
  open: boolean
  onClose: () => void
}

export const AuditDrawer: React.FC<AuditDrawerProps> = ({ open, onClose }) => {
  const [logs, setLogs] = useState<AuditLogEntry[]>([])
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')

  const load = async () => {
    setLoading(true)
    setError('')
    try {
      const res = await api.getAuditLogs(150)
      setLogs(res.logs ?? [])
    } catch (err) {
      setError(err instanceof Error ? err.message : '加载审计日志失败')
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    if (open) {
      void load()
    }
  }, [open])

  if (!open) return null

  return (
    <div className="fixed inset-0 z-50 flex justify-end bg-black/50 backdrop-blur-xs">
      <div className="flex h-full w-full max-w-3xl flex-col bg-white dark:bg-slate-900 border-l border-slate-200 dark:border-slate-800 shadow-2xl">
        <div className="flex items-center justify-between border-b border-slate-200 dark:border-slate-800 px-5 py-4">
          <div className="flex items-center gap-2.5">
            <ShieldCheck className="h-5 w-5 text-indigo-500" />
            <div>
              <h2 className="text-base font-semibold text-slate-900 dark:text-slate-100">
                操作审计日志
              </h2>
              <p className="text-xs text-slate-500 dark:text-slate-400">
                持久化记录节点上下线、启停更新、配置变更与登录事件 (SQLite)
              </p>
            </div>
          </div>
          <div className="flex items-center gap-2">
            <button
              onClick={() => void load()}
              disabled={loading}
              className="inline-flex items-center gap-1.5 rounded-lg border border-slate-200 dark:border-slate-700 px-2.5 py-1.5 text-xs text-slate-600 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
            >
              <RefreshCw className={`h-3.5 w-3.5 ${loading ? 'animate-spin' : ''}`} />
              刷新
            </button>
            <button
              onClick={onClose}
              className="rounded-lg p-1.5 text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
            >
              <X className="h-5 w-5" />
            </button>
          </div>
        </div>

        <div className="flex-1 overflow-y-auto p-4 space-y-2">
          {error && (
            <div className="rounded-xl bg-rose-500/10 border border-rose-500/20 px-4 py-2.5 text-xs text-rose-500">
              {error}
            </div>
          )}
          {!loading && logs.length === 0 ? (
            <div className="rounded-xl border border-dashed border-slate-200 dark:border-slate-800 p-10 text-center text-xs text-slate-500">
              暂无审计记录
            </div>
          ) : (
            logs.map((entry) => (
              <div
                key={entry.id}
                className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-slate-200/80 dark:border-slate-800 bg-slate-50 dark:bg-slate-950/60 px-3.5 py-2.5 text-xs"
              >
                <div className="flex items-center gap-2.5 min-w-0">
                  <span
                    className={`inline-block h-2 w-2 shrink-0 rounded-full ${
                      entry.ok ? 'bg-emerald-500' : 'bg-rose-500'
                    }`}
                  />
                  <span className="rounded-md bg-slate-200/70 dark:bg-slate-800 px-2 py-0.5 font-mono text-[11px] font-medium text-slate-700 dark:text-slate-200">
                    {entry.action}
                  </span>
                  {(entry.nodeName || entry.nodeId) && (
                    <span className="truncate font-medium text-slate-800 dark:text-slate-200">
                      {entry.nodeName || entry.nodeId}
                    </span>
                  )}
                  {entry.detail && (
                    <span className="truncate font-mono text-[11px] text-slate-500 dark:text-slate-400">
                      {entry.detail}
                    </span>
                  )}
                </div>
                <div className="flex items-center gap-3 text-[11px] text-slate-400 font-mono shrink-0">
                  <span>{entry.actor}</span>
                  <span>{new Date(entry.timestamp).toLocaleString()}</span>
                </div>
              </div>
            ))
          )}
        </div>
      </div>
    </div>
  )
}
