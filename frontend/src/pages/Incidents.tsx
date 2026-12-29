import { useEffect, useMemo, useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import {
  Archive, ArrowLeft, Check, CheckCircle2, ChevronRight, Clock, Download, ExternalLink, Film,
  FileDown, History, Play, RotateCcw, ShieldAlert, ThumbsDown, ThumbsUp, TriangleAlert, XCircle,
} from 'lucide-react'
import { apiGet, apiPatch, downloadFile, qs } from '@/lib/api'
import { useAppStore } from '@/store/app'
import { useSelectedHost } from '@/hooks/useHosts'
import { useTimeWindow } from '@/hooks/useTimeWindow'
import { formatDateTime, formatShortDate, formatClock } from '@/lib/time'
import { cn, formatDuration, formatPct } from '@/lib/utils'
import { Button, Card, CardContent, EmptyState, ErrorBanner, Input, PageHeader, Progress, Select, SeverityBadge, Skeleton, Tabs, Textarea } from '@/components/ui'
import type { Incident } from '@/lib/types'

const STATUS_TABS = [
  { value: '', label: 'All' },
  { value: 'active', label: 'Active' },
  { value: 'resolved', label: 'Resolved' },
  { value: 'archived', label: 'Archived' },
]

export function IncidentsPage() {
  const navigate = useNavigate()
  const [params, setParams] = useSearchParams()
  const selectedId = params.get('id') || ''
  const host = useSelectedHost()
  const hostId = useAppStore((s) => s.selectedHostId)
  const w = useTimeWindow()
  const setHistorical = useAppStore((s) => s.setHistorical)
  const setRange = useAppStore((s) => s.setRange)
  const [statusTab, setStatusTab] = useState('')
  const [severity, setSeverity] = useState('')
  const [search, setSearch] = useState('')
  const [notes, setNotes] = useState('')
  const [resNotes, setResNotes] = useState('')
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')

  const listQ = useQuery({
    queryKey: ['incidents', hostId, statusTab, severity, w.mode === 'live' ? 'live' : w.from, w.live ? w.now : w.to],
    queryFn: () => apiGet<{ incidents: Incident[] }>(`/api/v1/incidents${qs({ host: hostId, status: statusTab || undefined, severity: severity || undefined, from: w.from, to: w.live ? w.now : w.to, limit: 200 })}`),
    enabled: !!hostId,
    refetchInterval: w.live ? 10_000 : false,
  })

  const detailQ = useQuery({
    queryKey: ['incident', selectedId],
    queryFn: () => apiGet<{ incident: Incident }>(`/api/v1/incidents/${selectedId}`),
    enabled: !!selectedId,
  })
  const inc = detailQ.data?.incident

  useEffect(() => {
    setError('')
    setNotes(inc?.notes || '')
    setResNotes(inc?.resolution_notes || '')
  }, [inc?.id, inc?.notes, inc?.resolution_notes])

  const incidents = useMemo(() => {
    let list = listQ.data?.incidents || []
    if (search.trim()) {
      const q = search.toLowerCase()
      list = list.filter((i) => `${i.title} ${i.description} ${i.category} ${i.host_name || ''}`.toLowerCase().includes(q))
    }
    return list
  }, [listQ.data, search])

  const select = (id: string) => {
    const p = new URLSearchParams(params)
    if (id) p.set('id', id)
    else p.delete('id')
    setParams(p, { replace: true })
  }

  const feedback = async (label: string, fb: string) => {
    if (!inc) return
    setError('')
    try {
      await apiPatch(`/api/v1/incidents/${inc.id}`, { cause_label: label, cause_feedback: fb })
      detailQ.refetch()
    } catch (e: any) {
      setError(e?.message || 'Failed to update cause feedback')
    }
  }

  const mutate = async (patch: Record<string, any>) => {
    if (!inc) return
    setSaving(true)
    setError('')
    try {
      const res = await apiPatch<{ incident: Incident }>(`/api/v1/incidents/${inc.id}`, patch)
      detailQ.refetch()
      listQ.refetch()
      if (res.incident) {
        setNotes(res.incident.notes || '')
        setResNotes(res.incident.resolution_notes || '')
      }
    } catch (e: any) {
      setError(e?.message || 'Failed to update incident')
    } finally {
      setSaving(false)
    }
  }

  const replay = (target: Incident) => {
    const spanMs = Math.max(15 * 60_000, Math.min(6 * 3600_000, ((target.end_ts || target.start_ts) - target.start_ts) + 10 * 60_000))
    setRange(`custom:${spanMs}`)
    setHistorical(target.end_ts || target.start_ts || Date.now())
    navigate('/time-machine')
  }

  const jumpToEvidence = (ts: number) => {
    setRange('15m')
    setHistorical(ts)
    navigate('/time-machine')
  }

  const exportFile = (format: string) => {
    if (!inc) return
    downloadFile(`/api/v1/incidents/${inc.id}/report?format=${format}`, `blackbox-incident-${inc.id}.${format}`).catch((e) => setError(e?.message || 'Export failed'))
  }

  const apiBase = `/api/v1/incidents/${selectedId}/report`

  return (
    <div className="space-y-4">
      <PageHeader
        icon={<TriangleAlert size={18} />}
        title="Incidents"
        subtitle={`Deterministic incident detection and evidence-based reconstruction${w.live ? ' · incidents overlapping the current window' : ` · overlapping ${formatShortDate(w.from)} → ${formatShortDate(w.to)}`}`}
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <Input value={search} onChange={(e) => setSearch(e.target.value)} placeholder="Filter incidents…" className="w-[180px]" />
            <Select value={severity} onChange={(e) => setSeverity(e.target.value)} aria-label="Severity filter">
              <option value="">All severities</option>
              <option value="emergency">Emergency</option>
              <option value="critical">Critical</option>
              <option value="warning">Warning</option>
              <option value="notice">Notice</option>
              <option value="info">Information</option>
            </Select>
          </div>
        }
      />

      <Tabs value={statusTab} onChange={setStatusTab} items={STATUS_TABS} />

      {listQ.error && <ErrorBanner message={(listQ.error as any)?.message || 'Failed to load incidents'} onRetry={() => listQ.refetch()} />}

      <div className="grid gap-4 lg:grid-cols-[350px_1fr]">
        <div className={cn('space-y-2', selectedId && 'order-2 lg:order-1')}>
          {listQ.isLoading && !listQ.data && <div className="space-y-2"><Skeleton className="h-20" /><Skeleton className="h-20" /><Skeleton className="h-20" /></div>}
          {!listQ.isLoading && incidents.length === 0 && (
            <EmptyState icon={<CheckCircle2 size={24} />} title="No incidents in this window" description="Expand the global time range or clear filters. Incidents are created by deterministic detectors and alert rules; no synthetic incidents are generated in normal operation." />
          )}
          {incidents.map((i) => (
            <button
              key={i.id}
              type="button"
              onClick={() => select(i.id)}
              className={cn(
                'block w-full rounded-lg border p-3 text-left transition-colors',
                selectedId === i.id ? 'border-brand/60 bg-brand/8' : 'border-border bg-panel hover:border-border/90 hover:bg-bg-2',
              )}
            >
              <div className="flex items-start justify-between gap-2">
                <span className="text-xs font-medium text-fg leading-snug">{i.title}</span>
                <SeverityBadge severity={i.severity} />
              </div>
              <div className="mt-1.5 flex flex-wrap items-center gap-x-2 gap-y-1 text-[10px] text-muted">
                <span className={cn('rounded border px-1 py-0.5 uppercase', i.status === 'resolved' ? 'border-healthy/30 text-healthy' : i.status === 'archived' ? 'border-border text-muted' : 'border-warn/40 text-warn')}>{i.status}</span>
                <span>{i.host_name || i.host_id}</span>
                <span>·</span>
                <span>{formatShortDate(i.start_ts)}</span>
                {i.end_ts && <><span>·</span><span>{formatDuration(i.end_ts - i.start_ts)}</span></>}
              </div>
              {i.description && <div className="mt-1 line-clamp-2 text-[11px] text-muted">{i.description}</div>}
              <div className="mt-1.5 flex items-center gap-2 text-[10px] text-muted">
                <span>confidence {i.confidence}%</span>
                {(i.historical_count || 0) > 0 && <span>· {i.historical_count} previous</span>}
                {(i.acknowledged_at || 0) > 0 && <span className="text-info">· acknowledged</span>}
                {(i.causes?.length || 0) > 0 && <span>· {i.causes!.length} factor(s)</span>}
              </div>
            </button>
          ))}
        </div>

        <div className={cn(selectedId ? 'order-1 lg:order-2' : 'hidden lg:block lg:order-2')}>
          {!selectedId && (
            <EmptyState icon={<ShieldAlert size={26} />} title="Select an incident to inspect its evidence" description="Every incident includes confirmed observations, suspected contributing factors with confidence, recommended troubleshooting steps and a replayable historical context." />
          )}
          {selectedId && detailQ.isLoading && !inc && <div className="space-y-3"><Skeleton className="h-24" /><Skeleton className="h-40" /><Skeleton className="h-32" /></div>}
          {selectedId && detailQ.error && <ErrorBanner message={(detailQ.error as any)?.message || 'Incident not found'} onRetry={() => detailQ.refetch()} />}
          {inc && (
            <div className="space-y-4">
              <Card>
                <CardContent>
                  <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-2">
                        <SeverityBadge severity={inc.severity} />
                        <span className="rounded border border-border px-1.5 py-0.5 text-[10px] uppercase text-muted">{inc.status}</span>
                        {inc.synthetic && <span className="rounded bg-brand/20 px-1.5 py-0.5 text-[10px] font-bold text-brand-2">SYNTHETIC DEMO</span>}
                        {inc.acknowledged_at && <span className="rounded border border-info/40 bg-info/10 px-1.5 py-0.5 text-[10px] text-info">Acknowledged by {inc.acknowledged_by}</span>}
                      </div>
                      <h2 className="mt-2 text-base font-semibold leading-snug tracking-tight">{inc.title}</h2>
                      <p className="mt-1 max-w-3xl text-xs leading-relaxed text-muted">{inc.description}</p>
                    </div>
                    <Button variant="ghost" size="sm" onClick={() => select('')} className="lg:hidden"><ArrowLeft size={13} /> Back</Button>
                  </div>
                  <div className="mt-3 grid gap-2 text-[11px] sm:grid-cols-2 lg:grid-cols-4">
                    <div className="rounded border border-border bg-bg-2 p-2"><div className="text-[10px] uppercase text-muted">Server</div><div className="mt-0.5 truncate text-fg">{inc.host_name || inc.host_id}</div></div>
                    <div className="rounded border border-border bg-bg-2 p-2"><div className="text-[10px] uppercase text-muted">Start</div><div className="mono mt-0.5 text-fg">{formatDateTime(inc.start_ts)}</div></div>
                    <div className="rounded border border-border bg-bg-2 p-2"><div className="text-[10px] uppercase text-muted">Duration</div><div className="mono mt-0.5 text-fg">{inc.end_ts ? formatDuration(inc.end_ts - inc.start_ts) : `ongoing (${formatDuration(Math.max(0, Date.now() - inc.start_ts))})`}</div></div>
                    <div className="rounded border border-border bg-bg-2 p-2"><div className="text-[10px] uppercase text-muted">Category</div><div className="mt-0.5 truncate text-fg">{inc.category.replace(/_/g, ' ')}</div></div>
                  </div>
                  <div className="mt-3 rounded border border-border bg-bg-2 p-3">
                    <div className="flex items-center justify-between text-[11px]"><span className="font-medium text-fg">Confidence</span><span className="mono text-brand-2">{inc.confidence}%</span></div>
                    <Progress value={inc.confidence} className="mt-1.5" color={inc.confidence >= 85 ? 'bg-healthy' : inc.confidence >= 60 ? 'bg-brand' : 'bg-warn'} />
                    {inc.confidence_explanation && <p className="mt-2 text-[11px] leading-relaxed text-muted">{inc.confidence_explanation}</p>}
                    {(inc.historical_count || 0) > 0 && (
                      <div className="mt-2 flex items-center gap-1.5 text-[11px] text-muted"><History size={12} /> This problem has occurred <span className="font-medium text-fg">{inc.historical_count}</span> time(s) before.</div>
                    )}
                  </div>
                  <div className="mt-3 flex flex-wrap gap-2">
                    <Button size="sm" variant="secondary" onClick={() => replay(inc)}><Play size={13} /> Replay on Time Machine</Button>
                    <Button size="sm" variant="secondary" onClick={() => mutate({ acknowledged: !inc.acknowledged_at })} disabled={saving}>
                      {inc.acknowledged_at ? <><RotateCcw size={13} /> Unacknowledge</> : <><Check size={13} /> Acknowledge</>}
                    </Button>
                    {inc.status !== 'resolved' && inc.status !== 'archived' && (
                      <Button size="sm" variant="outline" onClick={() => mutate({ status: 'resolved' })} disabled={saving}><CheckCircle2 size={13} /> Mark resolved</Button>
                    )}
                    {inc.status === 'resolved' || inc.status === 'archived' ? (
                      <Button size="sm" variant="ghost" onClick={() => mutate({ status: 'active' })} disabled={saving}>Reopen</Button>
                    ) : null}
                    <Button size="sm" variant="ghost" onClick={() => mutate({ archived: !inc.archived_at })} disabled={saving}><Archive size={13} /> {inc.archived_at ? 'Unarchive' : 'Archive'}</Button>
                    <div className="ml-auto flex flex-wrap gap-1">
                      <Button size="sm" variant="outline" onClick={() => exportFile('pdf')}><FileDown size={12} /> PDF</Button>
                      <Button size="sm" variant="outline" onClick={() => exportFile('html')}><Download size={12} /> HTML</Button>
                      <Button size="sm" variant="ghost" onClick={() => exportFile('json')}>JSON</Button>
                      <Button size="sm" variant="ghost" onClick={() => exportFile('csv')}>CSV</Button>
                    </div>
                  </div>
                </CardContent>
              </Card>

              {error && <ErrorBanner message={error} />}

              {/* Suspected causes */}
              <Card>
                <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Suspected contributing factors</div>
                <CardContent className="space-y-2.5">
                  {(inc.causes?.length || 0) === 0 && <div className="text-xs text-muted">Insufficient evidence to suggest a contributing factor. This is reported honestly rather than guessing.</div>}
                  {inc.causes?.map((c) => (
                    <div key={c.label} className="rounded border border-border bg-bg-2 p-3">
                      <div className="flex flex-wrap items-start justify-between gap-2">
                        <div className="min-w-0">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <span className="text-xs font-medium text-fg">{c.label}</span>
                            <span className={cn('rounded border px-1.5 py-0.5 text-[9px] font-semibold uppercase tracking-wide',
                              c.relation === 'confirmed' ? 'border-healthy/40 bg-healthy/10 text-healthy'
                                : c.relation === 'likely' ? 'border-warn/40 bg-warn/10 text-warn'
                                  : 'border-border text-muted')}>{c.relation}</span>
                            <span className="mono text-[10px] text-muted">confidence {c.confidence}%</span>
                          </div>
                          <p className="mt-1 text-[11px] leading-relaxed text-muted">{c.explanation}</p>
                          {c.factors && c.factors.length > 0 && (
                            <ul className="mt-1.5 space-y-0.5">
                              {c.factors.map((f, i) => <li key={i} className="flex items-center gap-1.5 text-[10px] text-muted"><span className="h-1 w-1 rounded-full bg-border" />{f}</li>)}
                            </ul>
                          )}
                        </div>
                        <div className="flex shrink-0 items-center gap-1">
                          <Button size="sm" variant={c.feedback === 'confirmed' ? 'default' : 'outline'} onClick={() => feedback(c.label, c.feedback === 'confirmed' ? '' : 'confirmed')} title="Confirm this factor"><ThumbsUp size={12} /> Confirm</Button>
                          <Button size="sm" variant={c.feedback === 'rejected' ? 'danger' : 'outline'} onClick={() => feedback(c.label, c.feedback === 'rejected' ? '' : 'rejected')} title="Reject this factor"><ThumbsDown size={12} /> Reject</Button>
                        </div>
                      </div>
                      {c.feedback && <div className="mt-2 text-[10px] text-muted">Operator feedback: <span className={c.feedback === 'confirmed' ? 'text-healthy' : 'text-critical'}>{c.feedback}</span>. Feedback is preserved when analysis reruns.</div>}
                    </div>
                  ))}
                  <p className="text-[10px] leading-relaxed text-muted/80">
                    Factors are generated by deterministic rules and correlation over recorded observations. Correlation alone is never presented as proven causation. BlackBox never executes remediation commands.
                  </p>
                </CardContent>
              </Card>

              {/* Evidence */}
              <Card>
                <div className="flex items-center justify-between border-b border-border/70 px-3.5 py-2.5">
                  <span className="text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Evidence ({inc.evidence?.length || 0})</span>
                  <span className="text-[10px] text-muted">Click an item to jump to its position in the Time Machine</span>
                </div>
                <CardContent className="p-0">
                  {(inc.evidence?.length || 0) === 0 && <div className="px-3.5 py-5 text-center text-xs text-muted">No evidence items recorded.</div>}
                  <div className="divide-y divide-border/40">
                    {inc.evidence?.map((ev, i) => (
                      <button
                        key={ev.id ?? i}
                        type="button"
                        onClick={() => jumpToEvidence(ev.ts)}
                        className="flex w-full items-start gap-2.5 px-3.5 py-2.5 text-left hover:bg-bg-2"
                        title="Jump to this evidence on the Time Machine"
                      >
                        <span className="mono mt-0.5 shrink-0 text-[10px] text-muted">{formatClock(ev.ts, true)}</span>
                        <span className={cn('mt-0.5 shrink-0 rounded border px-1 py-0.5 text-[9px] uppercase',
                          ev.relation === 'confirmed' ? 'border-healthy/40 text-healthy' : ev.relation === 'likely' ? 'border-warn/40 text-warn' : 'border-border text-muted')}>{ev.relation || 'confirmed'}</span>
                        <span className="min-w-0 flex-1">
                          <span className="block text-xs text-fg">{ev.label}</span>
                          <span className="mt-0.5 block text-[11px] text-muted">{ev.detail}</span>
                          <span className="mt-0.5 block text-[10px] text-muted/70">{ev.kind} · {ev.observed ? 'observed observation' : 'inferred condition'}</span>
                        </span>
                        <ExternalLink size={12} className="mt-1 shrink-0 text-muted" />
                      </button>
                    ))}
                  </div>
                </CardContent>
              </Card>

              <div className="grid gap-4 lg:grid-cols-2">
                <Card>
                  <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Recommended troubleshooting steps</div>
                  <CardContent>
                    {(inc.recommended_steps?.length || 0) === 0 ? <div className="text-xs text-muted">No specific steps recorded.</div> : (
                      <ol className="space-y-2">
                        {inc.recommended_steps!.map((s, i) => (
                          <li key={i} className="flex gap-2 text-xs leading-relaxed text-fg"><span className="mono flex h-4 w-4 shrink-0 items-center justify-center rounded border border-border bg-bg-2 text-[10px] text-brand-2">{i + 1}</span><span>{s}</span></li>
                        ))}
                      </ol>
                    )}
                    {((inc.affected_containers?.length || 0) + (inc.affected_services?.length || 0) + (inc.affected_processes?.length || 0)) > 0 && (
                      <div className="mt-3 space-y-1.5 border-t border-border/60 pt-2.5 text-[11px]">
                        {inc.affected_containers && inc.affected_containers.length > 0 && <div><span className="text-muted">Containers:</span> {inc.affected_containers.join(', ')}</div>}
                        {inc.affected_services && inc.affected_services.length > 0 && <div><span className="text-muted">Services:</span> {inc.affected_services.join(', ')}</div>}
                        {inc.affected_processes && inc.affected_processes.length > 0 && <div><span className="text-muted">Processes:</span> {inc.affected_processes.join(', ')}</div>}
                      </div>
                    )}
                  </CardContent>
                </Card>

                <Card>
                  <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Operator notes & resolution</div>
                  <CardContent className="space-y-3">
                    <div>
                      <div className="mb-1 text-[11px] text-muted">Notes</div>
                      <Textarea rows={3} value={notes} onChange={(e) => setNotes(e.target.value)} placeholder="What did you observe or do?" />
                      <div className="mt-1.5 flex justify-end"><Button size="sm" variant="secondary" disabled={saving} onClick={() => mutate({ notes })}>Save notes</Button></div>
                    </div>
                    <div>
                      <div className="mb-1 text-[11px] text-muted">Resolution notes</div>
                      <Textarea rows={3} value={resNotes} onChange={(e) => setResNotes(e.target.value)} placeholder="How was it resolved / what was the root cause?" />
                      <div className="mt-1.5 flex justify-end"><Button size="sm" variant="secondary" disabled={saving} onClick={() => mutate({ resolution_notes: resNotes })}>Save resolution</Button></div>
                    </div>
                    {inc.archived_at && <div className="text-[10px] text-muted">Archived {formatDateTime(inc.archived_at)}</div>}
                  </CardContent>
                </Card>
              </div>

              <div className="text-[10px] text-muted">
                Incident ID <span className="mono">{inc.id}</span> · detected {formatDateTime(inc.detected_ts)} · last updated {formatDateTime(inc.updated_ts)}
                {inc.rule_id && <> · rule <span className="mono">{inc.rule_id}</span></>}
              </div>
            </div>
          )}
        </div>
      </div>
    </div>
  )
}
