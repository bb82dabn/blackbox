import { useEffect } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useAppStore } from '@/store/app'

// useLiveSSE subscribes to the server-sent event stream for the selected host
// while in LIVE mode. It invalidates live queries on each tick so dashboard
// widgets update without polling the whole page.
export function useLiveSSE() {
  const mode = useAppStore((s) => s.mode)
  const hostId = useAppStore((s) => s.selectedHostId)
  const authenticated = useAppStore((s) => s.authenticated)
  const qc = useQueryClient()

  useEffect(() => {
    if (!authenticated || mode !== 'live' || !hostId || typeof EventSource === 'undefined') return
    const es = new EventSource(`/api/v1/stream?host=${encodeURIComponent(hostId)}`)
    const onTick = (ev: MessageEvent) => {
      try {
        const data = JSON.parse(ev.data)
        qc.setQueryData(['sse-tick', hostId], data)
        // Invalidate live queries with a gentle cadence (every tick is 2s).
        qc.invalidateQueries({ queryKey: ['overview', hostId] })
        qc.invalidateQueries({ queryKey: ['hosts'] })
        qc.invalidateQueries({ queryKey: ['incidents'] })
        qc.invalidateQueries({ queryKey: ['notifications'] })
      } catch {
        /* ignore malformed */
      }
    }
    es.addEventListener('tick', onTick as EventListener)
    es.onerror = () => {
      // EventSource reconnects automatically.
    }
    return () => {
      es.removeEventListener('tick', onTick as EventListener)
      es.close()
    }
  }, [authenticated, mode, hostId, qc])
}
