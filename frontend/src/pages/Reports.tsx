import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Download, FileDown, FileText, RefreshCw, Sunrise } from 'lucide-react'
import { apiGet, downloadFile, qs } from '@/lib/api'
import { useAppStore } from '@/store/app'
import { useSelectedHost } from '@/hooks/useHosts'
import { useTimeWindow } from '@/hooks/useTimeWindow'
import { localInputToMs, msToLocalInput, formatDateTime } from '@/lib/time'
import { Button, Card, CardContent, EmptyState, ErrorBanner, Field, Input, PageHeader, Select, Skeleton } from '@/components/ui'
import type { Briefing, Incident, Report } from '@/lib/types'

const KINDS = [
  ['health', 'Daily health summary'], ['weekly', 'Weekly health summary'], ['monthly', 'Monthly health summary'],
  ['resource', 'Resource utilization report'], ['storage', 'Storage growth report'],
  ['container', 'Container reliability report'], ['service', 'Service availability report'], ['custom', 'Custom date-range report'],
]

export function ReportsPage() {
  const host = useSelectedHost()
  const hostId = useAppStore((s) => s.selectedHostId)
  const hosts = useAppStore((s) => s.hosts)
  const w = useTimeWindow()
  const now = useAppStore((s) => s.now)
  const [kind, setKind] = useState('health')
  const [scope, setScope] = useState(hostId || '')
  const [fromVal, setFromVal] = useState(msToLocalInput(w.from))
  const [toVal, setToVal] = useState(msToLocalInput(w.to))
  const [previewKey, setPreviewKey] = useState(0)
  const [err, setErr] = useState('')
  const [incidentId, setIncidentId] = useState('')

  const incQ = useQuery({ queryKey: ['incidents-report-list', hostId], queryFn: () => apiGet<{ incidents: Incident[] }>(`/api/v1/incidents${qs({ host: hostId || undefined, limit: 100 })}`) })
  const incidents = incQ.data?.incidents || []
  const selectedIncident = incidentId || incidents[0]?.id || ''

  const briefingQ = useQuery({
    queryKey: ['briefing', scope, w.mode === 'live' ? 'live' : w.at],
    queryFn: () => apiGet<Briefing>(`/api/v1/reports/briefing${qs({ host: scope || undefined, at: w.at || undefined })}`),
    refetchInterval: w.live ? 60_000 : false,
  })

  const fromMs = localInputToMs(fromVal)
  const toMs = localInputToMs(toVal)
  const reportQ = useQuery({
    queryKey: ['report-preview', kind, scope, fromMs, toMs, previewKey],
    queryFn: () => apiGet<Report>(`/api/v1/reports${qs({ kind, host: scope || undefined, from: fromMs, to: toMs })}`),
    enabled: previewKey > 0 && fromMs > 0 && toMs > fromMs,
  })

  const useGlobalRange = () => {
    setFromVal(msToLocalInput(w.from))
    setToVal(msToLocalInput(w.to))
  }
  const exportReport = (format: string) => {
    setErr('')
    const hostParam = scope || undefined
    downloadFile(`/api/v1/reports/export${qs({ format, kind, host: hostParam, from: fromMs, to: toMs })}`, `blackbox-${kind}-report-${new Date().toISOString().slice(0, 10)}.${format}`)
      .catch((e) => setErr(e?.message || 'Export failed'))
  }
  const exportIncident = (format: string) => {
    if (!selectedIncident) return
    downloadFile(`/api/v1/incidents/${selectedIncident}/report?format=${format}`, `blackbox-incident-${selectedIncident}.${format}`).catch((e) => setErr(e?.message || 'Export failed'))
  }

  return (
    <div className="space-y-4">
      <PageHeader icon={<FileText size={18} />} title="Reports" subtitle="Health summaries, resource and reliability reports, incident reports and the morning briefing — all derived from recorded observations" />

      {/* Morning briefing */}
      <Card>
        <div className="flex items-center justify-between border-b border-border/70 px-3.5 py-2.5">
          <span className="flex items-center gap-1.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted"><Sunrise size={13} className="text-brand-2" /> Morning briefing (last 12 hours)</span>
          <Button size="sm" variant="ghost" onClick={() => briefingQ.refetch()}><RefreshCw size={12} /> Refresh</Button>
        </div>
        <CardContent>
          {briefingQ.isLoading && !briefingQ.data && <Skeleton className="h-20" />}
          {briefingQ.data && (
            <div className="space-y-1.5 text-xs leading-relaxed">
              <div className="font-medium text-fg">{briefingQ.data.greeting}</div>
              {briefingQ.data.lines.map((l, i) => <div key={i} className="flex gap-2 text-muted"><span className="mt-1.5 h-1 w-1 shrink-0 rounded-full bg-brand" /><span className="text-fg">{l}</span></div>)}
              <div className="pt-1 text-[10px] text-muted">All values are derived from actual recorded observations; unavailable data is stated rather than invented.</div>
            </div>
          )}
        </CardContent>
      </Card>

      {err && <ErrorBanner message={err} />}

      {/* Report builder */}
      <Card>
        <div className="flex items-center justify-between border-b border-border/70 px-3.5 py-2.5">
          <span className="text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Generate report</span>
          <Button size="sm" variant="ghost" onClick={useGlobalRange}>Use global time range</Button>
        </div>
        <CardContent>
          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <Field label="Report kind">
              <Select value={kind} onChange={(e) => setKind(e.target.value)}>
                {KINDS.map(([v, l]) => <option key={v} value={v}>{l}</option>)}
              </Select>
            </Field>
            <Field label="Server scope">
              <Select value={scope} onChange={(e) => setScope(e.target.value)}>
                <option value="">All accessible servers ({hosts.length})</option>
                {hosts.map((h) => <option key={h.id} value={h.id}>{h.display_name || h.hostname}</option>)}
              </Select>
            </Field>
            <Field label="From (local time)"><Input type="datetime-local" value={fromVal} onChange={(e) => setFromVal(e.target.value)} /></Field>
            <Field label="To (local time)"><Input type="datetime-local" value={toVal} onChange={(e) => setToVal(e.target.value)} /></Field>
          </div>
          <div className="mt-3 flex flex-wrap items-center gap-2">
            <Button onClick={() => { setErr(''); setPreviewKey((k) => k + 1) }} disabled={!(fromMs > 0 && toMs > fromMs)}><FileText size={13} /> Generate preview</Button>
            <span className="mx-1 h-5 w-px bg-border" />
            <Button size="sm" variant="secondary" onClick={() => exportReport('pdf')}><FileDown size={13} /> Export PDF</Button>
            <Button size="sm" variant="secondary" onClick={() => exportReport('html')}><Download size={13} /> Export HTML</Button>
            <Button size="sm" variant="outline" onClick={() => exportReport('json')}>JSON</Button>
            <Button size="sm" variant="outline" onClick={() => exportReport('csv')}>CSV</Button>
            <span className="ml-auto text-[10px] text-muted">Scheduled report delivery is not enabled in this release; reports are generated on demand.</span>
          </div>
        </CardContent>
      </Card>

      {reportQ.isLoading && <div className="space-y-2"><Skeleton className="h-24" /><Skeleton className="h-40" /></div>}
      {reportQ.error && <ErrorBanner message={(reportQ.error as any)?.message || 'Report generation failed'} onRetry={() => reportQ.refetch()} />}
      {reportQ.data && (
        <Card>
          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/70 px-3.5 py-2.5">
            <span className="text-sm font-semibold text-fg">{reportQ.data.title}</span>
            <span className="text-[10px] text-muted">{formatDateTime(reportQ.data.from)} → {formatDateTime(reportQ.data.to)} · generated {formatDateTime(reportQ.data.generated_at)}</span>
          </div>
          <CardContent className="space-y-4">
            <ul className="space-y-1 text-xs text-fg">{reportQ.data.summary.map((l, i) => <li key={i} className="flex gap-2"><span className="mt-1.5 h-1 w-1 shrink-0 rounded-full bg-brand" /><span>{l}</span></li>)}</ul>
            {reportQ.data.metrics && reportQ.data.metrics.length > 0 && (
              <div>
                <div className="mb-1.5 text-[10px] font-semibold uppercase tracking-wider text-muted">Metrics</div>
                <div className="overflow-auto rounded border border-border">
                  <table className="w-full text-[11px]">
                    <thead className="bg-bg-2 text-[10px] uppercase text-muted"><tr><th className="px-2.5 py-1.5 text-left">Metric</th><th className="px-2 py-1.5 text-right">Avg</th><th className="px-2 py-1.5 text-right">Min</th><th className="px-2 py-1.5 text-right">Max</th><th className="px-2.5 py-1.5 text-right">Samples</th></tr></thead>
                    <tbody>
                      {reportQ.data.metrics.map((m) => (
                        <tr key={m.metric} className="border-t border-border/40"><td className="px-2.5 py-1.5 mono">{m.metric}</td><td className="px-2 py-1.5 text-right mono">{m.avg.toFixed(2)}</td><td className="px-2 py-1.5 text-right mono">{m.min.toFixed(2)}</td><td className="px-2 py-1.5 text-right mono">{m.max.toFixed(2)}</td><td className="px-2.5 py-1.5 text-right mono">{m.points}</td></tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </div>
            )}
            {reportQ.data.sections?.map((sec) => (
              <div key={sec.title}>
                <div className="mb-1 text-[10px] font-semibold uppercase tracking-wider text-muted">{sec.title}</div>
                <ul className="space-y-1 text-[11px] leading-relaxed text-fg">{sec.lines.map((l, i) => <li key={i} className="rounded border border-border/60 bg-bg-2 px-2 py-1">{l}</li>)}</ul>
              </div>
            ))}
          </CardContent>
        </Card>
      )}

      {/* Incident reports */}
      <Card>
        <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Individual incident report</div>
        <CardContent>
          {incidents.length === 0 ? <div className="text-xs text-muted">No incidents recorded for the selected server. Incident reports become available when an incident exists.</div> : (
            <div className="flex flex-wrap items-end gap-3">
              <Field label="Incident" className="min-w-[280px] flex-1">
                <Select value={selectedIncident} onChange={(e) => setIncidentId(e.target.value)}>
                  {incidents.map((i) => <option key={i.id} value={i.id}>[{i.severity}] {i.title} — {formatDateTime(i.start_ts)}</option>)}
                </Select>
              </Field>
              <Button variant="secondary" size="sm" onClick={() => exportIncident('pdf')}><FileDown size={13} /> PDF</Button>
              <Button variant="secondary" size="sm" onClick={() => exportIncident('html')}><Download size={13} /> HTML</Button>
              <Button variant="outline" size="sm" onClick={() => exportIncident('json')}>JSON</Button>
              <Button variant="outline" size="sm" onClick={() => exportIncident('csv')}>CSV</Button>
            </div>
          )}
          <div className="mt-2 text-[10px] text-muted">Incident reports include summary, evidence list, suspected causes with confidence and operator feedback, recommended steps and affected resources.</div>
        </CardContent>
      </Card>
    </div>
  )
}
