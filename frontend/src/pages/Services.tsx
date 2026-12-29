import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Globe, Plus, Trash2, Edit3, Link2, ShieldCheck } from 'lucide-react'
import { apiDelete, apiGet, apiPatch, apiPost, qs } from '@/lib/api'
import { useAppStore } from '@/store/app'
import { useSelectedHost } from '@/hooks/useHosts'
import { useTimeWindow } from '@/hooks/useTimeWindow'
import { formatClock, formatDateTime, formatShortDate } from '@/lib/time'
import { cn, formatDuration } from '@/lib/utils'
import { Button, Card, CardContent, EmptyState, ErrorBanner, Field, Input, Modal, PageHeader, Select, Skeleton, StatusDot, Switch } from '@/components/ui'
import { TimeSeriesChart } from '@/components/TimeSeriesChart'
import type { ServiceCheck, ServiceDependency, ServiceState } from '@/lib/types'

export function ServicesPage() {
  const host = useSelectedHost()
  const hostId = useAppStore((s) => s.selectedHostId)
  const user = useAppStore((s) => s.user)
  const w = useTimeWindow()
  const now = useAppStore((s) => s.now)
  const ts = w.live ? now : w.at || now
  const isAdmin = user?.role === 'admin'
  const [modal, setModal] = useState<{ mode: 'create' | 'edit'; check?: ServiceCheck } | null>(null)
  const [selected, setSelected] = useState<string>('')
  const [depOpen, setDepOpen] = useState(false)
  const [err, setErr] = useState('')

  const [form, setForm] = useState<Partial<ServiceCheck>>({ name: '', kind: 'http', target: '', interval_sec: 30, timeout_ms: 5000, expected_status: 200, response_threshold_ms: 0, retries: 1, enabled: true })
  const [depForm, setDepForm] = useState({ source_service: '', target_service: '', source_host_id: hostId, target_host_id: hostId, description: '' })

  const statesQ = useQuery({
    queryKey: ['host-services', hostId, Math.round(ts / 1000)],
    queryFn: () => apiGet<{ services: ServiceState[] }>(`/api/v1/hosts/${hostId}/services${qs({ ts: Math.round(ts) })}`),
    enabled: !!hostId,
    refetchInterval: w.live ? 15_000 : false,
    placeholderData: (p) => p,
  })
  const checksQ = useQuery({
    queryKey: ['service-checks', hostId],
    queryFn: () => apiGet<{ checks: ServiceCheck[] }>(`/api/v1/services${qs({ host: hostId })}`),
    enabled: !!hostId,
  })
  const depsQ = useQuery({
    queryKey: ['service-deps'],
    queryFn: () => apiGet<{ dependencies: ServiceDependency[] }>('/api/v1/service-dependencies'),
    enabled: !!hostId,
  })
  const activeCheckId = selected || statesQ.data?.services?.[0]?.check.id || ''
  const resultsQ = useQuery({
    queryKey: ['service-results', activeCheckId, Math.round(w.from / 1000), Math.round(w.to / 1000)],
    queryFn: () => apiGet<{ results: any[] }>(`/api/v1/services/${activeCheckId}/results${qs({ from: Math.round(w.from), to: Math.round(w.to), limit: 1000 })}`),
    enabled: !!activeCheckId,
  })

  const states = statesQ.data?.services || []
  const checks = checksQ.data?.checks || []
  const results = resultsQ.data?.results || []
  const chartResults = [...results].reverse()
  const statusByHost = useHostStatusMap()

  const openCreate = () => {
    setForm({ host_id: hostId, name: '', kind: 'http', target: '', interval_sec: 30, timeout_ms: 5000, expected_status: 200, response_threshold_ms: 0, retries: 1, enabled: true })
    setErr(''); setModal({ mode: 'create' })
  }
  const openEdit = (c: ServiceCheck) => {
    setForm({ ...c, host_id: c.host_id || hostId })
    setErr(''); setModal({ mode: 'edit', check: c })
  }
  const save = async () => {
    setErr('')
    try {
      const payload = { ...form, host_id: form.host_id || hostId }
      if (modal?.mode === 'edit' && modal.check?.id) {
        await apiPatch(`/api/v1/services/${modal.check.id}`, payload)
      } else {
        await apiPost('/api/v1/services', payload)
      }
      setModal(null)
      checksQ.refetch(); statesQ.refetch()
    } catch (e: any) { setErr(e?.message || 'Failed to save check') }
  }
  const remove = async (id: string) => {
    if (!confirm('Delete this service check and its recorded results?')) return
    try { await apiDelete(`/api/v1/services/${id}`); checksQ.refetch(); statesQ.refetch() } catch (e: any) { setErr(e?.message || 'Failed to delete') }
  }
  const addDep = async () => {
    setErr('')
    try {
      await apiPost('/api/v1/service-dependencies', depForm)
      setDepOpen(false)
      setDepForm({ source_service: '', target_service: '', source_host_id: hostId, target_host_id: hostId, description: '' })
      depsQ.refetch()
    } catch (e: any) { setErr(e?.message || 'Failed to add dependency') }
  }
  const delDep = async (id: string) => {
    try { await apiDelete(`/api/v1/service-dependencies/${id}`); depsQ.refetch() } catch { /* ignore */ }
  }

  const x = chartResults.map((r) => r.ts)
  return (
    <div className="space-y-4">
      <PageHeader
        icon={<Globe size={18} />}
        title="Services & uptime"
        subtitle={host ? `${host.display_name || host.hostname} · ${w.live ? 'current service health' : `service health at ${formatDateTime(ts)}`}` : 'Authorized availability checks'}
        actions={isAdmin ? <Button size="sm" variant="secondary" onClick={openCreate}><Plus size={13} /> Add service check</Button> : undefined}
      />
      {!hostId && <EmptyState icon={<Globe size={24} />} title="No server selected" description="Select a server from the selector above." />}
      {err && <ErrorBanner message={err} />}
      {(statesQ.error || checksQ.error) && <ErrorBanner message={(statesQ.error as any)?.message || (checksQ.error as any)?.message || 'Failed to load services'} onRetry={() => statesQ.refetch()} />}
      {statesQ.isLoading && !statesQ.data && <div className="grid gap-3 md:grid-cols-2"><Skeleton className="h-28" /><Skeleton className="h-28" /></div>}

      {states.length === 0 && !statesQ.isLoading && (
        <EmptyState icon={<Globe size={24} />} title="No service checks configured" description="Add an explicit check for an HTTP/HTTPS endpoint, TCP port, DNS record, systemd unit, Docker health check or TLS certificate expiry. Checks are restricted to administrator-approved destinations and never scan or discover targets automatically." action={isAdmin ? <Button onClick={openCreate}><Plus size={13} /> Add service check</Button> : undefined} />
      )}

      {states.length > 0 && (
        <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
          {states.map((sv) => {
            const c = sv.check
            const days = sv.cert_expiry_ts ? (sv.cert_expiry_ts - now) / 86_400_000 : null
            return (
              <Card key={c.id} className={cn('p-3.5', activeCheckId === c.id && 'border-brand/50')}>
                <div className="flex items-start justify-between gap-2">
                  <div className="min-w-0">
                    <div className="flex items-center gap-2">
                      <StatusDot status={!sv.has_result ? 'pending' : sv.ok ? 'healthy' : 'critical'} />
                      <button className="truncate text-left text-sm font-medium text-fg hover:text-brand-2" onClick={() => setSelected(c.id)}>{c.name}</button>
                    </div>
                    <div className="mono mt-0.5 truncate text-[10px] text-muted">{c.kind} · {c.target}</div>
                  </div>
                  <div className="flex shrink-0 gap-1">
                    {isAdmin && <Button size="icon" variant="ghost" onClick={() => openEdit(c)} aria-label="Edit check"><Edit3 size={12} /></Button>}
                    {isAdmin && <Button size="icon" variant="ghost" onClick={() => remove(c.id)} aria-label="Delete check"><Trash2 size={12} /></Button>}
                  </div>
                </div>
                <div className="mt-3 grid grid-cols-2 gap-2 text-[11px]">
                  <div><div className="text-[10px] uppercase text-muted">Status</div><div className={cn('mt-0.5 font-medium', !sv.has_result ? 'text-muted' : sv.ok ? 'text-healthy' : 'text-critical')}>{!sv.has_result ? 'No result yet' : sv.ok ? 'Up' : 'Down'}</div></div>
                  <div><div className="text-[10px] uppercase text-muted">Uptime (24h)</div><div className="mono mt-0.5 text-fg">{sv.samples_24h ? `${sv.uptime_24h.toFixed(2)}%` : '—'}</div></div>
                  <div><div className="text-[10px] uppercase text-muted">Latency</div><div className="mono mt-0.5 text-fg">{sv.latency_ms ? `${sv.latency_ms.toFixed(0)} ms` : '—'}</div></div>
                  <div><div className="text-[10px] uppercase text-muted">Interval</div><div className="mono mt-0.5 text-fg">{c.interval_sec}s · timeout {c.timeout_ms}ms</div></div>
                </div>
                {sv.error && <div className="mt-2 rounded border border-critical/30 bg-critical/10 px-2 py-1 text-[10px] text-critical">{sv.error}</div>}
                {days !== null && (
                  <div className={cn('mt-2 text-[10px]', days < 3 ? 'text-critical' : days < 14 ? 'text-warn' : 'text-muted')}>
                    TLS certificate expires {days < 0 ? 'already expired' : `in ${days.toFixed(1)} days`} ({formatShortDate(sv.cert_expiry_ts!)})
                  </div>
                )}
                {sv.last_ts ? <div className="mt-2 text-[10px] text-muted">Last check {formatClock(sv.last_ts, true)} · {c.enabled ? 'enabled' : 'disabled'}</div> : null}
              </Card>
            )
          })}
        </div>
      )}

      {activeCheckId && (
        <Card>
          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/70 px-3.5 py-2.5">
            <span className="text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Availability history — {checks.find((c) => c.id === activeCheckId)?.name || activeCheckId}</span>
            <span className="text-[10px] text-muted">{formatShortDate(w.from)} → {formatShortDate(w.to)} · {results.length} samples</span>
          </div>
          <CardContent>
            {chartResults.length === 0 ? <div className="py-6 text-center text-xs text-muted">No check results recorded in this range.</div> : (
              <>
                <TimeSeriesChart
                  x={x}
                  series={[
                    { label: 'Latency (ms)', color: '#60A5FA', values: chartResults.map((r) => (r.ok ? r.latency_ms : null)) },
                    { label: 'Failed checks', color: '#F05252', values: chartResults.map((r) => (r.ok ? null : 1)) },
                  ]}
                  height={190}
                  yLabel="ms"
                  showLegend
                  tooltipValue={(v, label) => label === 'Failed checks' ? 'failed' : `${v.toFixed(0)} ms`}
                />
                <div className="mt-2 flex flex-wrap gap-3 text-[10px] text-muted">
                  <span>Outages are periods where a check failed; they drive service_outage incidents with retry/hysteresis rules.</span>
                  {chartResults.some((r) => !r.ok) && <span className="text-critical">{chartResults.filter((r) => !r.ok).length} failed samples in range</span>}
                </div>
              </>
            )}
          </CardContent>
        </Card>
      )}

      <div className="grid gap-4 xl:grid-cols-2">
        <Card>
          <div className="flex items-center justify-between border-b border-border/70 px-3.5 py-2.5">
            <span className="text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Service dependencies</span>
            {isAdmin && <Button size="sm" variant="ghost" onClick={() => setDepOpen(true)}><Link2 size={13} /> Add dependency</Button>}
          </div>
          <CardContent className="space-y-1.5">
            {(depsQ.data?.dependencies || []).length === 0 && <div className="text-xs text-muted">No dependencies defined. Administrator-defined dependencies across hosts help correlate outages (for example database → application → reverse proxy). Sequence is observed evidence, not proven causation.</div>}
            {(depsQ.data?.dependencies || []).map((d) => (
              <div key={d.id} className="flex items-center justify-between gap-2 rounded border border-border bg-bg-2 px-2.5 py-1.5 text-[11px]">
                <div className="min-w-0">
                  <span className="text-fg">{d.source_service}</span> <span className="text-muted">depends on</span> <span className="text-fg">{d.target_service}</span>
                  {(d.source_host_id || d.target_host_id) && <span className="ml-1 text-[10px] text-muted">({statusByHost[d.source_host_id || '']?.name || d.source_host_id || 'any'} → {statusByHost[d.target_host_id || '']?.name || d.target_host_id || 'any'})</span>}
                </div>
                {isAdmin && <button onClick={() => delDep(d.id)} className="text-muted hover:text-critical" aria-label="Delete dependency"><Trash2 size={12} /></button>}
              </div>
            ))}
          </CardContent>
        </Card>
        <Card>
          <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Check policy & safety</div>
          <CardContent className="space-y-2 text-[11px] leading-relaxed text-muted">
            <div className="flex items-start gap-2"><ShieldCheck size={13} className="mt-0.5 shrink-0 text-healthy" /> Outbound checks are restricted to explicitly configured destinations. Redirects are followed only within the same host and at most twice.</div>
            <div>Checks run from the recorder with per-check interval/timeout/retry settings. Consecutive failures create an incident and recover automatically. TLS certificate expiry is monitored for https/tls_expiry checks.</div>
            <div>Supported kinds: HTTP, HTTPS, TCP, DNS, local systemd units, Docker health checks, TLS certificate expiration. Maintenance windows suppress notifications during planned work.</div>
            <div className="text-[10px]">Recording: checks are executed every {host?.is_self ? 'embedded recorder' : 'recorder'} cycle; results are stored in the time-series database and shown in the Time Machine “Services” track.</div>
          </CardContent>
        </Card>
      </div>

      <Modal
        open={!!modal}
        onClose={() => setModal(null)}
        title={modal?.mode === 'edit' ? 'Edit service check' : 'Add service check'}
        footer={<><Button variant="ghost" onClick={() => setModal(null)}>Cancel</Button><Button onClick={save}>{modal?.mode === 'edit' ? 'Save changes' : 'Create check'}</Button></>}
      >
        {err && <div className="mb-3 rounded border border-critical/40 bg-critical/10 px-3 py-2 text-xs text-critical">{err}</div>}
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label="Name" className="sm:col-span-2"><Input value={form.name || ''} onChange={(e) => setForm({ ...form, name: e.target.value })} placeholder="Web Frontend" /></Field>
          <Field label="Check kind">
            <Select value={form.kind || 'http'} onChange={(e) => setForm({ ...form, kind: e.target.value })}>
              <option value="http">HTTP</option><option value="https">HTTPS</option><option value="tcp">TCP</option><option value="dns">DNS</option>
              <option value="systemd">systemd service</option><option value="docker_health">Docker health</option><option value="tls_expiry">TLS expiry</option>
            </Select>
          </Field>
          <Field label="Target" hint={form.kind === 'http' || form.kind === 'https' ? 'https://example.com/healthz' : form.kind === 'tcp' ? 'host:port' : form.kind === 'systemd' ? 'nginx.service' : form.kind === 'docker_health' ? 'container name or id' : form.kind === 'dns' ? 'example.com' : 'example.com'} className="sm:col-span-2">
            <Input value={form.target || ''} onChange={(e) => setForm({ ...form, target: e.target.value })} />
          </Field>
          <Field label="Interval (seconds)"><Input type="number" min={5} max={86400} value={form.interval_sec || 30} onChange={(e) => setForm({ ...form, interval_sec: Number(e.target.value) })} /></Field>
          <Field label="Timeout (ms)"><Input type="number" min={100} max={120000} value={form.timeout_ms || 5000} onChange={(e) => setForm({ ...form, timeout_ms: Number(e.target.value) })} /></Field>
          {(form.kind === 'http' || form.kind === 'https') && (
            <>
              <Field label="Expected status code"><Input type="number" min={100} max={599} value={form.expected_status || 200} onChange={(e) => setForm({ ...form, expected_status: Number(e.target.value) })} /></Field>
              <Field label="Response-time threshold (ms, 0 = off)"><Input type="number" min={0} value={form.response_threshold_ms || 0} onChange={(e) => setForm({ ...form, response_threshold_ms: Number(e.target.value) })} /></Field>
            </>
          )}
          <Field label="Retries (1–5)"><Input type="number" min={1} max={5} value={form.retries || 1} onChange={(e) => setForm({ ...form, retries: Number(e.target.value) })} /></Field>
          <div className="flex items-center gap-2"><Switch checked={form.enabled !== false} onChange={(v) => setForm({ ...form, enabled: v })} label="Enable check" /><span className="text-xs text-muted">Enabled</span></div>
        </div>
      </Modal>

      <Modal
        open={depOpen}
        onClose={() => setDepOpen(false)}
        title="Add service dependency"
        footer={<><Button variant="ghost" onClick={() => setDepOpen(false)}>Cancel</Button><Button onClick={addDep}>Add dependency</Button></>}
      >
        <div className="grid gap-3">
          <Field label="Service (source)" hint="e.g. web"><Input value={depForm.source_service} onChange={(e) => setDepForm({ ...depForm, source_service: e.target.value })} /></Field>
          <Field label="Depends on service (target)" hint="e.g. postgres"><Input value={depForm.target_service} onChange={(e) => setDepForm({ ...depForm, target_service: e.target.value })} /></Field>
          <div className="grid grid-cols-2 gap-3">
            <Field label="Source host id (optional)"><Input value={depForm.source_host_id} onChange={(e) => setDepForm({ ...depForm, source_host_id: e.target.value })} /></Field>
            <Field label="Target host id (optional)"><Input value={depForm.target_host_id} onChange={(e) => setDepForm({ ...depForm, target_host_id: e.target.value })} /></Field>
          </div>
          <Field label="Description (optional)"><Input value={depForm.description} onChange={(e) => setDepForm({ ...depForm, description: e.target.value })} /></Field>
        </div>
      </Modal>
    </div>
  )
}

import { useAppStore as useStoreHosts } from '@/store/app'
function useHostStatusMap() {
  const hosts = useStoreHosts((s) => s.hosts)
  const m: Record<string, { name: string }> = {}
  for (const h of hosts) m[h.id] = { name: h.display_name || h.hostname }
  return m
}
