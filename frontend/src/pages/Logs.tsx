import { useEffect, useMemo, useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import {
  Bookmark, Crosshair as JumpToIcon, Download, FileText, Plus, Radio, RefreshCw, Search, ScrollText, Trash2, X,
} from 'lucide-react'
import { apiDelete, apiGet, apiPost, qs } from '@/lib/api'
import { useAppStore } from '@/store/app'
import { useSelectedHost } from '@/hooks/useHosts'
import { useTimeWindow } from '@/hooks/useTimeWindow'
import { useDebounced } from '@/hooks/useDebounce'
import { formatDateTime, formatShortDate, formatTimeOnly } from '@/lib/time'
import { cn } from '@/lib/utils'
import { Button, Card, CardContent, EmptyState, ErrorBanner, Field, Input, Modal, PageHeader, Select, SeverityBadge, Skeleton, Switch } from '@/components/ui'
import type { LogEntry, LogSource } from '@/lib/types'

export function LogsPage() {
  const navigate = useNavigate()
  const [urlParams, setUrlParams] = useSearchParams()
  const host = useSelectedHost()
  const hostId = useAppStore((s) => s.selectedHostId)
  const user = useAppStore((s) => s.user)
  const w = useTimeWindow()
  const now = useAppStore((s) => s.now)
  const saved = useAppStore((s) => s.logsSavedSearches)
  const addSaved = useAppStore((s) => s.addSavedSearch)
  const removeSaved = useAppStore((s) => s.removeSavedSearch)
  const setHistorical = useAppStore((s) => s.setHistorical)
  const isAdmin = user?.role === 'admin'

  const [q, setQ] = useState(urlParams.get('q') || '')
  const [severity, setSeverity] = useState('')
  const [source, setSource] = useState('')
  const [container, setContainer] = useState('')
  const [limit, setLimit] = useState(200)
  const [order, setOrder] = useState<'desc' | 'asc'>('desc')
  const [tail, setTail] = useState(true)
  const [selected, setSelected] = useState<Record<number, boolean>>({})
  const [ctxLog, setCtxLog] = useState<LogEntry | null>(null)
  const [saveOpen, setSaveOpen] = useState(false)
  const [saveName, setSaveName] = useState('')
  const [sourcesOpen, setSourcesOpen] = useState(false)
  const [srcForm, setSrcForm] = useState({ name: '', kind: 'file', path: '' })
  const [err, setErr] = useState('')
  const dq = useDebounced(q, 300)

  const from = w.live ? now - 24 * 3600_000 : w.from
  const to = w.live ? now : w.at || now
  const logsQ = useQuery({
    queryKey: ['logs', hostId, Math.round(from / 1000), Math.round(to / 1000), dq, severity, source, container, limit, order],
    queryFn: () => apiGet<{ logs: LogEntry[]; count: number }>(`/api/v1/hosts/${hostId}/logs${qs({ from: Math.round(from), to: Math.round(to), q: dq, severity, source, container, limit, order })}`),
    enabled: !!hostId,
    refetchInterval: tail && w.live ? 2000 : false,
    placeholderData: (p) => p,
  })
  const ctxQ = useQuery({
    queryKey: ['log-context', hostId, ctxLog?.id],
    queryFn: () => apiGet<{ logs: LogEntry[] }>(`/api/v1/logs/context${qs({ host: hostId, id: ctxLog!.id, before: 20, after: 20 })}`),
    enabled: !!hostId && !!ctxLog?.id,
  })
  const sourcesQ = useQuery({
    queryKey: ['log-sources', hostId],
    queryFn: () => apiGet<{ log_sources: LogSource[] }>(`/api/v1/log-sources${qs({ host: hostId })}`),
    enabled: !!hostId && sourcesOpen,
  })

  const logs = logsQ.data?.logs || []
  const selectedEntries = logs.filter((l) => l.id !== undefined && selected[l.id])
  const allSelected = logs.length > 0 && selectedEntries.length === logs.length

  const applySaved = (name: string) => {
    const s = saved.find((x) => x.name === name)
    if (!s) return
    setQ(s.query); setSeverity(s.severity || ''); setSource(s.source || '')
  }
  const saveSearch = () => {
    if (!saveName.trim()) return
    addSaved({ name: saveName.trim(), query: q, severity, source })
    setSaveName(''); setSaveOpen(false)
  }
  const jumpToMachine = (ts: number) => {
    setHistorical(ts)
    navigate('/time-machine')
  }
  const exportSelected = () => {
    const entries = selectedEntries.length > 0 ? selectedEntries : logs
    const blob = new Blob([JSON.stringify({ exported_at: new Date().toISOString(), note: 'Redacted by BlackBox before storage. Exported entries remain redacted.', entries }, null, 2)], { type: 'application/json' })
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url; a.download = `blackbox-logs-${new Date().toISOString().replace(/[:.]/g, '-')}.json`
    document.body.appendChild(a); a.click(); a.remove()
    setTimeout(() => URL.revokeObjectURL(url), 5000)
  }
  const addSource = async () => {
    setErr('')
    try {
      await apiPost('/api/v1/log-sources', { ...srcForm, host_id: hostId, enabled: true })
      setSrcForm({ name: '', kind: 'file', path: '' })
      sourcesQ.refetch()
    } catch (e: any) { setErr(e?.message || 'Failed to add log source') }
  }
  const delSource = async (id: string) => {
    try { await apiDelete(`/api/v1/log-sources/${id}`); sourcesQ.refetch() } catch { /* ignore */ }
  }

  return (
    <div className="space-y-4">
      <PageHeader
        icon={<ScrollText size={18} />}
        title="Logs"
        subtitle={host ? `${host.display_name || host.hostname} · ${w.live ? 'live tail and historical search' : `logs at ${formatDateTime(to)}`} · sensitive values redacted before storage` : 'Full-text log search'}
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <Button size="sm" variant="secondary" onClick={() => logsQ.refetch()}><RefreshCw size={13} /> Refresh</Button>
            <Button size="sm" variant="secondary" onClick={() => setSourcesOpen(true)}><FileText size={13} /> Log sources</Button>
            <Button size="sm" variant="outline" onClick={() => setSaveOpen(true)}><Bookmark size={13} /> Save search</Button>
            <Button size="sm" variant="outline" onClick={exportSelected}><Download size={13} /> Export {selectedEntries.length > 0 ? `(${selectedEntries.length})` : 'all'}</Button>
          </div>
        }
      />
      {!hostId && <EmptyState icon={<ScrollText size={24} />} title="No server selected" description="Select a server from the selector above." />}

      <Card>
        <div className="flex flex-wrap items-center gap-2 p-2.5">
          <div className="relative min-w-[220px] flex-1">
            <Search size={13} className="pointer-events-none absolute left-2.5 top-2.5 text-muted" />
            <Input className="pl-8" value={q} onChange={(e) => setQ(e.target.value)} placeholder="Full-text search (FTS5) — e.g. error backup, 'disk full'…" />
          </div>
          <Select value={severity} onChange={(e) => setSeverity(e.target.value)} className="w-[130px]" aria-label="Severity">
            <option value="">All severities</option><option value="emergency">Emergency</option><option value="critical">Critical</option><option value="warning">Warning</option><option value="notice">Notice</option><option value="info">Info</option>
          </Select>
          <Input value={source} onChange={(e) => setSource(e.target.value)} placeholder="Source" className="w-[120px]" />
          <Input value={container} onChange={(e) => setContainer(e.target.value)} placeholder="Container id" className="w-[120px]" />
          <Select value={String(limit)} onChange={(e) => setLimit(Number(e.target.value))} className="w-[92px]" aria-label="Limit">
            <option value="100">100</option><option value="200">200</option><option value="500">500</option><option value="1000">1000</option>
          </Select>
          <Select value={order} onChange={(e) => setOrder(e.target.value as any)} className="w-[100px]" aria-label="Order">
            <option value="desc">Newest first</option><option value="asc">Oldest first</option>
          </Select>
          <label className="flex items-center gap-1.5 text-[11px] text-muted"><Switch checked={tail} onChange={setTail} label="Live tail" /> Live tail (2s)</label>
        </div>
        {saved.length > 0 && (
          <div className="flex flex-wrap items-center gap-1.5 border-t border-border/60 px-2.5 py-1.5">
            <span className="text-[10px] uppercase tracking-wide text-muted">Saved searches:</span>
            {saved.map((s) => (
              <span key={s.name} className="inline-flex items-center gap-1 rounded border border-border bg-bg-2 px-1.5 py-0.5 text-[10px]">
                <button type="button" onClick={() => applySaved(s.name)} className="text-fg hover:text-brand-2">{s.name}</button>
                <button type="button" onClick={() => removeSaved(s.name)} className="text-muted hover:text-critical" aria-label={`Delete saved search ${s.name}`}><X size={10} /></button>
              </span>
            ))}
          </div>
        )}
        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border/60 px-3 py-1.5 text-[10px] text-muted">
          <span>{logsQ.data?.count ?? 0} entries · {w.live ? `last 24h (window ${formatShortDate(from)} → ${formatShortDate(to)})` : `${formatShortDate(w.from)} → ${formatShortDate(to)}`} · timestamps shown in local time, stored in UTC</span>
          <span>{logs.length > 0 && <button className="hover:text-fg" onClick={() => setSelected(allSelected ? {} : Object.fromEntries(logs.map((l) => [l.id!, true])))}>{allSelected ? 'Clear selection' : 'Select all'}</button>}</span>
        </div>
      </Card>

      {logsQ.error && <ErrorBanner message={(logsQ.error as any)?.message || 'Failed to load logs'} onRetry={() => logsQ.refetch()} />}

      <Card>
        {logsQ.isLoading && !logsQ.data && <div className="space-y-1 p-3"><Skeleton className="h-6" /><Skeleton className="h-6" /><Skeleton className="h-6" /></div>}
        {!logsQ.isLoading && logs.length === 0 && (
          <div className="px-4 py-10 text-center text-xs text-muted">
            No log entries recorded for this host and range. Log ingestion is opt-in: authorize log files or journal units under Log sources (redaction runs before persistence). The embedded recorder can also read <code className="mono">BLACKBOX_LOG_PATHS</code>.
          </div>
        )}
        {logs.length > 0 && (
          <div className="divide-y divide-border/40">
            {logs.map((l, i) => (
              <div key={l.id ?? i} className={cn('flex items-start gap-2 px-3 py-1.5 text-[11px] hover:bg-bg-2/60', selected[l.id!] && 'bg-info/5')}>
                <input type="checkbox" className="mt-1 accent-[rgb(var(--c-brand))]" checked={!!selected[l.id!]} onChange={(e) => setSelected((s) => ({ ...s, [l.id!]: e.target.checked }))} aria-label="Select log entry" />
                <span className="mono w-[86px] shrink-0 text-muted">{formatShortDate(l.ts)} {formatTimeOnly(l.ts)}</span>
                <SeverityBadge severity={l.severity} compact />
                <span className="w-[110px] shrink-0 truncate text-muted">{l.source || 'log'}{l.container_id ? ` · ${l.container_id}` : ''}</span>
                <button type="button" onClick={() => setCtxLog(l)} className="mono min-w-0 flex-1 whitespace-pre-wrap break-all text-left text-fg hover:text-brand-2" title="Show context">
                  {l.message}
                </button>
                {l.redacted && <span className="shrink-0 rounded border border-border px-1 text-[9px] uppercase text-muted">redacted</span>}
                <button type="button" onClick={() => jumpToMachine(l.ts)} className="shrink-0 text-muted hover:text-brand-2" title="Jump to Time Machine"><JumpToIcon size={12} /></button>
              </div>
            ))}
          </div>
        )}
      </Card>

      {/* Context modal */}
      <Modal open={!!ctxLog} onClose={() => setCtxLog(null)} title="Log context" wide footer={<><Button variant="secondary" onClick={() => { if (ctxLog) jumpToMachine(ctxLog.ts); setCtxLog(null) }}><JumpToIcon size={13} /> Open in Time Machine</Button><Button variant="ghost" onClick={() => setCtxLog(null)}>Close</Button></>}>
        {ctxLog && (
          <>
            <div className="mb-3 text-[11px] text-muted">Entry {formatDateTime(ctxLog.ts)} · source {ctxLog.source} · severity {ctxLog.severity} · redaction applied before storage</div>
            {ctxQ.isLoading && <Skeleton className="h-40" />}
            <div className="max-h-[50vh] space-y-1 overflow-auto rounded border border-border bg-bg-2 p-2">
              {(ctxQ.data?.logs || []).map((l, i) => (
                <div key={l.id ?? i} className={cn('flex gap-2 rounded px-1.5 py-1 text-[11px]', l.id === ctxLog.id && 'bg-brand/15')}>
                  <span className="mono w-[80px] shrink-0 text-muted">{formatTimeOnly(l.ts)}</span>
                  <SeverityBadge severity={l.severity} compact />
                  <span className="mono min-w-0 flex-1 break-all text-fg">{l.message}</span>
                </div>
              ))}
            </div>
          </>
        )}
      </Modal>

      {/* Save search modal */}
      <Modal open={saveOpen} onClose={() => setSaveOpen(false)} title="Save search" footer={<><Button variant="ghost" onClick={() => setSaveOpen(false)}>Cancel</Button><Button onClick={saveSearch} disabled={!saveName.trim()}>Save</Button></>}>
        <Field label="Search name" hint="Saves query, severity and source filters in this browser.">
          <Input value={saveName} onChange={(e) => setSaveName(e.target.value)} placeholder="e.g. Nginx errors" />
        </Field>
      </Modal>

      {/* Log sources modal */}
      <Modal open={sourcesOpen} onClose={() => setSourcesOpen(false)} title="Log sources" wide footer={<Button variant="secondary" onClick={() => setSourcesOpen(false)}>Close</Button>}>
        <div className="space-y-3">
          <div className="rounded border border-border bg-bg-2 p-3 text-[11px] leading-relaxed text-muted">
            <b className="text-fg">Privacy:</b> log ingestion is opt-in. Common credentials, authorization headers, API keys, tokens, passwords, JWTs and private keys are redacted before records are persisted. Raw logs stay local by default and are not shared with a Fleet master unless log sharing is explicitly enabled on the member.
          </div>
          {err && <div className="rounded border border-critical/40 bg-critical/10 px-3 py-2 text-xs text-critical">{err}</div>}
          {isAdmin && (
            <div className="grid gap-2 rounded border border-border p-3 sm:grid-cols-3">
              <Field label="Source name"><Input value={srcForm.name} onChange={(e) => setSrcForm({ ...srcForm, name: e.target.value })} placeholder="nginx access" /></Field>
              <Field label="Kind">
                <Select value={srcForm.kind} onChange={(e) => setSrcForm({ ...srcForm, kind: e.target.value })}>
                  <option value="file">Authorized log file</option>
                  <option value="journal">systemd journal unit</option>
                </Select>
              </Field>
              <Field label={srcForm.kind === 'journal' ? 'Unit name' : 'File path'} hint={srcForm.kind === 'journal' ? 'Requires journal ingestion enabled on recorder' : 'Absolute path; file must be readable by recorder'}>
                <Input value={srcForm.path} onChange={(e) => setSrcForm({ ...srcForm, path: e.target.value })} placeholder={srcForm.kind === 'journal' ? 'nginx.service' : '/var/log/nginx/access.log'} />
              </Field>
              <div className="sm:col-span-3"><Button size="sm" onClick={addSource}><Plus size={13} /> Add source</Button></div>
            </div>
          )}
          <div className="space-y-1.5">
            {(sourcesQ.data?.log_sources || []).length === 0 && <div className="text-xs text-muted">No log sources configured for this host. You can also set BLACKBOX_LOG_PATHS on the recorder.</div>}
            {(sourcesQ.data?.log_sources || []).map((s) => (
              <div key={s.id} className="flex items-center justify-between gap-2 rounded border border-border bg-bg-2 px-2.5 py-1.5 text-[11px]">
                <div><span className="text-fg">{s.name}</span> <span className="mono text-muted">{s.kind} · {s.path || '*'} · redaction {s.redaction_profile || 'default'} · {s.enabled ? 'enabled' : 'disabled'}</span></div>
                {isAdmin && <button onClick={() => delSource(s.id)} className="text-muted hover:text-critical" aria-label="Delete log source"><Trash2 size={12} /></button>}
              </div>
            ))}
          </div>
        </div>
      </Modal>
    </div>
  )
}
