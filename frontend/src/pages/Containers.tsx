import { useMemo, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useSearchParams } from 'react-router-dom'
import { ArrowLeft, Boxes, ExternalLink, ShieldAlert } from 'lucide-react'
import { apiGet, qs } from '@/lib/api'
import { useAppStore } from '@/store/app'
import { useSelectedHost } from '@/hooks/useHosts'
import { useTimeWindow } from '@/hooks/useTimeWindow'
import { formatClock, formatDateTime, formatShortDate } from '@/lib/time'
import { cn, formatBytes } from '@/lib/utils'
import { Button, Card, CardContent, EmptyState, ErrorBanner, PageHeader, Progress, SeverityBadge, Skeleton, StatusDot } from '@/components/ui'
import { TimeSeriesChart } from '@/components/TimeSeriesChart'
import type { ContainerEvent, ContainerSnapshot, Incident, LogEntry } from '@/lib/types'

export function ContainersPage() {
  const host = useSelectedHost()
  const hostId = useAppStore((s) => s.selectedHostId)
  const w = useTimeWindow()
  const now = useAppStore((s) => s.now)
  const [params, setParams] = useSearchParams()
  const cid = params.get('cid') || ''
  const ts = w.live ? now : w.at || now

  const listQ = useQuery({
    queryKey: ['containers', hostId, w.mode === 'live' ? 'live' : Math.round(ts / 1000), Math.round(w.from / 1000), Math.round(w.to / 1000)],
    queryFn: () => apiGet<{ containers: ContainerSnapshot[]; events: ContainerEvent[]; historical_container_ids: string[] }>(`/api/v1/hosts/${hostId}/containers${qs({ ts: Math.round(ts), from: Math.round(w.from), to: Math.round(w.to) })}`),
    enabled: !!hostId,
    refetchInterval: w.live ? 10_000 : false,
    placeholderData: (p) => p,
  })

  const setCid = (id: string) => {
    const p = new URLSearchParams(params)
    if (id) p.set('cid', id); else p.delete('cid')
    setParams(p, { replace: true })
  }

  const containers = listQ.data?.containers || []
  const events = listQ.data?.events || []
  const historical = listQ.data?.historical_container_ids || []
  const selected = containers.find((c) => c.container_id === cid)
  const selectedName = selected?.name || events.find((e) => e.container_id === cid)?.name || cid

  const detailQ = useQuery({
    queryKey: ['container-detail', hostId, cid, Math.round(w.from / 1000), Math.round(w.to / 1000)],
    queryFn: () => apiGet<{ snapshots: ContainerSnapshot[]; events: ContainerEvent[]; logs: LogEntry[]; incidents: Incident[] }>(`/api/v1/hosts/${hostId}/containers/${encodeURIComponent(cid)}${qs({ from: Math.round(w.from), to: Math.round(w.to) })}`),
    enabled: !!hostId && !!cid,
  })

  const running = containers.filter((c) => c.state === 'running').length
  const unhealthy = containers.filter((c) => c.health === 'unhealthy').length

  if (cid) {
    const snaps = detailQ.data?.snapshots || []
    const x = snaps.map((s) => s.ts)
    const cpuSeries = [{ label: 'CPU %', color: '#FF6B21', values: snaps.map((s) => s.cpu_pct) }]
    const memSeries = [{ label: 'Memory', color: '#60A5FA', values: snaps.map((s) => s.mem_bytes) }]
    const latest = snaps[snaps.length - 1]
    const incidents = detailQ.data?.incidents || []
    return (
      <div className="space-y-4">
        <PageHeader
          icon={<Boxes size={18} />}
          title={selectedName || 'Container'}
          subtitle={`${host?.display_name || host?.hostname} · container ${cid} · historical detail`}
          actions={<Button size="sm" variant="secondary" onClick={() => setCid('')}><ArrowLeft size={13} /> All containers</Button>}
        />
        {detailQ.error && <ErrorBanner message={(detailQ.error as any)?.message || 'Failed to load container detail'} onRetry={() => detailQ.refetch()} />}
        {detailQ.isLoading && !detailQ.data && <div className="space-y-3"><Skeleton className="h-24" /><Skeleton className="h-48" /></div>}
        {detailQ.data && (
          <>
            <Card>
              <CardContent>
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div>
                    <div className="flex items-center gap-2">
                      <StatusDot status={latest?.health === 'unhealthy' ? 'unhealthy' : latest?.state === 'running' ? 'running' : 'exited'} />
                      <span className="text-sm font-semibold">{selectedName}</span>
                      {latest?.health && <span className={cn('rounded border px-1.5 py-0.5 text-[10px] uppercase', latest.health === 'unhealthy' ? 'border-critical/40 text-critical' : 'border-healthy/40 text-healthy')}>{latest.health}</span>}
                    </div>
                    <div className="mono mt-1 text-[11px] text-muted">ID {cid} · image {latest?.image || '—'}</div>
                    <div className="mt-1 text-[11px] text-muted">
                      Compose project: {latest?.compose_project || '—'} · Ports: {latest?.ports || '—'} · Restart policy: {latest?.restart_policy || '—'}
                    </div>
                  </div>
                  {latest && (
                    <div className="grid grid-cols-2 gap-x-4 gap-y-1 text-[11px]">
                      <div><span className="text-muted">State:</span> <span className="text-fg">{latest.state}</span></div>
                      <div><span className="text-muted">Exit code:</span> <span className="mono text-fg">{latest.exit_code}</span></div>
                      <div><span className="text-muted">Restart count:</span> <span className="mono text-fg">{latest.restart_count}</span></div>
                      <div><span className="text-muted">OOM killed:</span> <span className={cn('mono', latest.oom_killed && 'text-critical')}>{latest.oom_killed ? 'yes' : 'no'}</span></div>
                      <div><span className="text-muted">Memory limit:</span> <span className="mono text-fg">{latest.mem_limit ? formatBytes(latest.mem_limit) : 'unlimited'}</span></div>
                      <div><span className="text-muted">CPU limit:</span> <span className="mono text-fg">{latest.cpu_limit ? `${latest.cpu_limit} cores` : 'unlimited'}</span></div>
                    </div>
                  )}
                </div>
                {latest && (
                  <div className="mt-3 grid gap-3 sm:grid-cols-3">
                    <div className="rounded border border-border bg-bg-2 p-2.5">
                      <div className="text-[10px] uppercase text-muted">CPU</div>
                      <div className="mono mt-0.5 text-base font-semibold">{latest.cpu_pct.toFixed(1)}%</div>
                      <Progress value={latest.cpu_pct} max={100 * Math.max(1, latest.cpu_limit || 1)} className="mt-1.5" />
                    </div>
                    <div className="rounded border border-border bg-bg-2 p-2.5">
                      <div className="text-[10px] uppercase text-muted">Memory</div>
                      <div className="mono mt-0.5 text-base font-semibold">{formatBytes(latest.mem_bytes)}</div>
                      <Progress value={latest.mem_bytes} max={latest.mem_limit || latest.mem_bytes || 1} className="mt-1.5" color={latest.mem_limit && latest.mem_bytes / latest.mem_limit > 0.9 ? 'bg-critical' : 'bg-info'} />
                      {latest.mem_limit > 0 && <div className="mt-1 text-[10px] text-muted">{((latest.mem_bytes / latest.mem_limit) * 100).toFixed(1)}% of {formatBytes(latest.mem_limit)}</div>}
                    </div>
                    <div className="rounded border border-border bg-bg-2 p-2.5">
                      <div className="text-[10px] uppercase text-muted">Network / block I/O</div>
                      <div className="mono mt-0.5 text-[11px] text-fg">RX {formatBytes(latest.net_rx_bytes)} · TX {formatBytes(latest.net_tx_bytes)}</div>
                      <div className="mono mt-0.5 text-[11px] text-fg">Read {formatBytes(latest.block_read_bytes)} · Write {formatBytes(latest.block_write_bytes)}</div>
                    </div>
                  </div>
                )}
                <div className="mt-2 text-[10px] text-muted">
                  Environment variables, authentication credentials, secret mounts and private configuration contents are never collected.
                </div>
              </CardContent>
            </Card>

            <div className="grid gap-4 lg:grid-cols-2">
              <Card>
                <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Historical CPU ({formatShortDate(w.from)} → {formatShortDate(w.to)})</div>
                <CardContent><TimeSeriesChart x={x} series={cpuSeries} height={180} yLabel="%" tooltipValue={(v) => `${v.toFixed(1)}%`} /></CardContent>
              </Card>
              <Card>
                <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Historical memory</div>
                <CardContent><TimeSeriesChart x={x} series={memSeries} height={180} yLabel="bytes" tooltipValue={(v) => formatBytes(v)} /></CardContent>
              </Card>
            </div>

            <div className="grid gap-4 lg:grid-cols-2">
              <Card>
                <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Lifecycle & health history</div>
                <CardContent className="p-0">
                  {(detailQ.data?.events?.length || 0) === 0 && <div className="px-3.5 py-6 text-center text-xs text-muted">No lifecycle events recorded in this range.</div>}
                  <div className="max-h-[280px] divide-y divide-border/40 overflow-auto">
                    {detailQ.data?.events?.map((e, i) => (
                      <div key={`${e.ts}-${e.action}-${i}`} className="flex items-start gap-2 px-3.5 py-2 text-[11px]">
                        <span className="mono shrink-0 text-muted">{formatClock(e.ts, true)}</span>
                        <SeverityBadge severity={e.severity} compact />
                        <div className="min-w-0"><div className="text-fg">{e.summary}</div><div className="text-[10px] text-muted">action {e.action} · image {e.image || '—'}{e.exit_code ? ` · exit ${e.exit_code}` : ''}</div></div>
                      </div>
                    ))}
                  </div>
                </CardContent>
              </Card>
              <Card>
                <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Loginless logs & related incidents</div>
                <CardContent className="space-y-3">
                  {incidents.length > 0 ? incidents.map((inc) => (
                    <a key={inc.id} href={`/incidents?id=${inc.id}`} className="flex items-center justify-between gap-2 rounded border border-border bg-bg-2 px-2.5 py-2 text-xs hover:border-brand/50">
                      <span className="truncate">{inc.title}</span><SeverityBadge severity={inc.severity} />
                    </a>
                  )) : <div className="text-[11px] text-muted">No related incidents in this range.</div>}
                  {(detailQ.data?.logs?.length || 0) === 0 ? <div className="text-[11px] text-muted">No container-tagged logs recorded. Container log ingestion is opt-in and redacted before storage.</div> : (
                    <div className="max-h-[200px] divide-y divide-border/40 overflow-auto rounded border border-border">
                      {detailQ.data!.logs.map((l) => (
                        <div key={l.id} className="px-2.5 py-1.5 text-[10px]">
                          <span className="mono text-muted">{formatClock(l.ts)}</span> <SeverityBadge severity={l.severity} compact /> <span className="mono text-fg">{l.message}</span>
                        </div>
                      ))}
                    </div>
                  )}
                </CardContent>
              </Card>
            </div>
          </>
        )}
      </div>
    )
  }

  return (
    <div className="space-y-4">
      <PageHeader
        icon={<Boxes size={18} />}
        title="Containers"
        subtitle={host ? `${host.display_name || host.hostname} · ${w.live ? 'current state' : `state at ${formatDateTime(ts)}`}` : 'Docker container state and history'}
      />
      {!hostId && <EmptyState icon={<Boxes size={24} />} title="No server selected" description="Select a server from the selector above." />}
      {listQ.error && <ErrorBanner message={(listQ.error as any)?.message || 'Failed to load containers'} onRetry={() => listQ.refetch()} />}
      <div className="flex flex-wrap items-center gap-4 text-xs text-muted">
        <span><span className="mono text-fg">{containers.length}</span> containers</span>
        <span><span className="mono text-healthy">{running}</span> running</span>
        <span><span className="mono text-muted">{containers.length - running}</span> stopped/exited</span>
        <span className={unhealthy > 0 ? 'text-critical' : ''}><span className="mono">{unhealthy}</span> unhealthy</span>
        <span className="ml-auto text-[10px]">Read-only allowlisted Docker Engine API · no env/secret data collected</span>
      </div>

      {listQ.isLoading && !listQ.data && <div className="grid gap-3 md:grid-cols-2"><Skeleton className="h-32" /><Skeleton className="h-32" /></div>}
      {!listQ.isLoading && containers.length === 0 && (
        <EmptyState icon={<Boxes size={24} />} title="No containers observed" description="Docker monitoring is optional and uses a read-only allowlist of Engine API GET endpoints (containers, inspect, stats, events). If Docker is unavailable, remaining host metrics still work. Historical containers that existed earlier in the selected window appear below." />
      )}
      <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
        {containers.map((c) => (
          <button key={c.container_id} type="button" onClick={() => setCid(c.container_id)} className="block w-full rounded-lg border border-border bg-panel p-3.5 text-left hover:border-brand/50">
            <div className="flex items-start justify-between gap-2">
              <div className="min-w-0">
                <div className="flex items-center gap-2"><StatusDot status={c.health === 'unhealthy' ? 'unhealthy' : c.state === 'running' ? 'running' : 'exited'} /><span className="truncate text-sm font-medium text-fg">{c.name}</span></div>
                <div className="mt-1 truncate text-[11px] text-muted">{c.image}</div>
                <div className="mono mt-0.5 text-[10px] text-muted">{c.container_id} {c.compose_project ? `· ${c.compose_project}` : ''}</div>
              </div>
              <div className="flex shrink-0 flex-col items-end gap-1">
                <span className={cn('rounded border px-1.5 py-0.5 text-[10px] uppercase', c.state === 'running' ? 'border-healthy/40 text-healthy' : 'border-border text-muted')}>{c.state}</span>
                {c.health && <span className={cn('rounded border px-1.5 py-0.5 text-[10px] uppercase', c.health === 'unhealthy' ? 'border-critical/40 bg-critical/10 text-critical' : 'border-border text-muted')}>{c.health}</span>}
              </div>
            </div>
            <div className="mt-3 grid grid-cols-2 gap-2 text-[11px]">
              <div><span className="text-muted">CPU</span> <span className="mono text-fg">{c.cpu_pct.toFixed(1)}%</span></div>
              <div><span className="text-muted">Memory</span> <span className="mono text-fg">{formatBytes(c.mem_bytes)}{c.mem_limit > 0 ? ` / ${formatBytes(c.mem_limit)}` : ''}</span></div>
              <div><span className="text-muted">Restarts</span> <span className={cn('mono', c.restart_count > 0 && 'text-warn')}>{c.restart_count}</span></div>
              <div><span className="text-muted">Exit</span> <span className={cn('mono', c.exit_code !== 0 && c.state !== 'running' && 'text-critical')}>{c.exit_code}</span></div>
            </div>
            {c.oom_killed && <div className="mt-1.5 inline-flex items-center gap-1 rounded border border-critical/40 bg-critical/10 px-1.5 py-0.5 text-[10px] text-critical"><ShieldAlert size={11} /> OOM killed</div>}
            <div className="mt-2 flex flex-wrap gap-2 text-[10px] text-muted">
              {c.ports && <span>Ports: {c.ports}</span>}
              {c.compose_project && <span>Compose: {c.compose_project}</span>}
            </div>
          </button>
        ))}
      </div>

      {historical.length > 0 && (
        <Card>
          <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Historical containers no longer present ({historical.length})</div>
          <CardContent className="flex flex-wrap gap-2">
            {historical.map((id) => {
              const ev = events.find((e) => e.container_id === id)
              return (
                <Button key={id} size="sm" variant="outline" onClick={() => setCid(id)}>
                  <Boxes size={12} /> {ev?.name || id} <span className="mono text-[10px] text-muted">{id}</span>
                </Button>
              )
            })}
          </CardContent>
        </Card>
      )}

      {events.length > 0 && (
        <Card>
          <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Recent container lifecycle events</div>
          <CardContent className="p-0">
            <div className="max-h-[260px] divide-y divide-border/40 overflow-auto">
              {events.slice(0, 50).map((e, i) => (
                <button key={`${e.ts}-${e.container_id}-${e.action}-${i}`} type="button" onClick={() => setCid(e.container_id)} className="flex w-full items-start gap-2 px-3.5 py-2 text-left text-[11px] hover:bg-bg-2">
                  <span className="mono shrink-0 text-muted">{formatClock(e.ts, true)}</span>
                  <SeverityBadge severity={e.severity} compact />
                  <span className="min-w-0 flex-1 text-fg">{e.summary}</span>
                  <ExternalLink size={11} className="mt-0.5 text-muted" />
                </button>
              ))}
            </div>
          </CardContent>
        </Card>
      )}
    </div>
  )
}
