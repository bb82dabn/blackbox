import { useEffect, useMemo, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import * as echarts from 'echarts'
import { FolderSearch, HardDrive, Plus, Trash2 } from 'lucide-react'
import { apiDelete, apiGet, apiPost, qs } from '@/lib/api'
import { useAppStore } from '@/store/app'
import { useSelectedHost } from '@/hooks/useHosts'
import { useTimeWindow } from '@/hooks/useTimeWindow'
import { useSeries } from '@/hooks/useSeries'
import { formatDateTime, formatShortDate } from '@/lib/time'
import { cn, formatBytes } from '@/lib/utils'
import { Button, Card, CardContent, EmptyState, ErrorBanner, Field, Input, Modal, PageHeader, Progress, Select, Skeleton } from '@/components/ui'
import { TimeSeriesChart } from '@/components/TimeSeriesChart'
import type { DirectoryConfig, DirectoryUsage, FSSample } from '@/lib/types'

export function StoragePage() {
  const host = useSelectedHost()
  const hostId = useAppStore((s) => s.selectedHostId)
  const user = useAppStore((s) => s.user)
  const w = useTimeWindow()
  const now = useAppStore((s) => s.now)
  const ts = w.live ? now : w.at || now
  const isAdmin = user?.role === 'admin'
  const [mount, setMount] = useState('')
  const [dirOpen, setDirOpen] = useState(false)
  const [dirPath, setDirPath] = useState('')
  const [dirDepth, setDirDepth] = useState(2)
  const [dirInterval, setDirInterval] = useState(900)
  const [err, setErr] = useState('')

  const q = useQuery({
    queryKey: ['storage', hostId, Math.round(w.from / 1000), Math.round(w.to / 1000), Math.round(ts / 1000)],
    queryFn: () => apiGet<{ filesystems: FSSample[]; directory_usage: DirectoryUsage[]; latest_directories: Record<string, DirectoryUsage>; projections: { mount: string; projected_days?: number; growth_bytes_per_day: number; note: string }[] }>(`/api/v1/hosts/${hostId}/storage${qs({ ts: Math.round(ts), from: Math.round(w.from), to: Math.round(w.to) })}`),
    enabled: !!hostId,
    placeholderData: (p) => p,
    refetchInterval: w.live ? 30_000 : false,
  })
  const cfgQ = useQuery({
    queryKey: ['directory-configs', hostId],
    queryFn: () => apiGet<{ directories: DirectoryConfig[] }>(`/api/v1/directories${qs({ host: hostId })}`),
    enabled: !!hostId,
  })
  const fs = q.data?.filesystems || []
  const activeMount = mount || fs[0]?.mount || ''
  const dirs = q.data?.latest_directories || {}
  const firstDirPath = Object.keys(dirs)[0] || ''
  const seriesQ = useSeries(hostId, ['fs_used_pct', 'fs_used_bytes'], w.from, w.to, { enabled: !!hostId && !!activeMount, entity: activeMount })
  const usedSeries = seriesQ.series.find((s) => s.metric === 'fs_used_bytes')
  const pctSeries = seriesQ.series.find((s) => s.metric === 'fs_used_pct')

  // Compute directory growth vs first observation in range.
  const dirGrowth = useMemo(() => {
    const usage = q.data?.directory_usage || []
    const byPath: Record<string, DirectoryUsage[]> = {}
    for (const u of usage) { (byPath[u.path] ||= []).push(u) }
    const out: Record<string, { first: number; last: number; delta: number; deltaPerDay: number }> = {}
    for (const [p, list] of Object.entries(byPath)) {
      const sorted = [...list].sort((a, b) => a.ts - b.ts)
      const first = sorted[0], last = sorted[sorted.length - 1]
      const hours = (last.ts - first.ts) / 3_600_000
      out[p] = { first: first.bytes, last: last.bytes, delta: last.bytes - first.bytes, deltaPerDay: hours > 1 ? ((last.bytes - first.bytes) / hours) * 24 : 0 }
    }
    return out
  }, [q.data])

  const treemapData = useMemo(() => {
    const root = firstDirPath ? dirs[firstDirPath] : undefined
    if (!root) return []
    const children = (root.dirs || []).filter((d) => d.bytes > 0).map((d) => ({ name: d.path, value: d.bytes }))
    if (children.length === 0) return [{ name: root.path, value: root.bytes }]
    return [{ name: root.path, children }]
  }, [dirs, firstDirPath])

  const addDir = async () => {
    setErr('')
    if (!dirPath.trim().startsWith('/')) { setErr('Absolute path required'); return }
    try {
      await apiPost('/api/v1/directories', { host_id: hostId, path: dirPath.trim(), max_depth: dirDepth, interval_sec: dirInterval, enabled: true })
      setDirOpen(false); setDirPath(''); cfgQ.refetch()
    } catch (e: any) { setErr(e?.message || 'Failed to add directory') }
  }
  const delDir = async (id: string) => {
    try { await apiDelete(`/api/v1/directories/${id}`); cfgQ.refetch() } catch { /* ignore */ }
  }

  const x = usedSeries?.points.map((p) => p.ts) || []
  return (
    <div className="space-y-4">
      <PageHeader
        icon={<HardDrive size={18} />}
        title="Storage"
        subtitle={host ? `${host.display_name || host.hostname} · ${w.live ? 'current usage' : `usage at ${formatDateTime(ts)}`}` : 'Disk usage, directory growth and projections'}
        actions={isAdmin ? <Button size="sm" variant="secondary" onClick={() => { setDirOpen(true); setErr('') }}><Plus size={13} /> Authorize directory</Button> : undefined}
      />
      {!hostId && <EmptyState icon={<HardDrive size={24} />} title="No server selected" description="Select a server from the selector above." />}
      {q.error && <ErrorBanner message={(q.error as any)?.message || 'Failed to load storage'} onRetry={() => q.refetch()} />}
      {q.isLoading && !q.data && <div className="grid gap-3 md:grid-cols-2"><Skeleton className="h-28" /><Skeleton className="h-28" /></div>}

      <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
        {fs.map((f) => (
          <Card key={f.mount} className={cn('p-3.5', activeMount === f.mount && 'border-brand/50')}>
            <div className="flex items-start justify-between gap-2">
              <div className="min-w-0">
                <div className="mono truncate text-sm font-medium text-fg">{f.mount}</div>
                <div className="truncate text-[11px] text-muted">{f.device} · {f.fs_type}{f.read_only ? ' · read-only' : ''}</div>
              </div>
              <span className={cn('mono text-sm font-semibold', f.used_pct >= 95 ? 'text-critical' : f.used_pct >= 85 ? 'text-warn' : 'text-fg')}>{f.used_pct.toFixed(1)}%</span>
            </div>
            <Progress value={f.used_pct} className="mt-2.5" color={f.used_pct >= 95 ? 'bg-critical' : f.used_pct >= 85 ? 'bg-warn' : 'bg-brand'} />
            <div className="mt-2 flex justify-between text-[10px] text-muted">
              <span>{formatBytes(f.used_bytes)} used of {formatBytes(f.total_bytes)}</span>
              <span>{formatBytes(f.free_bytes)} free</span>
            </div>
            <div className="mt-1 flex justify-between text-[10px] text-muted">
              <span>Inodes: {f.inode_total ? `${((f.inode_used / f.inode_total) * 100).toFixed(1)}%` : 'unavailable'}</span>
              {q.data?.projections?.find((p) => p.mount === f.mount)?.projected_days !== undefined && (
                <span className="text-warn">~{Math.max(0, q.data!.projections.find((p) => p.mount === f.mount)!.projected_days!).toFixed(1)} days to full (linear)</span>
              )}
            </div>
            <Button size="sm" variant="ghost" className="mt-2" onClick={() => setMount(f.mount)}>View history</Button>
          </Card>
        ))}
      </div>

      {fs.length > 0 && (
        <Card>
          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/70 px-3.5 py-2.5">
            <span className="text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Filesystem usage history</span>
            <Select value={activeMount} onChange={(e) => setMount(e.target.value)} aria-label="Mount" className="w-[160px]">
              {fs.map((f) => <option key={f.mount} value={f.mount}>{f.mount}</option>)}
            </Select>
          </div>
          <CardContent>
            <TimeSeriesChart
              x={x}
              series={[{ label: `${activeMount} used`, color: '#FF6B21', values: usedSeries?.points.map((p) => p.avg) || [] }]}
              height={190}
              yLabel="bytes"
              tooltipValue={(v) => formatBytes(v)}
            />
            {pctSeries?.points?.length ? (
              <div className="mt-2 text-[10px] text-muted">
                Range: {formatShortDate(pctSeries.points[0].ts)} → {formatShortDate(pctSeries.points[pctSeries.points.length - 1].ts)} · latest {pctSeries.points[pctSeries.points.length - 1].avg.toFixed(1)}% · resolution {pctSeries.resolution_sec}s
              </div>
            ) : <div className="mt-2 text-[10px] text-muted">No filesystem history recorded in this range.</div>}
          </CardContent>
        </Card>
      )}

      {q.data?.projections && q.data.projections.length > 0 && (
        <Card>
          <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Storage exhaustion projections</div>
          <CardContent className="space-y-2">
            {q.data.projections.map((p) => (
              <div key={p.mount} className="flex flex-wrap items-center justify-between gap-2 rounded border border-border bg-bg-2 px-3 py-2 text-[11px]">
                <span className="mono text-fg">{p.mount}</span>
                <span className="text-muted">growth {formatBytes(p.growth_bytes_per_day)}/day · {p.projected_days !== undefined ? `${p.projected_days.toFixed(1)} days until full` : 'no projection'}</span>
                <span className="w-full text-[10px] text-muted">{p.note}</span>
              </div>
            ))}
            <div className="text-[10px] text-muted">Projections require sufficient historical data and assume linear growth. They are estimates with uncertainty, not guarantees.</div>
          </CardContent>
        </Card>
      )}

      <div className="grid gap-4 xl:grid-cols-2">
        <Card>
          <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Authorized directories & growth</div>
          <CardContent className="space-y-3">
            {Object.keys(dirs).length === 0 && <div className="py-3 text-center text-xs text-muted">No authorized directory monitoring yet. Authorize specific paths to track directory sizes and growth; BlackBox never scans arbitrary private directories by default.</div>}
            {Object.entries(dirs).map(([path, d]) => {
              const g = dirGrowth[path]
              return (
                <div key={path} className="rounded border border-border bg-bg-2 p-2.5">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span className="mono text-xs text-fg">{path}</span>
                    <span className="mono text-xs text-brand-2">{formatBytes(d.bytes)}</span>
                  </div>
                  <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-[10px] text-muted">
                    <span>{d.file_count.toLocaleString()} files</span>
                    <span>last scan {formatShortDate(d.ts)}</span>
                    {g && <span className={g.delta > 0 ? 'text-warn' : 'text-healthy'}>change {g.delta >= 0 ? '+' : '-'}{formatBytes(Math.abs(g.delta))} over range{g.deltaPerDay > 0 ? ` (~${formatBytes(g.deltaPerDay)}/day)` : ''}</span>}
                  </div>
                  {d.dirs && d.dirs.length > 0 && (
                    <div className="mt-2 space-y-1">
                      {[...d.dirs].sort((a, b) => b.bytes - a.bytes).slice(0, 8).map((sub) => (
                        <div key={sub.path} className="flex items-center gap-2 text-[10px]">
                          <span className="w-40 truncate mono text-muted">{sub.path}</span>
                          <div className="h-1.5 flex-1 overflow-hidden rounded-full bg-border/40"><div className="h-full rounded-full bg-brand/70" style={{ width: `${Math.min(100, (sub.bytes / Math.max(1, d.bytes)) * 100)}%` }} /></div>
                          <span className="mono w-20 text-right text-fg">{formatBytes(sub.bytes)}</span>
                        </div>
                      ))}
                    </div>
                  )}
                </div>
              )
            })}
          </CardContent>
        </Card>

        <Card>
          <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Storage treemap ({firstDirPath || 'no authorized directory'})</div>
          <CardContent>
            {treemapData.length === 0 ? (
              <div className="flex h-[260px] items-center justify-center text-xs text-muted">
                <div className="text-center"><FolderSearch size={24} className="mx-auto mb-2 text-muted/60" />No authorized directory snapshots in this range.</div>
              </div>
            ) : <Treemap data={treemapData} />}
          </CardContent>
        </Card>
      </div>

      <Card>
        <div className="flex items-center justify-between border-b border-border/70 px-3.5 py-2.5">
          <span className="text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Directory monitoring configuration</span>
          {isAdmin && <Button size="sm" variant="ghost" onClick={() => { setDirOpen(true); setErr('') }}><Plus size={13} /> Add</Button>}
        </div>
        <CardContent className="space-y-1.5">
          {(cfgQ.data?.directories || []).length === 0 && <div className="text-xs text-muted">No paths authorized. Directory scanning is opt-in.</div>}
          {(cfgQ.data?.directories || []).map((d) => (
            <div key={d.id} className="flex items-center justify-between gap-2 rounded border border-border bg-bg-2 px-2.5 py-1.5 text-[11px]">
              <span className="mono text-fg">{d.path}</span>
              <span className="text-muted">depth {d.max_depth} · every {d.interval_sec}s · {d.enabled ? 'enabled' : 'disabled'}</span>
              {isAdmin && <button onClick={() => delDir(d.id)} className="text-muted hover:text-critical" aria-label="Delete directory config"><Trash2 size={12} /></button>}
            </div>
          ))}
        </CardContent>
      </Card>

      <Modal
        open={dirOpen}
        onClose={() => setDirOpen(false)}
        title="Authorize directory monitoring"
        footer={<><Button variant="ghost" onClick={() => setDirOpen(false)}>Cancel</Button><Button onClick={addDir}>Add directory</Button></>}
      >
        {err && <div className="mb-3 rounded border border-critical/40 bg-critical/10 px-3 py-2 text-xs text-critical">{err}</div>}
        <div className="space-y-3">
          <Field label="Absolute path on the monitored host" hint="Only this path and its children up to the configured depth are scanned. BlackBox never scans arbitrary private directories by default.">
            <Input value={dirPath} onChange={(e) => setDirPath(e.target.value)} placeholder="/srv/media" />
          </Field>
          <div className="grid grid-cols-2 gap-3">
            <Field label="Maximum depth" hint="1–6">
              <Input type="number" min={1} max={6} value={dirDepth} onChange={(e) => setDirDepth(Number(e.target.value))} />
            </Field>
            <Field label="Interval (seconds)" hint="Minimum 60">
              <Input type="number" min={60} value={dirInterval} onChange={(e) => setDirInterval(Number(e.target.value))} />
            </Field>
          </div>
          <p className="text-[10px] leading-relaxed text-muted">Directory metadata is measured locally. Directory data is excluded from Fleet sharing by default and requires explicit opt-in.</p>
        </div>
      </Modal>
    </div>
  )
}

function Treemap({ data }: { data: any[] }) {
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!ref.current) return
    const chart = echarts.init(ref.current)
    const option = {
      backgroundColor: 'transparent',
      tooltip: { formatter: (info: any) => `${info.name}<br/>${formatBytes(info.value)}`, backgroundColor: '#151C25', borderColor: '#26303C', textStyle: { color: '#F3F4F6', fontSize: 11 } },
      series: [{
        type: 'treemap',
        roam: false,
        nodeClick: false,
        breadcrumb: { show: false },
        data,
        label: { show: true, formatter: (p: any) => `${p.name}\n${formatBytes(p.value)}`, color: '#F3F4F6', fontSize: 11, lineHeight: 15 },
        itemStyle: { borderColor: '#090C10', borderWidth: 2, gapWidth: 2 },
        levels: [
          { itemStyle: { borderColor: '#26303C', borderWidth: 2, gapWidth: 2 } },
          { color: ['#FF6B21', '#FF983D', '#60A5FA', '#36D399', '#FBBF24', '#A78BFA', '#F05252'], colorMappingBy: 'value', itemStyle: { borderColor: '#090C10', borderWidth: 2, gapWidth: 2 } },
        ],
      }],
    }
    chart.setOption(option)
    const ro = new ResizeObserver(() => chart.resize())
    ro.observe(ref.current)
    return () => { ro.disconnect(); chart.dispose() }
  }, [data])
  return <div ref={ref} style={{ height: 260 }} />
}
