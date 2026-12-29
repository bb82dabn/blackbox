import { useQuery } from '@tanstack/react-query'
import { Activity, Network } from 'lucide-react'
import { apiGet, qs } from '@/lib/api'
import { useAppStore } from '@/store/app'
import { useSelectedHost } from '@/hooks/useHosts'
import { useTimeWindow } from '@/hooks/useTimeWindow'
import { formatDateTime } from '@/lib/time'
import { cn, formatBps as fb } from '@/lib/utils'
import { Card, CardContent, EmptyState, ErrorBanner, PageHeader, Skeleton, StatusDot } from '@/components/ui'
import { TimeSeriesChart } from '@/components/TimeSeriesChart'
import type { NetSample, SeriesResult } from '@/lib/types'

export function NetworkPage() {
  const host = useSelectedHost()
  const hostId = useAppStore((s) => s.selectedHostId)
  const w = useTimeWindow()
  const now = useAppStore((s) => s.now)
  const ts = w.live ? now : w.at || now
  const q = useQuery({
    queryKey: ['network', hostId, Math.round(w.from / 1000), Math.round(w.to / 1000), Math.round(ts / 1000)],
    queryFn: () => apiGet<{ interfaces: NetSample[]; rx: SeriesResult; tx: SeriesResult }>(`/api/v1/hosts/${hostId}/network${qs({ ts: Math.round(ts), from: Math.round(w.from), to: Math.round(w.to) })}`),
    enabled: !!hostId,
    placeholderData: (p) => p,
    refetchInterval: w.live ? 5000 : false,
  })
  const ifaces = q.data?.interfaces || []
  const rx = q.data?.rx
  const tx = q.data?.tx
  const x = rx?.points.map((p) => p.ts) || []
  const down = ifaces.filter((i) => !i.up)

  return (
    <div className="space-y-4">
      <PageHeader
        icon={<Network size={18} />}
        title="Network"
        subtitle={host ? `${host.display_name || host.hostname} · ${w.live ? 'current interfaces' : `state at ${formatDateTime(ts)}`}` : 'Interface availability and throughput'}
      />
      {!hostId && <EmptyState icon={<Network size={24} />} title="No server selected" description="Select a server from the selector above." />}
      {q.error && <ErrorBanner message={(q.error as any)?.message || 'Failed to load network data'} onRetry={() => q.refetch()} />}
      {q.isLoading && !q.data && <div className="grid gap-3 md:grid-cols-2"><Skeleton className="h-32" /><Skeleton className="h-32" /></div>}

      {down.length > 0 && <div className="rounded border border-warn/40 bg-warn/10 px-3 py-2 text-xs text-warn">{down.length} interface(s) reported down: {down.map((d) => d.interface).join(', ')}. Check cabling/configuration; an interface may also be administratively down.</div>}

      {ifaces.length > 0 && (
        <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
          {ifaces.map((n) => (
            <Card key={n.interface} className="p-3.5">
              <div className="flex items-center justify-between gap-2">
                <div className="flex items-center gap-2"><StatusDot status={n.up ? 'up' : 'down'} /><span className="mono text-sm font-medium text-fg">{n.interface}</span></div>
                <span className={cn('rounded border px-1.5 py-0.5 text-[10px] uppercase', n.up ? 'border-healthy/40 text-healthy' : 'border-critical/40 text-critical')}>{n.up ? 'up' : 'down'}</span>
              </div>
              <div className="mt-3 grid grid-cols-2 gap-2 text-[11px]">
                <div><div className="text-[10px] uppercase text-muted">Receive</div><div className="mono mt-0.5 text-sm text-fg">{fb(n.rx_bps)}</div></div>
                <div><div className="text-[10px] uppercase text-muted">Transmit</div><div className="mono mt-0.5 text-sm text-fg">{fb(n.tx_bps)}</div></div>
                <div><span className="text-muted">Packets</span> <span className="mono text-fg">{n.rx_packets.toFixed(0)} / {n.tx_packets.toFixed(0)}</span></div>
                <div><span className="text-muted">Errors</span> <span className={cn('mono', (n.rx_errors + n.tx_errors) > 0 && 'text-warn')}>{n.rx_errors} / {n.tx_errors}</span></div>
                <div><span className="text-muted">Dropped</span> <span className={cn('mono', (n.rx_dropped + n.tx_dropped) > 0 && 'text-warn')}>{n.rx_dropped} / {n.tx_dropped}</span></div>
                <div><span className="text-muted">Sampled</span> <span className="mono text-fg">{n.ts ? new Date(n.ts).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false }) : '—'}</span></div>
              </div>
            </Card>
          ))}
        </div>
      )}

      {ifaces.length === 0 && !q.isLoading && (
        <EmptyState icon={<Network size={24} />} title="No network interface samples in this window" description="Network throughput and error counters are collected every 5 seconds from /proc/net/dev (excluding loopback)." />
      )}

      <Card>
        <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Aggregate throughput</div>
        <CardContent>
          <TimeSeriesChart
            x={x}
            series={[
              { label: 'Receive', color: '#36D399', values: rx?.points.map((p) => p.avg) || [] },
              { label: 'Transmit', color: '#60A5FA', values: tx?.points.map((p) => p.avg) || [] },
            ]}
            height={220}
            yLabel="bytes/s"
            showLegend
            tooltipValue={(v) => fb(v)}
          />
          <div className="mt-2 text-[10px] text-muted">
            Aggregate across non-loopback interfaces · server-side aggregated ({rx?.resolution_sec || '—'}s buckets) · gap indicators reflect recorder availability in the Time Machine.
          </div>
        </CardContent>
      </Card>

      <Card>
        <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Authorized endpoint availability</div>
        <CardContent className="text-xs text-muted">
          <div className="flex items-center gap-2"><Activity size={13} className="text-brand-2" /> Endpoint checks are configured under <a href="/services" className="text-brand-2 hover:underline">Services</a> and restricted to administrator-approved destinations.</div>
        </CardContent>
      </Card>
    </div>
  )
}
