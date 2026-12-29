import { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { GitCompare, Info, LocateFixed } from 'lucide-react'
import { apiGet, qs } from '@/lib/api'
import { useAppStore } from '@/store/app'
import { useSelectedHost } from '@/hooks/useHosts'
import { useTimeWindow } from '@/hooks/useTimeWindow'
import { formatDateTime, formatShortDate } from '@/lib/time'
import { cn } from '@/lib/utils'
import { Card, CardContent, EmptyState, ErrorBanner, PageHeader, Select, SeverityBadge, Skeleton } from '@/components/ui'
import type { Change } from '@/lib/types'

export function ChangesPage() {
  const navigate = useNavigate()
  const host = useSelectedHost()
  const hostId = useAppStore((s) => s.selectedHostId)
  const w = useTimeWindow()
  const setHistorical = useAppStore((s) => s.setHistorical)
  const setRange = useAppStore((s) => s.setRange)
  const [kind, setKind] = useState('')
  const q = useQuery({
    queryKey: ['changes', hostId, Math.round(w.from / 1000), Math.round(w.to / 1000), kind],
    queryFn: () => apiGet<{ changes: Change[] }>(`/api/v1/changes${qs({ host: hostId, from: Math.round(w.from), to: Math.round(w.to), kind: kind || undefined, limit: 500 })}`),
    enabled: !!hostId,
    refetchInterval: w.live ? 30_000 : false,
  })
  const changes = q.data?.changes || []
  const kinds = Array.from(new Set(changes.map((c) => c.kind))).sort()
  const grouped: Record<string, Change[]> = {}
  for (const c of changes) {
    const day = formatShortDate(c.ts).split(',')[0]
    ;(grouped[day] ||= []).push(c)
  }
  const jump = (ts: number) => {
    setRange('15m')
    setHistorical(ts)
    navigate('/time-machine')
  }
  return (
    <div className="space-y-4">
      <PageHeader
        icon={<GitCompare size={18} />}
        title="Changes"
        subtitle={host ? `${host.display_name || host.hostname} · configuration, package, service, container and reboot changes` : 'Change history that may explain later failures'}
        actions={
          <Select value={kind} onChange={(e) => setKind(e.target.value)} aria-label="Change kind">
            <option value="">All change kinds</option>
            {kinds.map((k) => <option key={k} value={k}>{k}</option>)}
          </Select>
        }
      />
      {!hostId && <EmptyState icon={<GitCompare size={24} />} title="No server selected" description="Select a server from the selector above." />}
      {q.error && <ErrorBanner message={(q.error as any)?.message || 'Failed to load changes'} onRetry={() => q.refetch()} />}
      <div className="flex items-start gap-2 rounded border border-border bg-bg-2 px-3 py-2 text-[11px] leading-relaxed text-muted">
        <Info size={13} className="mt-0.5 shrink-0 text-info" />
        <div>
          Configuration-file monitoring records <b className="text-fg">metadata only</b> (mtime/size/inode) by default — file contents and secret values are never stored. Authorized paths are configured with <code className="mono">BLACKBOX_CHANGE_PATHS</code>. Package installs/upgrades (dpkg log), kernel updates, reboots, systemd service transitions, Docker image changes and container lifecycle events are tracked automatically. Records in this window: {changes.length}.
        </div>
      </div>
      {q.isLoading && !q.data && <div className="space-y-2"><Skeleton className="h-14" /><Skeleton className="h-14" /></div>}
      {!q.isLoading && changes.length === 0 && <EmptyState icon={<GitCompare size={24} />} title="No changes recorded in this range" description="Expand the global time range or configure authorized change paths. Changes are correlated with incidents to help explain failures." />}
      {Object.entries(grouped).map(([day, list]) => (
        <div key={day}>
          <div className="mb-1.5 text-[10px] font-semibold uppercase tracking-wider text-muted">{day}</div>
          <Card>
            <CardContent className="divide-y divide-border/40 p-0">
              {list.map((c, i) => (
                <div key={`${c.id ?? i}-${c.ts}`} className="flex items-start gap-3 px-3.5 py-2.5 text-xs">
                  <div className="mono w-[82px] shrink-0 text-[10px] text-muted">{new Date(c.ts).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false })}</div>
                  <SeverityBadge severity={c.severity} />
                  <div className="min-w-0 flex-1">
                    <div className="text-fg">{c.summary}</div>
                    <div className="mt-0.5 flex flex-wrap items-center gap-x-2 text-[10px] text-muted">
                      <span className="rounded border border-border px-1 uppercase">{c.kind}</span>
                      {c.entity && <span className="mono">{c.entity}</span>}
                      {c.source && <span>via {c.source}</span>}
                      {c.before && c.after && <span>before: <span className="mono text-fg">{c.before}</span> → after: <span className="mono text-fg">{c.after}</span></span>}
                    </div>
                  </div>
                  <button type="button" onClick={() => jump(c.ts)} className="shrink-0 text-muted hover:text-brand-2" title="Show in Time Machine"><LocateFixed size={13} /></button>
                </div>
              ))}
            </CardContent>
          </Card>
        </div>
      ))}
    </div>
  )
}
