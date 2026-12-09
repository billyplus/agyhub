import { useEffect, useRef, useState } from 'react'
import type { ExtensionsConfig, LogEntry, NodeInfo, UIEvent } from '../types'

interface UseAgyHubWSResult {
  nodes: NodeInfo[]
  connected: boolean
  setNodes: React.Dispatch<React.SetStateAction<NodeInfo[]>>
}

export function useAgyHubWS(
  enabled: boolean,
  onNodeLog?: (nodeId: string, entry: LogEntry) => void,
  onExtensionsUpdated?: (cfg: ExtensionsConfig) => void,
): UseAgyHubWSResult {
  const [nodes, setNodes] = useState<NodeInfo[]>([])
  const [connected, setConnected] = useState(false)
  const logHandlerRef = useRef(onNodeLog)
  logHandlerRef.current = onNodeLog
  const extHandlerRef = useRef(onExtensionsUpdated)
  extHandlerRef.current = onExtensionsUpdated

  useEffect(() => {
    if (!enabled) {
      setConnected(false)
      return
    }

    let cancelled = false
    let ws: WebSocket | null = null
    let reconnectTimer: number | undefined

    const connect = () => {
      if (cancelled) return
      const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
      const wsUrl = `${proto}//${window.location.host}/ws/ui`
      ws = new WebSocket(wsUrl)

      ws.onopen = () => {
        if (!cancelled) setConnected(true)
      }

      ws.onmessage = (event) => {
        try {
          const ev = JSON.parse(event.data) as UIEvent
          if (ev.type === 'nodes_snapshot' && ev.nodes) {
            setNodes(ev.nodes)
          } else if (ev.type === 'node_updated' && ev.node) {
            const updated = ev.node
            setNodes((prev) => {
              const exists = prev.some((n) => n.id === updated.id)
              const next = exists
                ? prev.map((n) => (n.id === updated.id ? updated : n))
                : [...prev, updated]
              return sortNodes(next)
            })
          } else if (ev.type === 'node_removed' && ev.nodeId) {
            setNodes((prev) => prev.filter((n) => n.id !== ev.nodeId))
          } else if (ev.type === 'node_log' && ev.nodeId && ev.log) {
            logHandlerRef.current?.(ev.nodeId, ev.log)
          } else if (ev.type === 'extensions_updated' && ev.extensions) {
            extHandlerRef.current?.(ev.extensions)
          }
        } catch {
          // ignore malformed frames
        }
      }

      ws.onclose = () => {
        if (cancelled) return
        setConnected(false)
        reconnectTimer = window.setTimeout(connect, 2000)
      }

      ws.onerror = () => {
        ws?.close()
      }
    }

    connect()

    return () => {
      cancelled = true
      if (reconnectTimer !== undefined) {
        window.clearTimeout(reconnectTimer)
      }
      ws?.close()
    }
  }, [enabled])

  return { nodes, connected, setNodes }
}

function sortNodes(list: NodeInfo[]): NodeInfo[] {
  return [...list].sort((a, b) => {
    if (a.online !== b.online) return a.online ? -1 : 1
    if (a.name !== b.name) return a.name.localeCompare(b.name)
    return a.id.localeCompare(b.id)
  })
}
