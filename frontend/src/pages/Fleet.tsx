import { useMemo, useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import {
  ArrowUpRight, Boxes, ChevronDown, ChevronUp, Expand, MapPin, Network, RefreshCw, Search, Server,
  ShieldAlert, TriangleAlert, Users, X,
} from 'lucide-react'
import {
  createColumnHelper, flexRender, getCoreRowModel, getSortedRowModel, useReactTable, type SortingState,
} from '@tanstack/react-table'
import { apiGet, qs } from '@/lib/api'
import { useAppStore } from '@/store/app'
import { useTimeWindow } from '@/hooks/useTimeWindow'
import { formatAge, formatRelative, formatShortDate } from '@/lib/time'
import { cn, formatBps, formatPct, formatUptime } from '@/lib/utils'
import { Button, Card, CardContent, EmptyState, ErrorBanner, Input, PageHeader, Progress, Select, SeverityBadge, Skeleton, StatusDot } from '@/components/ui'
import { Sparkline } from '@/components/Sparkline'
import type { FleetHostCard, FleetOverview, Incident } from '@/lib/types'

export function FleetPage() {
  const navigate = useNavigate()
  const fleetMode = useAppStore((s) => s.fleetMode)
  const user = useAppStore((s) => s.user)
  const selectedHostId = useAppStore((s) => s.selectedHostId)
  const selectHost = useAppStore((s) => s.selectHost)
  const filters = useAppStore((s) => s.fleetFilters)
  const setFilters = useAppStore((s) => s.setFleetFilters)
  const w = useTimeWindow()
  const now = useAppStore((s) => s.now)
  const [wallboard, setWallboard] = useState(false)

  const isMaster = fleetMode === 'master'
  const overviewQ = useQuery({
    queryKey: ['fleet-overview', w.mode, w.at, w.from, w.to],
    queryFn: () => apiGet<FleetOverview>(`/api/v1/fleet/overview${qs({ from: Math.round(w.from), to: Math.round(w.to), at: w.at ? Math.round(w.at) : undefined })}`),
    enabled: isMaster,
    refetchInterval: w.live ? 5000 : false,
  })
  const pendingQ = useQuery({
    queryKey: ['fleet-pending'],
    queryFn: () => apiGet<{ enrollments: any[] }>('/api/v1/fleet/enrollments?status=pending'),
    enabled: isMaster && user?.role === 'admin',
    refetchInterval: 15_000,
  })

  const data = overviewQ.data
  const cards = useMemo(() => data?.hosts || [], [data])

  const groups = useMemo(() => Array.from(new Set(cards.map((c) => c.host.group_name).filter(Boolean) as string[])).sort(), [cards])
  const locations = useMemo(() => Array.from(new Set(cards.map((c) => c.host.location).filter(Boolean) as string[])).sort(), [cards])

  const filtered = useMemo(() => {
    const q = filters.search.trim().toLowerCase()
    return cards.filter((c) => {
      if (filters.group && c.host.group_name !== filters.group) return false
      if (filters.location && c.host.location !== filters.location) return false
      if (q) {
        const hay = `${c.host.display_name} ${c.host.hostname} ${c.host.group_name || ''} ${c.host.location || ''} ${(c.host.tags || []).join(' ')}`
        if (!hay.toLowerCase().includes(q)) return false
      }
      return true
    })
  }, [cards, filters])

  const openHost = (id: string) => {
    selectHost(id)
    navigate('/')
  }

  const rangeLabel = w.live ? `last ${w.rangeMs >= 3600_000 ? `${Math.round(w.rangeMs / 3600_000)}h` : `${Math.round(w.rangeMs / 60000)}m`}` : `${formatShortDate(w.from)} → ${formatShortDate(w.to)}`

  if (!isMaster) {
    return (
      <div className="space-y-4">
        <PageHeader icon={<Network size={18} />} title="Fleet" subtitle="Centrally inspect multiple independent BlackBox installations" />
        <EmptyState
          icon={<Network size={28} />}
          title={fleetMode === 'member' ? 'This installation is a Fleet member' : 'Fleet master mode is not enabled'}
          description={fleetMode === 'member'
            ? 'This install shares selected observations with a master. Local recording, investigation, alerts and logins keep working independently. Manage the master connection under Settings > Fleet.'
            : 'Enable Fleet master mode under Settings > Fleet to invite other BlackBox installations or recorder-only agents. Existing local history is preserved and the master can also monitor its own server.'}
          action={<Button onClick={() => navigate('/settings?tab=fleet')}><ShieldAlert size={13} /> Open Fleet settings</Button>}
        />
      </div>
    )
  }

  const summary = data?.summary
  const pending = pendingQ.data?.enrollments?.length || 0

  return (
    <div className="space-y-4">
      <PageHeader
        icon={<Network size={18} />}
        title="Fleet"
        subtitle={`Central history and health across reporting servers · ${rangeLabel}${w.live ? ' · live' : ' · historical snapshot'}`}
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <Button variant="secondary" size="sm" onClick={() => overviewQ.refetch()}><RefreshCw size={13} /> Refresh</Button>
            <Button variant="secondary" size="sm" onClick={() => setWallboard(true)}><Expand size={13} /> Wallboard</Button>
            <Button variant="outline" size="sm" onClick={() => navigate('/settings?tab=fleet')}><Users size={13} /> Fleet settings</Button>
          </div>
        }
      />

      {overviewQ.error && <ErrorBanner message={(overviewQ.error as any)?.message || 'Failed to load fleet overview'} onRetry={() => overviewQ.refetch()} />}
      {pending > 0 && (
        <div className="flex flex-wrap items-center justify-between gap-2 rounded border border-warn/40 bg-warn/10 px-3 py-2 text-xs text-warn">
          <span className="flex items-center gap-2"><TriangleAlert size={14} /> {pending} pending enrollment request{pending === 1 ? '' : 's'} waiting for approval.</span>
          <Link to="/settings?tab=fleet" className="underline">Review pending requests →</Link>
        </div>
      )}

      {/* Summary row */}
      <div className="grid gap-3 grid-cols-2 lg:grid-cols-6">
        {[
          { label: 'Reporting hosts', value: summary ? `${summary.reporting} / ${summary.hosts_total}` : '—', sub: 'active heartbeats', tone: 'text-healthy' },
          { label: 'Stale hosts', value: summary ? String(summary.stale) : '—', sub: `> ${data?.stale_after_sec ?? 45}s since contact`, tone: 'text-warn' },
          { label: 'Unreachable', value: summary ? String(summary.unreachable) : '—', sub: `> ${data?.unreachable_after_sec ?? 90}s · not proof of crash`, tone: 'text-critical' },
          { label: 'Active critical incidents', value: summary ? String(summary.active_critical) : '—', sub: 'critical + emergency', tone: 'text-critical' },
          { label: 'Unhealthy containers', value: summary ? String(summary.unhealthy_containers) : '—', sub: 'reported by Docker health', tone: 'text-warn' },
          { label: 'Recording coverage', value: summary ? `${summary.coverage_pct.toFixed(0)}%` : '—', sub: summary ? `${summary.coverage_hosts} of ${summary.coverage_total} hosts in range` : 'available coverage', tone: 'text-info' },
        ].map((s) => (
          <Card key={s.label} className="p-3">
            <div className="text-[10px] font-semibold uppercase tracking-[0.07em] text-muted">{s.label}</div>
            <div className={cn('mono mt-1.5 text-xl font-semibold', s.tone)}>{s.value}</div>
            <div className="mt-0.5 text-[10px] leading-snug text-muted">{s.sub}</div>
          </Card>
        ))}
      </div>

      {/* Filters */}
      <div className="flex flex-wrap items-center gap-2">
        <div className="relative">
          <Search size={13} className="pointer-events-none absolute left-2.5 top-2.5 text-muted" />
          <Input className="w-[220px] pl-8" value={filters.search} onChange={(e) => setFilters({ search: e.target.value })} placeholder="Search name, tag, host, service…" />
        </div>
        <Select value={filters.group} onChange={(e) => setFilters({ group: e.target.value })} aria-label="Group filter" className="w-[150px]">
          <option value="">All groups</option>
          {groups.map((g) => <option key={g} value={g}>{g}</option>)}
        </Select>
        <Select value={filters.location} onChange={(e) => setFilters({ location: e.target.value })} aria-label="Location filter" className="w-[160px]">
          <option value="">All locations</option>
          {locations.map((l) => <option key={l} value={l}>{l}</option>)}
        </Select>
        <span className="text-[11px] text-muted">{filtered.length} of {cards.length} servers</span>
        <div className="ml-auto inline-flex overflow-hidden rounded border border-border">
          <button type="button" onClick={() => setFilters({ view: 'cards' })} className={cn('px-3 py-1.5 text-xs', filters.view === 'cards' ? 'bg-brand/15 text-brand-2' : 'text-muted hover:text-fg')}>Cards</button>
          <button type="button" onClick={() => setFilters({ view: 'table' })} className={cn('px-3 py-1.5 text-xs', filters.view === 'table' ? 'bg-brand/15 text-brand-2' : 'text-muted hover:text-fg')}>Table</button>
        </div>
      </div>

      <div className="grid gap-4 xl:grid-cols-[1fr_340px]">
        <div className="min-w-0">
          {overviewQ.isLoading && !data && <div className="grid gap-3 md:grid-cols-2"><Skeleton className="h-44" /><Skeleton className="h-44" /><Skeleton className="h-44" /><Skeleton className="h-44" /></div>}
          {!overviewQ.isLoading && filtered.length === 0 && (
            <EmptyState icon={<Server size={24} />} title={cards.length === 0 ? 'No servers are reporting yet' : 'No servers match the filters'} description={cards.length === 0 ? 'Create an invitation under Fleet settings, then connect a BlackBox installation or native recorder with the invitation code.' : 'Clear search or filters to see other servers.'} action={cards.length === 0 ? <Button onClick={() => navigate('/settings?tab=fleet')}>Add a server</Button> : undefined} />
          )}
          {filters.view === 'cards' && filtered.length > 0 && (
            <div className="grid gap-3 md:grid-cols-2">
              {filtered.map((c) => <FleetCard key={c.host.id} c={c} now={now} onOpen={() => openHost(c.host.id)} selected={c.host.id === selectedHostId} />)}
            </div>
          )}
          {filters.view === 'table' && filtered.length > 0 && <FleetTable cards={filtered} now={now} onOpen={openHost} />}
        </div>

        <div className="space-y-4">
          <Card>
            <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Combined incident feed</div>
            <CardContent className="space-y-2">
              {(data?.incidents || []).length === 0 && <div className="py-2 text-center text-xs text-muted">No incidents in this window across the fleet.</div>}
              {(data?.incidents || []).slice(0, 8).map((inc) => (
                <Link key={inc.id} to={`/incidents?id=${inc.id}`} className="block rounded border border-border bg-bg-2 p-2.5 hover:border-brand/50">
                  <div className="flex items-start justify-between gap-2">
                    <span className="min-w-0 truncate text-xs font-medium text-fg">{inc.title}</span>
                    <SeverityBadge severity={inc.severity} />
                  </div>
                  <div className="mt-1 flex flex-wrap items-center gap-x-2 text-[10px] text-muted">
                    <span>{inc.host_name || inc.host_id}</span><span>·</span><span>{formatShortDate(inc.start_ts)}</span><span>·</span><span>{inc.status}</span>
                  </div>
                </Link>
              ))}
            </CardContent>
          </Card>

          <Card>
            <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Most resource-constrained servers</div>
            <CardContent className="space-y-2.5">
              {(data?.constrained || []).slice(0, 6).map((c) => {
                const maxUtil = Math.max(c.cpu_pct || 0, c.mem_used_pct || 0, c.disk_used_pct || 0)
                return (
                  <button key={c.host.id} type="button" onClick={() => openHost(c.host.id)} className="block w-full rounded border border-border bg-bg-2 p-2 text-left hover:border-brand/50">
                    <div className="flex items-center justify-between gap-2 text-[11px]">
                      <span className="flex min-w-0 items-center gap-1.5"><StatusDot status={c.host.connectivity || 'pending'} /><span className="truncate text-fg">{c.host.display_name || c.host.hostname}</span></span>
                      <span className={cn('mono', maxUtil >= 90 ? 'text-critical' : maxUtil >= 80 ? 'text-warn' : 'text-muted')}>{maxUtil.toFixed(0)}%</span>
                    </div>
                    <Progress value={maxUtil} className="mt-1.5" color={maxUtil >= 90 ? 'bg-critical' : maxUtil >= 80 ? 'bg-warn' : 'bg-brand'} />
                    <div className="mt-1 flex justify-between text-[10px] text-muted"><span>CPU {formatPct(c.cpu_pct)}</span><span>Mem {formatPct(c.mem_used_pct)}</span><span>Disk {formatPct(c.disk_used_pct)}</span></div>
                  </button>
                )
              })}
              {(data?.constrained || []).length === 0 && <div className="py-2 text-center text-xs text-muted">No server metrics available for this window.</div>}
            </CardContent>
          </Card>
        </div>
      </div>

      {wallboard && (
        <div className="fixed inset-0 z-[60] flex flex-col bg-bg">
          <div className="flex items-center justify-between border-b border-border bg-bg-2 px-4 py-2.5">
            <div className="flex items-center gap-2 text-sm font-semibold uppercase tracking-wider"><Network size={16} className="text-brand" /> BlackBox Fleet Wallboard <span className="mono text-[10px] normal-case text-muted">read-only · {formatShortDate(now)}</span></div>
            <Button size="sm" variant="secondary" onClick={() => setWallboard(false)}><X size={13} /> Exit wallboard</Button>
          </div>
          <div className="grid flex-1 grid-cols-1 gap-3 overflow-auto p-4 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
            {filtered.map((c) => <FleetCard key={c.host.id} c={c} now={now} onOpen={() => { setWallboard(false); openHost(c.host.id) }} selected={false} large />)}
          </div>
        </div>
      )}
    </div>
  )
}

function FleetCard({ c, now, onOpen, selected, large }: { c: FleetHostCard; now: number; onOpen: () => void; selected?: boolean; large?: boolean }) {
  const conn = c.host.connectivity || 'pending'
  const lastContact = Math.max(c.host.last_heartbeat || 0, c.host.last_observation || 0)
  const stale = conn === 'stale' || conn === 'unreachable'
  const age = lastContact ? Math.max(0, now - lastContact) : 0
  const sampleAge = c.latest_sample ? Math.max(0, now - c.latest_sample.ts) : 0
  return (
    <button
      type="button"
      onClick={onOpen}
      className={cn(
        'block w-full rounded-lg border p-3.5 text-left transition-colors',
        selected ? 'border-brand/60 bg-brand/8' : 'border-border bg-panel hover:border-brand/50',
        stale && 'opacity-90',
      )}
    >
      <div className="flex items-start justify-between gap-2">
        <div className="min-w-0">
          <div className="flex items-center gap-1.5">
            <StatusDot status={conn} />
            <span className="truncate text-sm font-semibold text-fg">{c.host.display_name || c.host.hostname}</span>
            {c.host.source_kind === 'demo' && <span className="rounded bg-brand/20 px-1 text-[9px] font-bold text-brand-2">DEMO</span>}
            {c.host.is_self && <span className="rounded border border-border px-1 text-[9px] text-muted">master</span>}
          </div>
          <div className="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[10px] text-muted">
            <span className="capitalize">{conn}</span>
            {c.host.group_name && <span className="inline-flex items-center gap-0.5"><Users size={10} /> {c.host.group_name}</span>}
            {c.host.location && <span className="inline-flex items-center gap-0.5"><MapPin size={10} /> {c.host.location}</span>}
            <span>{lastContact ? `last contact ${formatAge(age)} ago` : 'never contacted'}</span>
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-2">
          <Sparkline data={c.sparkline} width={large ? 120 : 88} height={30} max={100} color={stale ? '#94A3B8' : '#FF6B21'} ariaLabel={`${c.host.display_name} 60 minute CPU sparkline`} />
          <ArrowUpRight size={13} className="text-muted" />
        </div>
      </div>

      {stale && c.has_data && (
        <div className="mt-2 rounded border border-warn/30 bg-warn/5 px-2 py-1 text-[10px] text-warn">
          Last known metrics from {formatAge(sampleAge)} ago — not current, shown with age. An unreachable member is not proof of a crashed server.
        </div>
      )}
      {!c.has_data && (
        <div className="mt-2 rounded border border-dashed border-border px-2 py-1 text-[10px] text-muted">No metrics received yet. Pending enrollment or recorder not started.</div>
      )}

      <div className="mt-3 grid grid-cols-2 gap-x-3 gap-y-2">
        {[
          { label: 'CPU', v: c.cpu_pct, text: formatPct(c.cpu_pct) },
          { label: 'Memory', v: c.mem_used_pct, text: formatPct(c.mem_used_pct) },
          { label: 'Fullest disk', v: c.disk_used_pct, text: formatPct(c.disk_used_pct) },
        ].map((m) => (
          <div key={m.label}>
            <div className="flex justify-between text-[10px]">
              <span className="text-muted">{m.label}</span>
              <span className={cn('mono', !c.has_data ? 'text-muted' : m.v >= 90 ? 'text-critical' : m.v >= 80 ? 'text-warn' : 'text-fg')}>{c.has_data ? m.text : '—'}</span>
            </div>
            <Progress value={c.has_data ? m.v : 0} className="mt-1" color={m.v >= 90 ? 'bg-critical' : m.v >= 80 ? 'bg-warn' : 'bg-brand'} />
          </div>
        ))}
        <div>
          <div className="text-[10px] text-muted">Network</div>
          <div className="mono mt-0.5 text-[11px] text-fg">{c.has_data ? `${formatBps(c.net_rx_bps)} ↓ ${formatBps(c.net_tx_bps)} ↑` : '—'}</div>
        </div>
      </div>

      <div className="mt-3 flex flex-wrap items-center gap-x-3 gap-y-1 border-t border-border/60 pt-2 text-[10px] text-muted">
        <span className="inline-flex items-center gap-1"><Boxes size={11} className={c.containers_unhealthy > 0 ? 'text-critical' : 'text-healthy'} /> {c.containers_running}/{c.containers_total} containers{c.containers_unhealthy > 0 ? ` · ${c.containers_unhealthy} unhealthy` : ''}</span>
        <span className={cn(c.active_incidents > 0 && 'text-critical')}>{c.active_incidents} incident{c.active_incidents === 1 ? '' : 's'}</span>
        <span>uptime {c.has_data ? formatUptime(c.uptime_sec) : '—'}</span>
      </div>
    </button>
  )
}

const colHelper = createColumnHelper<FleetHostCard>()

function FleetTable({ cards, now, onOpen }: { cards: FleetHostCard[]; now: number; onOpen: (id: string) => void }) {
  const [sorting, setSorting] = useState<SortingState>([{ id: 'name', desc: false }])
  const columns = useMemo(() => [
    colHelper.accessor((c) => c.host.display_name || c.host.hostname, { id: 'name', header: 'Server', cell: (info) => {
      const c = info.row.original
      return (
        <span className="flex items-center gap-1.5">
          <StatusDot status={c.host.connectivity || 'pending'} />
          <span className="font-medium text-fg">{info.getValue()}</span>
          {c.host.source_kind === 'demo' && <span className="rounded bg-brand/20 px-1 text-[9px] font-bold text-brand-2">DEMO</span>}
        </span>
      )
    } }),
    colHelper.accessor((c) => `${c.host.group_name || ''} ${c.host.location || ''}`.trim(), { id: 'location', header: 'Group / Location' }),
    colHelper.accessor((c) => c.host.connectivity || 'pending', { id: 'status', header: 'Status', cell: (info) => {
      const c = info.row.original
      const lastContact = Math.max(c.host.last_heartbeat || 0, c.host.last_observation || 0)
      return <span className="capitalize">{info.getValue()}<span className="ml-1 text-muted">· {lastContact ? `${formatAge(Math.max(0, now - lastContact))} ago` : 'never'}</span></span>
    } }),
    colHelper.accessor((c) => c.cpu_pct, { id: 'cpu', header: 'CPU', cell: (info) => <span className="mono">{info.row.original.has_data ? formatPct(info.getValue()) : '—'}</span> }),
    colHelper.accessor((c) => c.mem_used_pct, { id: 'mem', header: 'Memory', cell: (info) => <span className="mono">{info.row.original.has_data ? formatPct(info.getValue()) : '—'}</span> }),
    colHelper.accessor((c) => c.disk_used_pct, { id: 'disk', header: 'Disk', cell: (info) => <span className="mono">{info.row.original.has_data ? formatPct(info.getValue()) : '—'}</span> }),
    colHelper.accessor((c) => c.net_rx_bps + c.net_tx_bps, { id: 'net', header: 'Network', cell: (info) => <span className="mono">{info.row.original.has_data ? `${formatBps(info.row.original.net_rx_bps)} / ${formatBps(info.row.original.net_tx_bps)}` : '—'}</span> }),
    colHelper.accessor((c) => c.uptime_sec, { id: 'uptime', header: 'Uptime', cell: (info) => <span className="mono">{info.row.original.has_data ? formatUptime(info.getValue()) : '—'}</span> }),
    colHelper.accessor((c) => `${c.containers_running}/${c.containers_total}${c.containers_unhealthy ? ` (${c.containers_unhealthy} unhealthy)` : ''}`, { id: 'containers', header: 'Containers', cell: (info) => <span className={cn(info.row.original.containers_unhealthy > 0 && 'text-critical')}>{info.getValue()}</span> }),
    colHelper.accessor((c) => c.active_incidents, { id: 'incidents', header: 'Incidents', cell: (info) => <span className={cn('mono', info.getValue() > 0 && 'text-critical')}>{info.getValue()}</span> }),
    colHelper.display({ id: 'spark', header: '60m', cell: (info) => <Sparkline data={info.row.original.sparkline} width={84} height={24} max={100} /> }),
  ], [now])
  const table = useReactTable({ data: cards, columns, state: { sorting }, onSortingChange: setSorting, getCoreRowModel: getCoreRowModel(), getSortedRowModel: getSortedRowModel() })
  return (
    <div className="overflow-auto rounded-lg border border-border bg-panel">
      <table className="w-full border-collapse text-xs">
        <thead>
          {table.getHeaderGroups().map((hg) => (
            <tr key={hg.id} className="border-b border-border text-[10px] uppercase tracking-wide text-muted">
              {hg.headers.map((h) => (
                <th key={h.id} className="whitespace-nowrap px-2.5 py-2 text-left font-medium">
                  {h.isPlaceholder ? null : (
                    <button type="button" className="inline-flex items-center gap-1 hover:text-fg" onClick={h.column.getToggleSortingHandler()}>
                      {flexRender(h.column.columnDef.header, h.getContext())}
                      {h.column.getIsSorted() === 'asc' ? <ChevronUp size={11} /> : h.column.getIsSorted() === 'desc' ? <ChevronDown size={11} /> : null}
                    </button>
                  )}
                </th>
              ))}
              <th className="px-2.5 py-2" />
            </tr>
          ))}
        </thead>
        <tbody>
          {table.getRowModel().rows.map((row) => (
            <tr key={row.id} className="border-b border-border/50 hover:bg-bg-2/60">
              {row.getVisibleCells().map((cell) => (
                <td key={cell.id} className="whitespace-nowrap px-2.5 py-1.5">{flexRender(cell.column.columnDef.cell, cell.getContext())}</td>
              ))}
              <td className="px-2.5 py-1.5 text-right">
                <Button size="sm" variant="ghost" onClick={() => onOpen(row.original.host.id)}>Open <ArrowUpRight size={11} /></Button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}
