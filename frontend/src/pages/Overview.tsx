import { useMemo } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import {
  Activity, AlertTriangle, ArrowUpRight, Boxes, CheckCircle2, Clock, Cpu, Gauge, HardDrive, MemoryStick,
  Network, Server, ShieldAlert, Thermometer, TriangleAlert, Waves, XCircle,
} from 'lucide-react'
import { apiGet, qs } from '@/lib/api'
import { useAppStore } from '@/store/app'
import { useSelectedHost } from '@/hooks/useHosts'
import { useTimeWindow } from '@/hooks/useTimeWindow'
import { useSeries, seriesPoints } from '@/hooks/useSeries'
import { formatBytes, formatBps, formatDuration, formatPct, formatUptime, classForMetric, cn, severityBg } from '@/lib/utils'
import { formatClock, formatRelative, formatShortDate } from '@/lib/time'
import { Button, Card, CardContent, CardHeader, CardTitle, EmptyState, ErrorBanner, PageHeader, Progress, SeverityBadge, Skeleton, StatusDot } from '@/components/ui'
import { Sparkline } from '@/components/Sparkline'
import type { HostSample, OverviewResponse, SeriesResult } from '@/lib/types'

const METRICS = 'cpu_pct,mem_used_pct,swap_used_pct,disk_used_pct,disk_read_bps,disk_write_bps,net_rx_bps,net_tx_bps,load1,temp_c,proc_count,pressure_io'

export function OverviewPage() {
  const navigate = useNavigate()
  const host = useSelectedHost()
  const selectedHostId = useAppStore((s) => s.selectedHostId)
  const w = useTimeWindow()
  const compareHostId = useAppStore((s) => s.compareHostId)
  const compareAt = useAppStore((s) => s.compareAt)
  const mode = useAppStore((s) => s.mode)
  const hostId = host?.id || selectedHostId

  const overviewQ = useQuery({
    queryKey: ['overview', hostId, w.mode, w.at, w.live],
    queryFn: () => apiGet<OverviewResponse>(`/api/v1/hosts/${hostId}/overview${qs({ at: w.at || undefined })}`),
    enabled: !!hostId,
    refetchInterval: w.live ? 5000 : false,
  })

  const seriesQ = useSeries(hostId, METRICS.split(','), w.from, w.to, { enabled: !!hostId })
  const byMetric = useMemo(() => {
    const m: Record<string, SeriesResult> = {}
    for (const s of seriesQ.series) m[s.metric] = s
    return m
  }, [seriesQ.series])

  const cmpOver = useQuery({
    queryKey: ['overview-cmp', compareHostId, compareAt, w.mode],
    queryFn: () => apiGet<OverviewResponse>(`/api/v1/hosts/${compareHostId}/overview${qs({ at: compareAt })}`),
    enabled: w.compareEnabled && !!compareHostId && !!compareAt,
  })

  if (!hostId) {
    return (
      <>
        <PageHeader title="Overview" subtitle="System health and recording status" />
        <EmptyState icon={<Server size={26} />} title="No server selected" description="Add or select a server to see live metrics and history." />
      </>
    )
  }

  const d = overviewQ.data
  const sample = d?.sample || null
  const live = w.live
  const stale = live && d?.has_data && d.sample_age_ms > 30_000
  const lastSeen = host ? Math.max(host.last_heartbeat || 0, host.last_observation || 0) : 0

  const miniavg = (metric: string) => {
    const ser = byMetric[metric]
    if (!ser?.points?.length) return { avg: 0, peak: 0, last: 0, prev: 0, values: [] as number[], count: 0 }
    let sum = 0
    let cnt = 0
    let peak = 0
    for (const p of ser.points) {
      sum += p.avg * p.count
      cnt += p.count
      if (p.max > peak) peak = p.max
    }
    const vals = ser.points.map((p) => p.avg)
    const last = vals[vals.length - 1] || 0
    const prev = vals.length > 1 ? vals[vals.length - 2] : last
    return { avg: cnt ? sum / cnt : 0, peak, last, prev, values: vals, count: cnt }
  }

  const curVal = (metric: string, fromSample: number): number => {
    if (!sample) return 0
    if (fromSample !== undefined && Number.isFinite(fromSample)) return fromSample
    const ser = byMetric[metric]
    const p = ser?.points
    return p?.length ? p[p.length - 1].avg : 0
  }

  // Overall health: derived from active incidents and resource thresholds.
  const activeInc = d?.incidents || []
  const worstInc = activeInc.reduce((worst, inc) => {
    const rank = { emergency: 4, critical: 3, warning: 2, notice: 1, info: 0 } as Record<string, number>
    return (rank[inc.severity] || 0) > (rank[worst || ''] || -1) ? inc.severity : worst
  }, '')
  const healthScore = activeInc.length === 0 ? 'healthy' : worstInc === 'emergency' || worstInc === 'critical' ? 'critical' : 'warning'
  const HealthIcon = healthScore === 'healthy' ? CheckCircle2 : healthScore === 'critical' ? XCircle : AlertTriangle

  const cpu = sample?.cpu_pct ?? 0
  const memPct = sample && sample.mem_total > 0 ? (100 * (sample.mem_total - sample.mem_available)) / sample.mem_total : 0
  const swapPct = sample && sample.swap_total > 0 ? (100 * (sample.swap_total - sample.swap_free)) / sample.swap_total : 0
  const diskPct = sample?.disk_used_pct ?? 0
  const load1 = sample?.load1 ?? 0
  const netRx = sample?.net_rx_bps ?? 0
  const netTx = sample?.net_tx_bps ?? 0
  const temp = sample?.temp_c
  const recordingStatus = w.live
    ? host?.connectivity === 'reporting' ? 'Recording live' : host?.connectivity === 'pending' ? 'Waiting for first batch' : `Recorder ${host?.connectivity}`
    : `Paused — ${mode}`

  const metricCards: {
    key: string; label: string; value: string; secondary?: string; unit?: string; metric?: string; current: number; avg: number; prev: number; peak: number; spark: number[]; warn?: number; crit?: number; to: string; sub?: string; unavailable?: string; icon: any
  }[] = [
    {
      key: 'cpu', label: 'CPU utilization', value: sample ? formatPct(cpu) : '—', metric: 'cpu_pct', current: curVal('cpu_pct', cpu),
      ...pick('cpu_pct', miniavg), warn: 80, crit: 90, to: '/time-machine?metric=cpu', icon: Cpu,
      sub: sample ? `load ${load1.toFixed(2)} · ${host?.cores || '—'} cores` : undefined,
    },
    {
      key: 'mem', label: 'Memory utilization', value: sample ? formatPct(memPct) : '—', metric: 'mem_used_pct', current: curVal('mem_used_pct', memPct),
      ...pick('mem_used_pct', miniavg), warn: 80, crit: 90, to: '/time-machine?metric=memory', icon: MemoryStick,
      sub: sample ? `${formatBytes(sample.mem_used)} used of ${formatBytes(sample.mem_total)}` : undefined,
    },
    {
      key: 'swap', label: 'Swap utilization', value: sample && sample.swap_total > 0 ? formatPct(swapPct) : 'Unavailable', metric: 'swap_used_pct', current: curVal('swap_used_pct', swapPct),
      ...pick('swap_used_pct', miniavg), warn: 40, crit: 70, to: '/time-machine?metric=swap', icon: Waves,
      sub: sample && sample.swap_total > 0 ? `${formatBytes(sample.swap_total - sample.swap_free)} used of ${formatBytes(sample.swap_total)}` : 'No swap configured on host',
      unavailable: sample && sample.swap_total === 0 ? 'No swap device is configured. Enable swap to track swap pressure.' : undefined,
    },
    {
      key: 'disk', label: 'Disk utilization', value: sample ? formatPct(diskPct) : '—', metric: 'disk_used_pct', current: curVal('disk_used_pct', diskPct),
      ...pick('disk_used_pct', miniavg), warn: 85, crit: 95, to: '/storage', icon: HardDrive,
      sub: sample ? `${formatBytes(sample.disk_free_bytes)} free on root filesystem` : undefined,
    },
    {
      key: 'diskio', label: 'Disk I/O', value: sample ? `${formatBps(sample.disk_write_bps)} write` : '—', secondary: sample ? `${formatBps(sample.disk_read_bps)} read` : undefined, metric: 'disk_write_bps',
      current: curVal('disk_write_bps', sample?.disk_write_bps ?? 0), ...pick('disk_write_bps', miniavg), to: '/time-machine?metric=disk_io', icon: Gauge,
      sub: sample ? `${sample.disk_iops.toFixed(0)} IOPS · ${sample.disk_latency_ms.toFixed(2)}ms latency · IO pressure ${sample.pressure_io.toFixed(1)}` : undefined,
    },
    {
      key: 'net', label: 'Network throughput', value: sample ? `${formatBps(netRx)} in` : '—', secondary: sample ? `${formatBps(netTx)} out` : undefined, metric: 'net_rx_bps', current: curVal('net_rx_bps', netRx),
      ...pick('net_rx_bps', miniavg), to: '/network', icon: Network,
      sub: sample ? `${sample.conntrack || 0} conntrack entries` : undefined,
    },
    {
      key: 'load', label: 'System load', value: sample ? load1.toFixed(2) : '—', metric: 'load1', current: curVal('load1', load1),
      ...pick('load1', miniavg), warn: (host?.cores || 4) * 0.9, crit: host?.cores || 4, to: '/time-machine?metric=cpu', icon: Activity,
      sub: sample ? `1m ${sample.load1.toFixed(2)} · 5m ${sample.load5.toFixed(2)} · 15m ${sample.load15.toFixed(2)}` : undefined,
    },
    {
      key: 'temp', label: 'Hardware temperature', value: temp !== undefined && temp !== null ? `${temp.toFixed(1)}°C` : 'Unavailable', metric: 'temp_c', current: temp ?? 0,
      ...pick('temp_c', miniavg), warn: 80, crit: 90, to: '/time-machine?metric=temperature', icon: Thermometer,
      sub: temp !== undefined && temp !== null ? 'Maximum detected thermal sensor' : 'No readable thermal sensors found',
      unavailable: temp === undefined || temp === null ? 'No thermal sensor was readable. Ensure /sys/class/thermal or /sys/class/hwmon is mounted read-only.' : undefined,
    },
    {
      key: 'proc', label: 'Active processes', value: sample ? String(sample.proc_count) : '—', metric: 'proc_count', current: curVal('proc_count', sample?.proc_count ?? 0),
      ...pick('proc_count', miniavg), to: '/processes', icon: Cpu,
      sub: sample ? `Uptime ${formatUptime(sample.uptime_sec)}` : undefined,
    },
  ]

  return (
    <div className="space-y-4">
      <PageHeader
        icon={<Gauge size={18} />}
        title="Overview"
        subtitle={`${host?.display_name || host?.hostname} · ${live ? 'live system state' : `historical state at ${formatClock(w.at || w.at, true)}`} · ${host?.os || 'Linux'}${host?.kernel ? ` · ${host.kernel}` : ''}`}
        actions={
          <div className="flex items-center gap-2">
            <Button variant="secondary" size="sm" onClick={() => navigate('/time-machine')}><Clock size={13} /> Open Time Machine</Button>
            <Button variant="outline" size="sm" onClick={() => navigate('/reports')}>Reports</Button>
          </div>
        }
      />

      {overviewQ.error && <ErrorBanner message={(overviewQ.error as any)?.message || 'Failed to load overview'} onRetry={() => overviewQ.refetch()} />}

      {/* Status row */}
      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        <Card className="p-3.5">
          <div className="flex items-start justify-between">
            <div>
              <div className="text-[10px] font-semibold uppercase tracking-[0.08em] text-muted">Overall system health</div>
              <div className={cn('mt-1.5 flex items-center gap-2 text-lg font-semibold capitalize', healthScore === 'healthy' ? 'text-healthy' : healthScore === 'critical' ? 'text-critical' : 'text-warn')}>
                <HealthIcon size={19} /> {healthScore}
              </div>
              <div className="mt-1 text-[11px] text-muted">
                {activeInc.length === 0 ? 'No active incidents' : `${activeInc.length} active incident${activeInc.length === 1 ? '' : 's'}`}
                {stale ? ' · metrics are stale' : ''}
              </div>
            </div>
            <ShieldAlert size={18} className="text-muted/60" />
          </div>
        </Card>
        <Card className="p-3.5">
          <div className="text-[10px] font-semibold uppercase tracking-[0.08em] text-muted">Recording status</div>
          <div className="mt-1.5 flex items-center gap-2 text-sm font-medium">
            <StatusDot status={host?.connectivity || 'pending'} />
            {recordingStatus}
          </div>
          <div className="mt-1 text-[11px] text-muted">
            {sample ? `Last sample ${live ? `${formatRelative(sample.ts, w.now)} (${formatClock(sample.ts)})` : formatClock(sample.ts, true)}` : 'No samples recorded yet'}
          </div>
          <div className="mt-1 text-[11px] text-muted">
            {live && stale ? 'Data is older than expected — host may be stale or recorder paused.' : `Last contact ${lastSeen ? formatRelative(lastSeen, w.now) : 'never'} · clock offset ${host?.clock_offset_ms || 0} ms`}
          </div>
        </Card>
        <Card className="p-3.5">
          <div className="text-[10px] font-semibold uppercase tracking-[0.08em] text-muted">Uptime</div>
          <div className="mt-1.5 text-lg font-semibold mono">{sample ? formatUptime(sample.uptime_sec) : '—'}</div>
          <div className="mt-1 text-[11px] text-muted">{host?.cpu_model ? `${host.cores || '—'}× ${host.cpu_model}` : 'Hardware details unavailable'}</div>
        </Card>
        <Card className="p-3.5">
          <div className="text-[10px] font-semibold uppercase tracking-[0.08em] text-muted">Workloads</div>
          <div className="mt-1.5 flex flex-wrap gap-x-4 gap-y-1 text-xs">
            <span className="inline-flex items-center gap-1.5"><Boxes size={13} className="text-healthy" /> {d?.containers.running ?? 0} running</span>
            <span className="inline-flex items-center gap-1.5 text-muted"><Boxes size={13} /> {d?.containers.stopped ?? 0} stopped</span>
            {d && d.containers.unhealthy > 0 && <span className="inline-flex items-center gap-1.5 text-critical"><TriangleAlert size={13} /> {d.containers.unhealthy} unhealthy</span>}
          </div>
          <div className="mt-1 text-[11px] text-muted">
            Services: {d?.services.up ?? 0} up · {d?.services.down ?? 0} down · {d?.services.unknown ?? 0} unknown
          </div>
        </Card>
      </div>

      {/* Metric cards */}
      {overviewQ.isLoading && !d ? (
        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
          {Array.from({ length: 6 }).map((_, i) => <Skeleton key={i} className="h-36" />)}
        </div>
      ) : (
        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
          {metricCards.map((m) => {
            const Icon = m.icon
            const delta = m.prev ? ((m.current - m.prev) / Math.abs(m.prev)) * 100 : 0
            const tone = m.crit !== undefined && m.current >= m.crit ? 'text-critical' : m.warn !== undefined && m.current >= m.warn ? 'text-warn' : 'text-fg'
            const ser = m.metric ? byMetric[m.metric] : undefined
            return (
              <Link
                key={m.key}
                to={m.to}
                className="group rounded-lg border border-border bg-panel p-3.5 transition-colors hover:border-brand/50"
                title={`Investigate ${m.label}`}
              >
                <div className="flex items-start justify-between gap-2">
                  <div className="min-w-0">
                    <div className="flex items-center gap-1.5 text-[10px] font-semibold uppercase tracking-[0.08em] text-muted">
                      <Icon size={12} /> {m.label}
                      <ArrowUpRight size={11} className="opacity-0 transition-opacity group-hover:opacity-100" />
                    </div>
                    <div className={cn('mt-1.5 font-semibold tracking-tight mono', m.secondary ? 'text-[15px] leading-5' : 'text-[17px]', tone)}>{m.unavailable ? <span className="text-sm text-muted">{m.value}</span> : m.value}{m.secondary && <div>{m.secondary}</div>}</div>
                    {m.sub && <div className="mt-0.5 text-[11px] text-muted">{m.sub}</div>}
                  </div>
                  <div className="shrink-0 pt-1">
                    <Sparkline
                      data={m.spark}
                      width={104}
                      height={34}
                      color={m.crit !== undefined && m.current >= m.crit ? '#F05252' : m.warn !== undefined && m.current >= m.warn ? '#FBBF24' : '#FF6B21'}
                      max={m.metric === 'cpu_pct' || m.metric === 'mem_used_pct' || m.metric === 'swap_used_pct' || m.metric === 'disk_used_pct' ? 100 : undefined}
                      ariaLabel={`${m.label} sparkline`}
                    />
                  </div>
                </div>
                {m.unavailable ? (
                  <div className="mt-2 rounded border border-dashed border-border px-2 py-1.5 text-[10px] leading-snug text-muted">{m.unavailable}</div>
                ) : (
                  <div className="mt-2.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-[10px] text-muted">
                    <span>avg <span className="mono text-fg">{fmtMetric(m.key, m.avg)}</span></span>
                    <span>peak <span className="mono text-fg">{fmtMetric(m.key, m.peak)}</span></span>
                    <span>prev <span className="mono text-fg">{fmtMetric(m.key, m.prev)}</span></span>
                    {m.warn !== undefined && <span>warn <span className="mono">{fmtThreshold(m.key, m.warn)}</span></span>}
                    {Math.abs(delta) > 0.5 && <span className={cn('mono', delta > 0 ? 'text-warn' : 'text-healthy')}>{delta > 0 ? '▲' : '▼'} {Math.abs(delta).toFixed(1)}%</span>}
                  </div>
                )}
              </Link>
            )
          })}
        </div>
      )}

      {w.compareEnabled && cmpOver.data && (
        <Card>
          <CardHeader>
            <CardTitle>Comparison — {host?.display_name || host?.hostname} at {formatClock(w.anchor, true)} vs {cmpOver.data.host?.display_name || cmpOver.data.host?.hostname} at {formatClock(compareAt, true)}</CardTitle>
          </CardHeader>
          <CardContent className="grid gap-3 sm:grid-cols-2">
            {[
              { title: `A: ${host?.display_name || host?.hostname} @ ${formatClock(w.anchor, true)}`, o: d },
              { title: `B: ${cmpOver.data.host?.display_name || cmpOver.data.host?.hostname} @ ${formatClock(compareAt, true)}`, o: cmpOver.data },
            ].map((side) => (
              <div key={side.title} className="rounded border border-border bg-bg-2 p-3">
                <div className="text-xs font-medium text-brand-2">{side.title}</div>
                {side.o?.sample ? (
                  <div className="mt-2 grid grid-cols-2 gap-2 text-[11px] text-muted">
                    <div>CPU <span className="mono text-fg">{formatPct(side.o.sample.cpu_pct)}</span></div>
                    <div>Mem <span className="mono text-fg">{formatPct(side.o.sample.mem_total ? (100 * (side.o.sample.mem_total - side.o.sample.mem_available)) / side.o.sample.mem_total : 0)}</span></div>
                    <div>Disk <span className="mono text-fg">{formatPct(side.o.sample.disk_used_pct)}</span></div>
                    <div>Procs <span className="mono text-fg">{side.o.sample.proc_count}</span></div>
                    <div>Load <span className="mono text-fg">{side.o.sample.load1.toFixed(2)}</span></div>
                    <div>Incidents <span className="mono text-fg">{side.o.incidents.length}</span></div>
                  </div>
                ) : <div className="mt-2 text-xs text-muted">No recorded sample at this timestamp.</div>}
              </div>
            ))}
          </CardContent>
        </Card>
      )}

      <div className="grid gap-4 xl:grid-cols-3">
        {/* Activity feed */}
        <Card className="xl:col-span-1">
          <CardHeader>
            <CardTitle>Activity feed</CardTitle>
            <Link to="/logs" className="text-[11px] text-brand-2 hover:underline">Logs →</Link>
          </CardHeader>
          <CardContent className="p-0">
            {d?.activity && d.activity.length > 0 ? (
              <div className="divide-y divide-border/50">
                {d.activity.slice(0, 10).map((ev) => (
                  <div key={ev.id} className="flex gap-2.5 px-3.5 py-2.5">
                    <div className="mt-0.5"><SeverityBadge severity={ev.severity} compact /></div>
                    <div className="min-w-0 flex-1">
                      <div className="text-xs text-fg">{ev.title}</div>
                      {ev.summary && <div className="mt-0.5 line-clamp-2 text-[11px] text-muted">{ev.summary}</div>}
                      <div className="mt-0.5 text-[10px] text-muted">{formatShortDate(ev.ts)} · {ev.source}</div>
                    </div>
                  </div>
                ))}
              </div>
            ) : (
              <div className="px-3.5 py-8 text-center text-xs text-muted">No events recorded yet. Activity appears as containers, services, changes and the recorder generate events.</div>
            )}
          </CardContent>
        </Card>

        {/* Active incidents + recent changes */}
        <Card>
          <CardHeader>
            <CardTitle>Active incidents</CardTitle>
            <Link to="/incidents" className="text-[11px] text-brand-2 hover:underline">All incidents →</Link>
          </CardHeader>
          <CardContent className="space-y-2">
            {activeInc.length === 0 && <div className="py-4 text-center text-xs text-muted">No active incidents at this time.</div>}
            {activeInc.slice(0, 5).map((inc) => (
              <Link key={inc.id} to={`/incidents?id=${inc.id}`} className="block rounded border border-border bg-bg-2 p-2.5 hover:border-brand/50">
                <div className="flex items-center justify-between gap-2">
                  <span className="truncate text-xs font-medium text-fg">{inc.title}</span>
                  <SeverityBadge severity={inc.severity} />
                </div>
                <div className="mt-1 flex items-center gap-2 text-[10px] text-muted">
                  <span>{inc.status}</span><span>·</span><span>{formatClock(inc.start_ts, true)}</span>
                  {inc.confidence > 0 && <><span>·</span><span>confidence {inc.confidence}%</span></>}
                </div>
              </Link>
            ))}
            {(d?.recent_changes?.length || 0) > 0 && (
              <div className="mt-3 border-t border-border pt-2.5">
                <div className="mb-1.5 text-[10px] font-semibold uppercase tracking-wider text-muted">Most recent changes</div>
                <div className="space-y-1.5">
                  {d!.recent_changes.slice(0, 4).map((c, i) => (
                    <div key={`${c.ts}-${i}`} className="flex items-start gap-2 text-[11px]">
                      <SeverityBadge severity={c.severity} compact />
                      <div className="min-w-0 flex-1">
                        <div className="truncate text-fg">{c.summary}</div>
                        <div className="text-[10px] text-muted">{formatShortDate(c.ts)} · {c.kind}</div>
                      </div>
                    </div>
                  ))}
                </div>
              </div>
            )}
          </CardContent>
        </Card>

        {/* Resource consumers + storage */}
        <div className="space-y-4">
          <Card>
            <CardHeader>
              <CardTitle>Current resource consumers</CardTitle>
              <Link to="/processes" className="text-[11px] text-brand-2 hover:underline">Processes →</Link>
            </CardHeader>
            <CardContent className="p-0">
              {d?.processes && d.processes.length > 0 ? (
                <div className="overflow-auto">
                  <table className="w-full text-[11px]">
                    <thead className="text-[10px] uppercase text-muted"><tr><th className="px-3 py-1.5 text-left">Process</th><th className="px-2 py-1.5 text-right">CPU</th><th className="px-3 py-1.5 text-right">RSS</th></tr></thead>
                    <tbody>
                      {[...d.processes].sort((a, b) => b.cpu_pct - a.cpu_pct).slice(0, 5).map((p) => (
                        <tr key={`${p.pid}-${p.start_ticks}`} className="border-t border-border/40">
                          <td className="px-3 py-1.5"><span className="text-fg">{p.name}</span> <span className="mono text-muted">#{p.pid}</span></td>
                          <td className={cn('px-2 py-1.5 text-right mono', p.cpu_pct > 50 ? 'text-warn' : 'text-fg')}>{p.cpu_pct.toFixed(1)}%</td>
                          <td className="px-3 py-1.5 text-right mono text-fg">{formatBytes(p.rss_bytes)}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              ) : <div className="px-3.5 py-5 text-center text-xs text-muted">No process snapshot recorded yet (every 15s).</div>}
            </CardContent>
          </Card>
          <Card>
            <CardHeader><CardTitle>Recorder storage</CardTitle></CardHeader>
            <CardContent className="space-y-2 text-[11px]">
              {d && (
                <>
                  <div className="flex justify-between"><span className="text-muted">Database size</span><span className="mono text-fg">{formatBytes(d.storage_usage.total_bytes)}</span></div>
                  <div className="flex justify-between"><span className="text-muted">WAL</span><span className="mono text-fg">{formatBytes(d.storage_usage.wal_bytes)}</span></div>
                  <div className="flex justify-between"><span className="text-muted">Raw samples</span><span className="mono text-fg">{(d.storage_usage.row_counts?.host_samples ?? 0).toLocaleString()}</span></div>
                  <div className="flex justify-between"><span className="text-muted">Logs</span><span className="mono text-fg">{(d.storage_usage.row_counts?.log_entries ?? 0).toLocaleString()}</span></div>
                  <div className="flex justify-between"><span className="text-muted">Incidents</span><span className="mono text-fg">{(d.storage_usage.row_counts?.incidents ?? 0).toLocaleString()}</span></div>
                  <div className="mt-2 rounded border border-border bg-bg-2 p-2 text-[10px] leading-relaxed text-muted">
                    Retention: raw {d.retention_days?.raw ?? '—'}d · 1m {d.retention_days?.['1m'] ?? '—'}d · 15m {d.retention_days?.['15m'] ?? '—'}d · 1h {d.retention_days?.['1h'] ?? '—'}d · logs {d.retention_days?.logs ?? '—'}d · processes {d.retention_days?.processes ?? '—'}d.
                    {d.storage_usage.ceiling_bytes ? ` Storage ceiling: ${formatBytes(d.storage_usage.ceiling_bytes)} (${d.storage_usage.over_ceiling ? 'exceeded — emergency trimming active' : `remaining ${formatBytes(Math.max(0, d.storage_usage.ceiling_bytes - d.storage_usage.total_bytes))}`}).` : ' No storage ceiling configured; retention windows bound disk usage.'}
                  </div>
                </>
              )}
            </CardContent>
          </Card>
        </div>
      </div>

      {/* Filesystems */}
      {d?.filesystems && d.filesystems.length > 0 && (
        <Card>
          <CardHeader>
            <CardTitle>Storage mounts</CardTitle>
            <Link to="/storage" className="text-[11px] text-brand-2 hover:underline">Storage explorer →</Link>
          </CardHeader>
          <CardContent className="grid gap-3 sm:grid-cols-2">
            {d.filesystems.map((f) => (
              <div key={f.mount} className="rounded border border-border bg-bg-2 p-2.5">
                <div className="flex items-center justify-between gap-2 text-xs">
                  <span className="mono text-fg">{f.mount}</span>
                  <span className={cn('mono', f.used_pct >= 95 ? 'text-critical' : f.used_pct >= 85 ? 'text-warn' : 'text-muted')}>{formatPct(f.used_pct)}</span>
                </div>
                <Progress value={f.used_pct} className="mt-2" color={f.used_pct >= 95 ? 'bg-critical' : f.used_pct >= 85 ? 'bg-warn' : 'bg-brand'} />
                <div className="mt-1.5 flex justify-between text-[10px] text-muted">
                  <span>{formatBytes(f.used_bytes)} used of {formatBytes(f.total_bytes)}</span>
                  <span>{formatBytes(f.free_bytes)} free · {f.fs_type}</span>
                </div>
              </div>
            ))}
          </CardContent>
        </Card>
      )}

      {d?.gaps && d.gaps.length > 0 && (
        <Card>
          <CardHeader><CardTitle>Recording gaps (last 24h)</CardTitle></CardHeader>
          <CardContent className="space-y-1.5">
            {d.gaps.map((g, i) => (
              <div key={g.id ?? i} className="flex items-center justify-between rounded border border-warn/30 bg-warn/5 px-2.5 py-1.5 text-[11px]">
                <span className="text-warn">No data recorded</span>
                <span className="mono text-muted">{formatClock(g.start_ts, true)} → {formatClock(g.end_ts, true)} · {formatDuration(g.end_ts - g.start_ts)} · {g.reason}</span>
              </div>
            ))}
          </CardContent>
        </Card>
      )}
    </div>
  )
}

function pick(metric: string, fn: (m: string) => { avg: number; peak: number; last: number; prev: number; values: number[]; count: number }) {
  const r = fn(metric)
  return { avg: r.avg, prev: r.prev, peak: r.peak, spark: r.values }
}

function fmtMetric(key: string, v: number): string {
  if (!Number.isFinite(v)) return '—'
  switch (key) {
    case 'cpu': case 'mem': case 'swap': case 'disk': case 'temp': return key === 'temp' ? `${v.toFixed(1)}°C` : formatPct(v)
    case 'diskio': case 'net': return formatBps(v)
    case 'load': return v.toFixed(2)
    case 'proc': return String(Math.round(v))
    default: return v.toFixed(1)
  }
}
function fmtThreshold(key: string, v: number): string {
  if (['diskio', 'net'].includes(key)) return formatBps(v)
  if (key === 'load' || key === 'proc') return v.toFixed(1)
  if (key === 'temp') return `${v.toFixed(0)}°C`
  return `${v.toFixed(0)}%`
}
