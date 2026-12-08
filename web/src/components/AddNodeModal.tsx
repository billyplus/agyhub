import React, { useState } from 'react'
import { Check, Copy, X } from 'lucide-react'

interface AddNodeModalProps {
  open: boolean
  agentToken?: string
  onClose: () => void
}

export const AddNodeModal: React.FC<AddNodeModalProps> = ({ open, agentToken, onClose }) => {
  const [tab, setTab] = useState<'windows' | 'unix'>('windows')
  const [copied, setCopied] = useState(false)

  if (!open) return null

  const wsProto = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
  const serverUrl = `${wsProto}//${window.location.host}/ws/agent`
  const token = agentToken || '<YOUR_AGENT_TOKEN>'

  const winCmd = `.\\agyhub.exe agent --server "${serverUrl}" --token "${token}" --auto-start`
  const unixCmd = `./agyhub agent --server "${serverUrl}" --token "${token}" --auto-start`
  const cmd = tab === 'windows' ? winCmd : unixCmd

  const copyCmd = async () => {
    await navigator.clipboard.writeText(cmd)
    setCopied(true)
    setTimeout(() => setCopied(false), 1500)
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 backdrop-blur-xs px-4">
      <div className="w-full max-w-xl rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 shadow-2xl">
        <div className="flex items-center justify-between border-b border-slate-200 dark:border-slate-800 px-5 py-4">
          <div>
            <h2 className="text-base font-semibold text-slate-900 dark:text-slate-100">
              接入新节点 (Agent)
            </h2>
            <p className="text-xs text-slate-500 dark:text-slate-400">
              在需要运行 agy --hub 的 Windows / Linux / macOS 机器上执行以下命令即可上线
            </p>
          </div>
          <button
            onClick={onClose}
            className="rounded-lg p-1.5 text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
          >
            <X className="h-5 w-5" />
          </button>
        </div>

        <div className="p-5 space-y-4">
          <div className="flex gap-2">
            <button
              onClick={() => setTab('windows')}
              className={`rounded-lg px-3 py-1.5 text-xs font-medium cursor-pointer transition ${
                tab === 'windows'
                  ? 'bg-indigo-600 text-white'
                  : 'bg-slate-100 dark:bg-slate-800 text-slate-600 dark:text-slate-300'
              }`}
            >
              Windows (PowerShell)
            </button>
            <button
              onClick={() => setTab('unix')}
              className={`rounded-lg px-3 py-1.5 text-xs font-medium cursor-pointer transition ${
                tab === 'unix'
                  ? 'bg-indigo-600 text-white'
                  : 'bg-slate-100 dark:bg-slate-800 text-slate-600 dark:text-slate-300'
              }`}
            >
              Linux / macOS
            </button>
          </div>

          <div className="relative rounded-xl bg-slate-950 border border-slate-800 p-4 font-mono text-xs text-slate-200 break-all">
            {cmd}
            <button
              onClick={copyCmd}
              className="mt-3 inline-flex items-center gap-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 px-2.5 py-1 text-[11px] text-slate-200 cursor-pointer"
            >
              {copied ? <Check className="h-3.5 w-3.5 text-emerald-400" /> : <Copy className="h-3.5 w-3.5" />}
              {copied ? '已复制命令' : '复制命令'}
            </button>
          </div>

          <div className="rounded-xl bg-slate-50 dark:bg-slate-950/60 border border-slate-200 dark:border-slate-800 p-3 text-xs text-slate-600 dark:text-slate-400 space-y-1">
            <p>• <strong>安全建议</strong>：默认仅绑定本机回环地址并采用 <code className="font-mono text-violet-500">tunnel</code> 出站隧道模式与一次性票据校验；公网部署请前置 HTTPS/WSS 反向代理，并通过环境变量 <code className="font-mono text-amber-500">AGYHUB_TOKEN</code> 传入 Token。</p>
            <p>• 默认访问模式为 <code className="font-mono text-violet-500">tunnel</code>（节点无需开放入站端口）；如需局域网/Tailscale 直连反代，可附加 <code className="font-mono text-indigo-500">--access-mode lan_proxy --proxy-bind 0.0.0.0 --proxy-host 192.168.1.20</code></p>
            <p>• 如当前浏览器通过 <code className="font-mono">127.0.0.1</code> 访问，请将命令中的地址改为远程或内网可访问的 Server 地址。</p>
          </div>
        </div>
      </div>
    </div>
  )
}
