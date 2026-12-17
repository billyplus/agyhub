import React, { useEffect, useId, useRef, useState } from 'react'
import { Activity, Palette, Puzzle, ShieldAlert, Tag, X } from 'lucide-react'
import type { ExtensionsConfig } from '../types'

interface ExtensionsModalProps {
  open: boolean
  config: ExtensionsConfig | null
  onClose: () => void
  onSave: (cfg: ExtensionsConfig) => Promise<ExtensionsConfig>
}

interface ThemePresetMeta {
  id: string
  label: string
  desc: string
  bg: string
  card: string
  accent: string
  glass?: boolean
}

const THEME_PRESETS: ThemePresetMeta[] = [
  { id: 'default', label: '原生默认', desc: '保留原生配色', bg: '#101010', card: '#191919', accent: '#007acc' },
  { id: 'liquid-glass', label: 'Liquid Glass', desc: '液态玻璃高对比暗色', bg: '#121317', card: '#292A2E', accent: '#AAC7FF', glass: true },
  { id: 'midnight', label: '深空蓝黑', desc: '深邃护眼蓝黑', bg: '#0b1120', card: '#111827', accent: '#38bdf8' },
  { id: 'catppuccin-mocha', label: 'Catppuccin', desc: '柔和暖紫暗色', bg: '#1e1e2e', card: '#313244', accent: '#cba6f7' },
  { id: 'nord', label: 'Nord 极光', desc: '北欧低饱和冷灰', bg: '#2e3440', card: '#3b4252', accent: '#88c0d0' },
  { id: 'tokyo-night', label: 'Tokyo Night', desc: '经典深蓝夜色', bg: '#1a1b26', card: '#24283b', accent: '#7aa2f7' },
  { id: 'soft-light', label: '柔光浅色', desc: '纸质暖白护眼', bg: '#f7f6f2', card: '#ffffff', accent: '#2563eb' },
]

function defaultConfig(): ExtensionsConfig {
  return {
    enabled: true,
    plugins: {
      theme: { enabled: true, source: 'builtin', scope: 'global', options: { preset: 'default', fontScale: 100 } },
      'token-hud': {
        enabled: true,
        source: 'builtin',
        scope: 'global',
        options: { position: 'docked-top', warnThreshold: 80, compact: false },
      },
      'node-badge': {
        enabled: true,
        source: 'builtin',
        scope: 'global',
        options: { position: 'docked-top', updateTitle: true, accentBar: true },
      },
    },
  }
}

export const ExtensionsModal: React.FC<ExtensionsModalProps> = ({ open, config, onClose, onSave }) => {
  const dialogRef = useRef<HTMLDialogElement>(null)
  const titleId = useId()

  const [enabled, setEnabled] = useState(true)
  const [themeEnabled, setThemeEnabled] = useState(true)
  const [themePreset, setThemePreset] = useState('default')
  const [fontScale, setFontScale] = useState(100)

  const [hudEnabled, setHudEnabled] = useState(true)
  const [hudPosition, setHudPosition] = useState('docked-top')
  const [hudWarnThreshold, setHudWarnThreshold] = useState(80)
  const [hudCompact, setHudCompact] = useState(false)

  const [badgeEnabled, setBadgeEnabled] = useState(true)
  const [badgePosition, setBadgePosition] = useState('docked-top')
  const [badgeUpdateTitle, setBadgeUpdateTitle] = useState(true)
  const [badgeAccentBar, setBadgeAccentBar] = useState(true)

  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    const src = config ?? defaultConfig()
    setEnabled(src.enabled)

    const theme = src.plugins?.theme
    setThemeEnabled(theme?.enabled ?? true)
    setThemePreset(String(theme?.options?.preset ?? 'default'))
    setFontScale(Number(theme?.options?.fontScale ?? 100))

    const hud = src.plugins?.['token-hud']
    setHudEnabled(hud?.enabled ?? true)
    setHudPosition(String(hud?.options?.position ?? 'docked-top'))
    setHudWarnThreshold(Number(hud?.options?.warnThreshold ?? 80))
    setHudCompact(Boolean(hud?.options?.compact ?? false))

    const badge = src.plugins?.['node-badge']
    setBadgeEnabled(badge?.enabled ?? true)
    setBadgePosition(String(badge?.options?.position ?? 'docked-top'))
    setBadgeUpdateTitle(badge?.options?.updateTitle !== false)
    setBadgeAccentBar(badge?.options?.accentBar !== false)
    setError('')
  }, [config, open])

  useEffect(() => {
    const dialog = dialogRef.current
    if (!dialog) return
    if (open && !dialog.open) {
      dialog.showModal()
    } else if (!open && dialog.open) {
      dialog.close()
    }
  }, [open])

  // Pointer-position outside-click fallback for browsers without native <dialog closedby="any"> (e.g. Safari).
  useEffect(() => {
    const dialog = dialogRef.current
    if (!dialog || 'closedBy' in HTMLDialogElement.prototype) return

    const isOutside = (e: PointerEvent) => {
      const r = dialog.getBoundingClientRect()
      return e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom
    }
    let pressedOutside = false
    const onDown = (e: PointerEvent) => {
      pressedOutside = isOutside(e)
    }
    const onUp = (e: PointerEvent) => {
      if (pressedOutside && isOutside(e)) {
        dialog.close()
      }
      pressedOutside = false
    }
    dialog.addEventListener('pointerdown', onDown)
    dialog.addEventListener('pointerup', onUp)
    return () => {
      dialog.removeEventListener('pointerdown', onDown)
      dialog.removeEventListener('pointerup', onUp)
    }
  }, [])

  const handleClose = () => {
    const dialog = dialogRef.current
    if (dialog) dialog.returnValue = ''
    onClose()
  }

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    setSaving(true)
    setError('')
    try {
      await onSave({
        enabled,
        plugins: {
          theme: {
            enabled: themeEnabled,
            source: 'builtin',
            scope: 'global',
            options: {
              preset: themePreset,
              fontScale,
            },
          },
          'token-hud': {
            enabled: hudEnabled,
            source: 'builtin',
            scope: 'global',
            options: {
              position: hudPosition,
              warnThreshold: hudWarnThreshold,
              compact: hudCompact,
            },
          },
          'node-badge': {
            enabled: badgeEnabled,
            source: 'builtin',
            scope: 'global',
            options: {
              position: badgePosition,
              updateTitle: badgeUpdateTitle,
              accentBar: badgeAccentBar,
            },
          },
        },
      })
      onClose()
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存失败')
    } finally {
      setSaving(false)
    }
  }

  return (
    <dialog
      ref={dialogRef}
      aria-labelledby={titleId}
      onClose={handleClose}
      {...({ closedby: 'any' } as Record<string, string>)}
      className="m-auto w-[min(94vw,42rem)] max-h-[88vh] rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 p-0 text-slate-900 dark:text-slate-100 shadow-2xl backdrop:bg-slate-950/65 backdrop:backdrop-blur-xs open:flex open:flex-col overflow-hidden"
    >
      <div className="flex items-center justify-between gap-3 border-b border-slate-200 dark:border-slate-800 px-5 py-4">
        <div className="flex items-center gap-2.5">
          <div className="flex h-8 w-8 items-center justify-center rounded-xl bg-indigo-500/15 text-indigo-600 dark:text-indigo-400">
            <Puzzle className="h-4 w-4" />
          </div>
          <div>
            <div className="flex items-center gap-2">
              <h1 id={titleId} className="text-base font-semibold">
                页面增强插件
              </h1>
              <span className="rounded-md bg-indigo-500/10 px-1.5 py-0.5 text-[10px] font-medium text-indigo-600 dark:text-indigo-400">
                官方内置 v1
              </span>
              {config?.version && (
                <span className="rounded-md bg-slate-100 dark:bg-slate-800 px-1.5 py-0.5 font-mono text-[10px] text-slate-500">
                  #{config.version}
                </span>
              )}
            </div>
            <p className="text-xs text-slate-500 dark:text-slate-400">
              通过 AgyHub 代理自动注入至所有节点 Hub 页面（浏览器与 Desktop 端同步生效）
            </p>
          </div>
        </div>
        <button
          type="button"
          onClick={() => dialogRef.current?.close()}
          aria-label="关闭页面增强设置"
          className="rounded-lg p-1.5 text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800 hover:text-slate-700 dark:hover:text-slate-200 cursor-pointer"
        >
          <X className="h-4 w-4" />
        </button>
      </div>

      <form onSubmit={handleSubmit} className="flex min-h-0 flex-1 flex-col">
        <div className="flex-1 overflow-y-auto px-5 py-4 space-y-4">
          {/* Master Switch */}
          <div className="flex items-center justify-between gap-4 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 px-4 py-3">
            <div>
              <div className="text-sm font-semibold">启用页面增强注入</div>
              <div className="text-xs text-slate-500 dark:text-slate-400">
                关闭后所有节点均原样直通原生 <code className="font-mono">agy --hub</code> 页面
              </div>
            </div>
            <label className="relative inline-flex cursor-pointer items-center">
              <input
                type="checkbox"
                checked={enabled}
                onChange={(e) => setEnabled(e.target.checked)}
                className="peer sr-only"
                autoFocus
              />
              <span className="h-6 w-11 rounded-full bg-slate-300 dark:bg-slate-700 transition peer-checked:bg-indigo-600 peer-focus-visible:outline-2 peer-focus-visible:outline-indigo-500 after:absolute after:top-0.5 after:left-0.5 after:h-5 after:w-5 after:rounded-full after:bg-white after:transition peer-checked:after:translate-x-5" />
            </label>
          </div>

          <div className={`space-y-4 transition-opacity ${enabled ? 'opacity-100' : 'opacity-50 pointer-events-none'}`}>
            {/* 1. Theme Plugin */}
            <section className="rounded-xl border border-slate-200 dark:border-slate-800 p-4 space-y-3">
              <div className="flex items-center justify-between gap-3">
                <div className="flex items-center gap-2">
                  <Palette className="h-4 w-4 text-violet-500" />
                  <div>
                    <h2 className="text-sm font-semibold">主题定制</h2>
                    <p className="text-xs text-slate-500 dark:text-slate-400">
                      覆盖原生色彩变量与字号缩放，支持在 Hub 页面内临时切换
                    </p>
                  </div>
                </div>
                <input
                  type="checkbox"
                  checked={themeEnabled}
                  onChange={(e) => setThemeEnabled(e.target.checked)}
                  aria-label="启用主题定制插件"
                  className="h-4 w-4 accent-indigo-600 cursor-pointer"
                />
              </div>

              {themeEnabled && (
                <div className="space-y-3 pt-1">
                  <div className="grid grid-cols-2 sm:grid-cols-3 gap-2">
                    {THEME_PRESETS.map((preset) => {
                      const active = themePreset === preset.id
                      return (
                        <button
                          key={preset.id}
                          type="button"
                          onClick={() => setThemePreset(preset.id)}
                          className={`flex items-center gap-2.5 rounded-xl border px-3 py-2 text-left transition cursor-pointer ${
                            active
                              ? 'border-indigo-500 bg-indigo-500/10 ring-1 ring-indigo-500/40'
                              : 'border-slate-200 dark:border-slate-800 hover:bg-slate-50 dark:hover:bg-slate-800/60'
                          }`}
                        >
                          <span
                            className="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg border border-black/15"
                            style={
                              preset.glass
                                ? {
                                    backgroundColor: preset.bg,
                                    backgroundImage:
                                      'radial-gradient(circle at 28% 22%, rgba(62, 144, 255, 0.35), transparent 65%), radial-gradient(circle at 78% 82%, rgba(104, 211, 255, 0.22), transparent 60%)',
                                    borderColor: 'rgba(255, 255, 255, 0.16)',
                                    boxShadow: 'inset 0 1px 0 rgba(255, 255, 255, 0.22)',
                                  }
                                : { backgroundColor: preset.bg }
                            }
                          >
                            <span
                              className="h-3 w-3 rounded-full"
                              style={{ backgroundColor: preset.accent }}
                            />
                          </span>
                          <span className="min-w-0">
                            <span className="block truncate text-xs font-semibold">{preset.label}</span>
                            <span className="block truncate text-[10px] text-slate-500 dark:text-slate-400">
                              {preset.desc}
                            </span>
                          </span>
                        </button>
                      )
                    })}
                  </div>

                  <div className="flex items-center justify-between gap-4 pt-1">
                    <label htmlFor="ext-font-scale" className="text-xs font-medium text-slate-600 dark:text-slate-300">
                      全局字号缩放：<span className="font-mono text-indigo-600 dark:text-indigo-400">{fontScale}%</span>
                    </label>
                    <input
                      id="ext-font-scale"
                      type="range"
                      min={85}
                      max={125}
                      step={5}
                      value={fontScale}
                      onChange={(e) => setFontScale(Number(e.target.value))}
                      className="w-40 accent-indigo-600 cursor-pointer"
                    />
                  </div>
                </div>
              )}
            </section>

            {/* 2. Token HUD Plugin */}
            <section className="rounded-xl border border-slate-200 dark:border-slate-800 p-4 space-y-3">
              <div className="flex items-center justify-between gap-3">
                <div className="flex items-center gap-2">
                  <Activity className="h-4 w-4 text-emerald-500" />
                  <div>
                    <h2 className="text-sm font-semibold">Token 用量 HUD</h2>
                    <p className="text-xs text-slate-500 dark:text-slate-400">
                      以可拖拽悬浮胶囊醒目显示上下文占比、精确 Token 数与拆分进度，支持展开明细
                    </p>
                  </div>
                </div>
                <input
                  type="checkbox"
                  checked={hudEnabled}
                  onChange={(e) => setHudEnabled(e.target.checked)}
                  aria-label="启用 Token 用量 HUD 插件"
                  className="h-4 w-4 accent-indigo-600 cursor-pointer"
                />
              </div>

              {hudEnabled && (
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 pt-1">
                  <label className="block space-y-1">
                    <span className="text-xs font-medium text-slate-600 dark:text-slate-300">默认停靠位置</span>
                    <select
                      value={hudPosition}
                      onChange={(e) => setHudPosition(e.target.value)}
                      className="w-full rounded-lg border border-slate-200 dark:border-slate-700 bg-white dark:bg-slate-950 px-2.5 py-1.5 text-xs"
                    >
                      <option value="docked-top">顶部停靠栏（推荐，不遮挡）</option>
                      <option value="top-right">右上角悬浮</option>
                      <option value="top-center">顶部居中悬浮</option>
                      <option value="bottom-right">右下角悬浮</option>
                    </select>
                  </label>

                  <label className="block space-y-1">
                    <span className="text-xs font-medium text-slate-600 dark:text-slate-300">
                      高占比红色告警阈值：<span className="font-mono text-rose-500">{hudWarnThreshold}%</span>
                    </span>
                    <input
                      type="range"
                      min={50}
                      max={95}
                      step={5}
                      value={hudWarnThreshold}
                      onChange={(e) => setHudWarnThreshold(Number(e.target.value))}
                      className="mt-1.5 w-full accent-indigo-600 cursor-pointer"
                    />
                  </label>

                  <label className="flex items-center gap-2 text-xs text-slate-600 dark:text-slate-300 sm:col-span-2 cursor-pointer">
                    <input
                      type="checkbox"
                      checked={hudCompact}
                      onChange={(e) => setHudCompact(e.target.checked)}
                      className="h-3.5 w-3.5 accent-indigo-600"
                    />
                    默认采用紧凑胶囊模式（隐藏底部迷你进度条）
                  </label>
                </div>
              )}
            </section>

            {/* 3. Node Badge Plugin */}
            <section className="rounded-xl border border-slate-200 dark:border-slate-800 p-4 space-y-3">
              <div className="flex items-center justify-between gap-3">
                <div className="flex items-center gap-2">
                  <Tag className="h-4 w-4 text-sky-500" />
                  <div>
                    <h2 className="text-sm font-semibold">节点标识条</h2>
                    <p className="text-xs text-slate-500 dark:text-slate-400">
                      显示当前节点专属色条与标识徽章，并在浏览器标签页标题标注节点名，多窗口防混淆
                    </p>
                  </div>
                </div>
                <input
                  type="checkbox"
                  checked={badgeEnabled}
                  onChange={(e) => setBadgeEnabled(e.target.checked)}
                  aria-label="启用节点标识条插件"
                  className="h-4 w-4 accent-indigo-600 cursor-pointer"
                />
              </div>

              {badgeEnabled && (
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 pt-1">
                  <label className="block space-y-1">
                    <span className="text-xs font-medium text-slate-600 dark:text-slate-300">徽章位置</span>
                    <select
                      value={badgePosition}
                      onChange={(e) => setBadgePosition(e.target.value)}
                      className="w-full rounded-lg border border-slate-200 dark:border-slate-700 bg-white dark:bg-slate-950 px-2.5 py-1.5 text-xs"
                    >
                      <option value="docked-top">顶部停靠栏（推荐，不遮挡）</option>
                      <option value="top-left">左上角悬浮</option>
                      <option value="top-right">右上角悬浮（Token 面板旁）</option>
                      <option value="bottom-left">左下角悬浮</option>
                    </select>
                  </label>

                  <div className="flex flex-col justify-center gap-2 text-xs text-slate-600 dark:text-slate-300">
                    <label className="flex items-center gap-2 cursor-pointer">
                      <input
                        type="checkbox"
                        checked={badgeUpdateTitle}
                        onChange={(e) => setBadgeUpdateTitle(e.target.checked)}
                        className="h-3.5 w-3.5 accent-indigo-600"
                      />
                      在页面标题前加 <code className="font-mono">[节点名]</code>
                    </label>
                    <label className="flex items-center gap-2 cursor-pointer">
                      <input
                        type="checkbox"
                        checked={badgeAccentBar}
                        onChange={(e) => setBadgeAccentBar(e.target.checked)}
                        className="h-3.5 w-3.5 accent-indigo-600"
                      />
                      在视口顶部显示 2px 节点专属色条
                    </label>
                  </div>
                </div>
              )}
            </section>
          </div>

          <div className="flex items-start gap-2 rounded-xl border border-amber-500/25 bg-amber-500/10 px-3.5 py-2.5 text-xs text-amber-700 dark:text-amber-300">
            <ShieldAlert className="h-4 w-4 shrink-0 mt-0.5" />
            <div>
              修改保存后会自动同步到所有在线 Agent，刷新已打开的 Hub 页面立即生效。若遇异常可在节点 URL 后追加{' '}
              <code className="rounded bg-black/10 dark:bg-white/10 px-1 py-0.5 font-mono">?agyhub_safe_mode=1</code>{' '}
              临时跳过注入。
            </div>
          </div>

          {error && (
            <div className="rounded-xl border border-rose-500/30 bg-rose-500/10 px-3.5 py-2 text-xs text-rose-600 dark:text-rose-300">
              {error}
            </div>
          )}
        </div>

        <div className="flex items-center justify-end gap-2 border-t border-slate-200 dark:border-slate-800 px-5 py-3.5">
          <button
            type="button"
            onClick={() => dialogRef.current?.close()}
            className="rounded-xl border border-slate-200 dark:border-slate-700 px-3.5 py-1.5 text-xs font-medium text-slate-600 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
          >
            取消
          </button>
          <button
            type="submit"
            disabled={saving}
            className="rounded-xl bg-indigo-600 hover:bg-indigo-500 disabled:opacity-50 px-4 py-1.5 text-xs font-medium text-white shadow-xs transition cursor-pointer"
          >
            {saving ? '保存并同步中...' : '保存并同步至所有节点'}
          </button>
        </div>
      </form>
    </dialog>
  )
}
