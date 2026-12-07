import React, { useEffect, useMemo, useRef, useState } from 'react'
import { Check, Copy, Search, Trash2, X } from 'lucide-react'
import type { LogEntry, NodeInfo } from '../types'

interface LogsDrawerProps {
  node: NodeInfo | null
  logs: LogEntry[]
  loading: boolean
  onClose: () => void
  onClear: () => void
}

export const LogsDrawer: React.FC<LogsDrawerProps> = ({
  node,
  logs,
  loading,
  onClose,
  onClear,
}) => {
  const [query, setQuery] = useState('')
  const [autoScroll, setAutoScroll] = useState(true)
  const [copied, setCopied] = useState(false)
  const endRef = useRef<HTMLDivElement>(null)

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase()
    if (!q) return logs
    return logs.filter((l) => l.line.toLowerCase().includes(q))
  }, [logs, query])

  useEffect(() => {
    if (autoScroll && node) {
      endRef.current?.scrollIntoView({ behavior: 'smooth' })
    }
  }, [filtered.length, autoScroll, node])

  if (!node) return null

  const copyAll = async () => {
    const text = filtered.map((l) => `[${new Date(l.timestamp).toLocaleTimeString()}] ${l.line}`).join('\n')
    await navigator.clipboard.writeText(text)
    setCopied(true)
    setTimeout(() => setCopied(false), 1500)
  }

  return (
    <div className="fixed inset-0 z-50 flex justify-end bg-black/50 backdrop-blur-xs">
      <div className="flex h-full w-full max-w-3xl flex-col bg-white dark:bg-slate-900 border-l border-slate-200 dark:border-slate-800 shadow-2xl">
        <div className="flex items-center justify-between border-b border-slate-200 dark:border-slate-800 px-5 py-4">
          <div>
            <h2 className="text-base font-semibold text-slate-900 dark:text-slate-100">
              实时日志 · {node.name}
            </h2>
            <p className="text-xs text-slate-500 dark:text-slate-400">
              {node.os}/{node.arch} · Hub Token 已自动脱敏
            </p>
          </div>
          <button
            onClick={onClose}
            className="rounded-lg p-1.5 text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800 hover:text-slate-700 dark:hover:text-slate-200 cursor-pointer"
          >
            <X className="h-5 w-5" />
          </button>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-slate-200 dark:border-slate-800 px-5 py-2.5 bg-slate-50 dark:bg-slate-950/60">
          <div className="relative flex-1 min-w-[200px]">
            <Search className="absolute left-3 top-1/2 -translate-y-1/2 h-3.5 w-3.5 text-slate-400" />
            <input
              type="text"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="过滤日志关键字..."
              className="w-full rounded-lg border border-slate-200 dark:border-slate-700 bg-white dark:bg-slate-900 pl-8 pr-3 py-1.5 text-xs text-slate-900 dark:text-slate-100 focus:border-indigo-500 focus:outline-none"
            />
          </div>
          <div className="flex items-center gap-2 text-xs">
            <label className="inline-flex items-center gap-1.5 text-slate-600 dark:text-slate-300 cursor-pointer">
              <input
                type="checkbox"
                checked={autoScroll}
                onChange={(e) => setAutoScroll(e.target.checked)}
                className="rounded accent-indigo-600"
              />
              自动滚动
            </label>
            <button
              onClick={copyAll}
              className="inline-flex items-center gap-1 rounded-lg border border-slate-200 dark:border-slate-700 px-2.5 py-1 text-slate-600 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
            >
              {copied ? <Check className="h-3.5 w-3.5 text-emerald-500" /> : <Copy className="h-3.5 w-3.5" />}
              {copied ? '已复制' : '复制'}
            </button>
            <button
              onClick={onClear}
              className="inline-flex items-center gap-1 rounded-lg border border-slate-200 dark:border-slate-700 px-2.5 py-1 text-slate-600 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
            >
              <Trash2 className="h-3.5 w-3.5" />
              清屏
            </button>
          </div>
        </div>

        <div className="flex-1 overflow-y-auto bg-slate-950 p-4 font-mono text-xs leading-relaxed text-slate-200">
          {loading ? (
            <div className="text-slate-400">正在拉取历史日志...</div>
          ) : filtered.length === 0 ? (
            <div className="text-slate-500">暂无日志输出。启动 agy --hub 或执行更新后，日志会实时显示在此处。</div>
          ) : (
            filtered.map((entry) => (
              <div key={`${entry.seq}-${entry.timestamp}`} className="flex gap-3 py-0.5 hover:bg-slate-900/70">
                <span className="shrink-0 text-slate-500 select-none">
                  {new Date(entry.timestamp).toLocaleTimeString()}
                </span>
                <span
                  className={
                    entry.stream === 'stderr'
                      ? 'text-rose-400 break-all'
                      : entry.stream === 'system'
                        ? 'text-sky-400 break-all'
                        : 'text-slate-200 break-all'
                  }
                >
                  {entry.line}
                </span>
              </div>
            ))
          )}
          <div ref={endRef} />
        </div>
      </div>
    </div>
  )
}
