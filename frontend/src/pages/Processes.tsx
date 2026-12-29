import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Cpu, Search } from 'lucide-react'
import { apiGet, qs } from '@/lib/api'
import { useAppStore } from '@/store/app'
import { useSelectedHost } from '@/hooks/useHosts'
import { useTimeWindow } from '@/hooks/useTimeWindow'
import { formatClock, formatDateTime } from '@/lib/time'
import { cn, formatBytes } from '@/lib/utils'
import { Card, CardContent, EmptyState, ErrorBanner, PageHeader, Select, Skeleton, StatusDot } from '@/components/ui'
import type { ProcessSample } from '@/lib/types'

export function ProcessesPage() {
  const host = useSelectedHost()
  const hostId = useAppStore((s) => s.selectedHostId)
  const w = useTimeWindow()
  const now = useAppStore((s) => s.now)
  const [sort, setSort] = useState('rss')
  const [limit, setLimit] = useState(50)
  const [filter, setFilter] = useState('')
  const ts = w.live ? now : w.at || now

  const q = useQuery({
    queryKey: ['processes', hostId, Math.round(ts / 250) * 250, sort, limit],
    queryFn: () => apiGet<{ host_id: string; ts: number; snapshot_ts: number; processes: ProcessSample[]; note: string }>(`/api/v1/hosts/${hostId}/processes${qs({ ts: Math.round(ts), sort, limit })}`),
    enabled: !!hostId,
    placeholderData: (prev) => prev,
    refetchInterval: w.live ? 5000 : false,
  })

  const processes = (q.data?.processes || []).filter((p) => !filter.trim() || `${p.name} ${p.pid} ${p.container_id} ${p.service}`.toLowerCase().includes(filter.toLowerCase()))
  const snapTS = q.data?.snapshot_ts || 0
  const maxRSS = Math.max(1, ...processes.map((p) => p.rss_bytes))

  return (
    <div className="space-y-4">
      <PageHeader
        icon={<Cpu size={18} />}
        title="Processes"
        subtitle={host ? `${host.display_name || host.hostname} · ${w.live ? 'latest snapshot' : `historical snapshot at ${formatDateTime(ts)}`}` : 'Historical process snapshots'}
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <Select value={sort} onChange={(e) => setSort(e.target.value)} aria-label="Sort processes">
              <option value="rss">Sort by memory (RSS)</option>
              <option value="cpu">Sort by CPU</option>
              <option value="name">Sort by name</option>
              <option value="pid">Sort by PID</option>
            </Select>
            <Select value={String(limit)} onChange={(e) => setLimit(Number(e.target.value))} aria-label="Row limit">
              <option value="25">Top 25</option>
              <option value="50">Top 50</option>
              <option value="100">Top 100</option>
              <option value="200">Top 200</option>
            </Select>
          </div>
        }
      />

      {!hostId && <EmptyState icon={<Cpu size={24} />} title="No server selected" description="Choose a server from the selector above." />}
      {q.error && <ErrorBanner message={(q.error as any)?.message || 'Failed to load process snapshot'} onRetry={() => q.refetch()} />}

      <Card>
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/70 px-3.5 py-2.5">
          <div className="flex flex-wrap items-center gap-2 text-[11px] text-muted">
            <span className="inline-flex items-center gap-1 rounded border border-border bg-bg-2 px-2 py-1"><Search size={12} /><input className="w-[160px] bg-transparent text-xs text-fg placeholder:text-muted/70 focus:outline-none" value={filter} onChange={(e) => setFilter(e.target.value)} placeholder="Filter name, PID, container…" /></span>
            {snapTS > 0 && <span>Nearest process snapshot: <span className="mono text-fg">{formatClock(snapTS, true)}</span></span>}
            {ts > 0 && snapTS > 0 && <span>· selected time {formatClock(ts, true)}</span>}
          </div>
          <span className="text-[10px] text-muted">Snapshots are recorded every 15 seconds; values reflect the nearest snapshot at or before the selected time. Command-line arguments and environment variables are never collected.</span>
        </div>
        <CardContent className="p-0">
          {q.isLoading && !q.data && <div className="space-y-2 p-3"><Skeleton className="h-7" /><Skeleton className="h-7" /><Skeleton className="h-7" /></div>}
          {!q.isLoading && processes.length === 0 && (
            <div className="px-4 py-10 text-center text-xs text-muted">
              {snapTS > 0 ? 'No processes match the current filter.' : 'No process snapshot exists at or before this timestamp. BlackBox does not fabricate process activity between snapshots; choose a time inside a recorded interval.'}
            </div>
          )}
          {processes.length > 0 && (
            <div className="overflow-auto">
              <table className="w-full text-xs">
                <thead className="sticky top-0 bg-panel text-[10px] uppercase tracking-wide text-muted">
                  <tr>
                    <th className="border-b border-border px-3 py-2 text-left">Process</th>
                    <th className="border-b border-border px-2 py-2 text-right">PID / PPID</th>
                    <th className="border-b border-border px-2 py-2 text-right">CPU</th>
                    <th className="border-b border-border px-2 py-2 text-right">Resident memory</th>
                    <th className="border-b border-border px-2 py-2 text-left">RSS share</th>
                    <th className="border-b border-border px-2 py-2 text-left">State</th>
                    <th className="border-b border-border px-2 py-2 text-left">Container / service</th>
                    <th className="border-b border-border px-3 py-2 text-right">Disk I/O</th>
                  </tr>
                </thead>
                <tbody>
                  {processes.map((p) => (
                    <tr key={`${p.pid}-${p.start_ticks}`} className="border-b border-border/40 hover:bg-bg-2/50">
                      <td className="px-3 py-1.5">
                        <div className="flex items-center gap-2">
                          <StatusDot status={p.state === 'Z' ? 'critical' : 'healthy'} />
                          <span className="font-medium text-fg">{p.name}</span>
                        </div>
                        <div className="mono mt-0.5 text-[10px] text-muted">start ticks {p.start_ticks}{p.synthetic ? ' · synthetic' : ''}</div>
                      </td>
                      <td className="px-2 py-1.5 text-right mono text-[11px]">{p.pid}<span className="text-muted"> / {p.ppid}</span></td>
                      <td className={cn('px-2 py-1.5 text-right mono', p.cpu_pct >= 80 ? 'text-critical' : p.cpu_pct >= 40 ? 'text-warn' : 'text-fg')}>{p.cpu_pct.toFixed(1)}%</td>
                      <td className="px-2 py-1.5 text-right mono text-fg">{formatBytes(p.rss_bytes)}</td>
                      <td className="w-[110px] px-2 py-1.5">
                        <div className="h-1.5 w-full overflow-hidden rounded-full bg-border/50"><div className="h-full rounded-full bg-info/80" style={{ width: `${Math.min(100, (p.rss_bytes / maxRSS) * 100)}%` }} /></div>
                      </td>
                      <td className="px-2 py-1.5 mono text-muted">{p.state}</td>
                      <td className="px-2 py-1.5 truncate text-[11px] text-muted">{p.container_id || p.service || '—'}</td>
                      <td className="px-3 py-1.5 text-right mono text-[11px] text-muted">{formatBytes(p.io_read_bytes)} / {formatBytes(p.io_write_bytes)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </CardContent>
      </Card>
      <div className="text-[10px] leading-relaxed text-muted">
        Process identity uses PID + start ticks + boot ID to prevent PID reuse from corrupting history. To answer “what was consuming the most memory at 2:17 AM yesterday?”, jump to that timestamp in the global time controls and sort by memory (RSS). Top-N snapshots are retained for 7 days by default.
      </div>
    </div>
  )
}
