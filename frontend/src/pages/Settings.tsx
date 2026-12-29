import { useEffect, useMemo, useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import {
  Archive, Check, Copy, Database, Download, HardDrive, KeyRound, Link2, Lock, Network, Plus, RefreshCw,
  RotateCcw, Save, Server, ShieldCheck, Trash2, Unlock, UserPlus, Users, XCircle,
} from 'lucide-react'
import { apiDelete, apiGet, apiPatch, apiPost, apiPut, qs } from '@/lib/api'
import { useAppStore } from '@/store/app'
import { formatDateTime, formatShortDate, localInputToMs, msToLocalInput } from '@/lib/time'
import { cn, formatBytes } from '@/lib/utils'
import { Button, Card, CardContent, EmptyState, ErrorBanner, Field, Input, Modal, PageHeader, Select, Skeleton, Switch, Tabs, Textarea } from '@/components/ui'
import type { BackfillJob, FleetEnrollment, FleetInvitation, FleetMember, RetentionDays, SettingsResponse, User } from '@/lib/types'

const TABS = [
  { value: 'general', label: 'General' }, { value: 'retention', label: 'Retention & storage' },
  { value: 'fleet', label: 'Fleet' }, { value: 'security', label: 'Security & users' }, { value: 'backups', label: 'Backups' },
]
const ALL_CATS = [
  ['health', 'Host health & metadata'], ['metrics', 'Resource metrics'], ['containers', 'Container status'],
  ['services', 'Service availability'], ['incidents', 'Incident summaries'], ['gaps', 'Recording gaps'],
  ['processes', 'Process snapshots (opt-in)'], ['logs', 'Redacted logs (opt-in)'], ['changes', 'Change metadata (opt-in)'], ['paths', 'Directory/path data (opt-in)'],
]

export function SettingsPage() {
  const navigate = useNavigate()
  const [params, setParams] = useSearchParams()
  const tab = params.get('tab') || 'general'
  const setTab = (v: string) => { const p = new URLSearchParams(params); p.set('tab', v); setParams(p, { replace: true }) }
  const user = useAppStore((s) => s.user)
  const setAuth = useAppStore((s) => s.setAuth)
  const clearAuth = useAppStore((s) => s.clearAuth)
  const isAdmin = user?.role === 'admin'
  const [err, setErr] = useState('')
  const [msg, setMsg] = useState('')
  const flash = (m: string) => { setMsg(m); setTimeout(() => setMsg(''), 3500) }

  const refreshAuth = async () => {
    const me = await apiGet<any>('/api/auth/me')
    if (me.authenticated) {
      setAuth({ authenticated: true, user: me.user, csrfToken: me.csrf_token || useAppStore.getState().csrfToken, needsSetup: !!me.needs_setup, setupComplete: !!me.setup_complete, fleetMode: me.fleet_mode || 'standalone', version: me.version || '', installationName: me.installation_name || 'BlackBox' })
    }
  }

  return (
    <div className="space-y-4">
      <PageHeader icon={<ShieldCheck size={18} />} title="Settings" subtitle="Installation, retention, Fleet, security and backups" />
      <Tabs value={tab} onChange={setTab} items={TABS} />
      {err && <ErrorBanner message={err} />}
      {msg && <div className="rounded border border-healthy/40 bg-healthy/10 px-3 py-2 text-xs text-healthy">{msg}</div>}
      {tab === 'general' && <GeneralTab isAdmin={isAdmin} onErr={setErr} onOk={flash} refreshAuth={refreshAuth} />}
      {tab === 'retention' && <RetentionTab isAdmin={isAdmin} onErr={setErr} onOk={flash} />}
      {tab === 'fleet' && <FleetTab isAdmin={isAdmin} onErr={setErr} onOk={flash} refreshAuth={refreshAuth} />}
      {tab === 'security' && <SecurityTab isAdmin={isAdmin} onErr={setErr} onOk={flash} refreshAuth={refreshAuth} clearAuth={clearAuth} navigate={navigate} />}
      {tab === 'backups' && <BackupsTab isAdmin={isAdmin} onErr={setErr} onOk={flash} />}
    </div>
  )
}

// ---------------- General ----------------
function GeneralTab({ isAdmin, onErr, onOk, refreshAuth }: { isAdmin: boolean; onErr: (s: string) => void; onOk: (s: string) => void; refreshAuth: () => Promise<void> }) {
  const navigate = useNavigate()
  const q = useQuery({ queryKey: ['settings'], queryFn: () => apiGet<SettingsResponse>('/api/v1/settings') })
  const usageQ = useQuery({ queryKey: ['storage-usage'], queryFn: () => apiGet<any>('/api/v1/storage/usage') })
  const [form, setForm] = useState<any>({ installation_name: '', recording_mode: 'local', stale_after_sec: 45, unreachable_after_sec: 90 })
  const [saving, setSaving] = useState(false)
  useEffect(() => {
    if (q.data) setForm({ installation_name: q.data.installation_name, recording_mode: q.data.recording_mode, stale_after_sec: q.data.stale_after_sec, unreachable_after_sec: q.data.unreachable_after_sec })
  }, [q.data])
  const save = async () => {
    onErr(''); setSaving(true)
    try {
      await apiPut('/api/v1/settings', { installation_name: form.installation_name, recording_mode: form.recording_mode, stale_after_sec: Number(form.stale_after_sec), unreachable_after_sec: Number(form.unreachable_after_sec) })
      await refreshAuth(); q.refetch(); onOk('Settings saved')
    } catch (e: any) { onErr(e?.message || 'Failed to save settings') } finally { setSaving(false) }
  }
  if (q.isLoading && !q.data) return <Skeleton className="h-48" />
  return (
    <div className="space-y-4">
      <Card>
        <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Installation</div>
        <CardContent className="grid gap-3 sm:grid-cols-2">
          <Field label="Installation name"><Input disabled={!isAdmin} value={form.installation_name} onChange={(e) => setForm({ ...form, installation_name: e.target.value })} /></Field>
          <Field label="Recording mode" hint="Local = embedded recorder; Remote = recorder-only mode after restart; Both = embedded + remote agents">
            <Select disabled={!isAdmin} value={form.recording_mode} onChange={(e) => setForm({ ...form, recording_mode: e.target.value })}>
              <option value="local">Local</option><option value="remote">Remote only (applies after restart)</option><option value="both">Local and remote</option>
            </Select>
          </Field>
          <Field label="Stale after (seconds)" hint="3 missed 15s heartbeats by default"><Input disabled={!isAdmin} type="number" min={10} max={3600} value={form.stale_after_sec} onChange={(e) => setForm({ ...form, stale_after_sec: Number(e.target.value) })} /></Field>
          <Field label="Unreachable after (seconds)" hint="6 missed heartbeats by default; must exceed stale threshold"><Input disabled={!isAdmin} type="number" min={20} max={7200} value={form.unreachable_after_sec} onChange={(e) => setForm({ ...form, unreachable_after_sec: Number(e.target.value) })} /></Field>
          {isAdmin && <div className="sm:col-span-2"><Button onClick={save} disabled={saving}><Save size={13} /> {saving ? 'Saving…' : 'Save settings'}</Button></div>}
        </CardContent>
      </Card>
      <Card>
        <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Instance details</div>
        <CardContent className="grid gap-2 text-[11px] sm:grid-cols-2">
          <div><span className="text-muted">Version:</span> <span className="mono text-fg">{q.data?.version}</span></div>
          <div><span className="text-muted">Base URL:</span> <span className="mono text-fg">{q.data?.base_url}</span></div>
          <div><span className="text-muted">Data directory:</span> <span className="mono text-fg">{q.data?.data_dir}</span></div>
          <div><span className="text-muted">Fleet mode:</span> <span className="text-fg capitalize">{q.data?.fleet_mode}</span></div>
          <div><span className="text-muted">Docker integration:</span> <span className="text-fg">{q.data?.docker_available ? (q.data.docker_enabled ? 'available & enabled' : 'available, disabled by config') : 'unavailable (no socket)'}</span></div>
          <div><span className="text-muted">Secure cookies:</span> <span className="text-fg">{q.data?.session_secure ? 'enabled' : 'off (enable behind HTTPS)'}</span></div>
          {usageQ.data && <div className="sm:col-span-2 rounded border border-border bg-bg-2 p-3">Database {formatBytes(usageQ.data.total_bytes)} (WAL {formatBytes(usageQ.data.wal_bytes)}) · hosts {usageQ.data.row_counts?.hosts ?? 0} · raw samples {(usageQ.data.row_counts?.host_samples ?? 0).toLocaleString()} · logs {(usageQ.data.row_counts?.log_entries ?? 0).toLocaleString()} · incidents {(usageQ.data.row_counts?.incidents ?? 0).toLocaleString()}</div>}
        </CardContent>
      </Card>
      <Card>
        <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Monitoring & integrations</div>
        <CardContent className="flex flex-wrap gap-2 text-[11px]">
          <Button size="sm" variant="secondary" onClick={() => navigate('/services')}><Link2 size={13} /> Service checks & dependencies</Button>
          <Button size="sm" variant="secondary" onClick={() => navigate('/logs')}><Link2 size={13} /> Log sources</Button>
          <Button size="sm" variant="secondary" onClick={() => navigate('/storage')}><Link2 size={13} /> Authorized directories</Button>
          <Button size="sm" variant="secondary" onClick={() => navigate('/servers')}><Link2 size={13} /> Recorder tokens & servers</Button>
          <div className="w-full text-[10px] leading-relaxed text-muted">Optional integrations (Nginx Proxy Manager, Uptime Kuma, Portainer, Proxmox, Home Assistant, Unraid, TrueNAS, Grafana, Prometheus, Flightdeck) are configured via authorized read-only APIs in future releases; the core product works independently. Docker, logs, journald and change paths are enabled through recorder environment variables.</div>
        </CardContent>
      </Card>
    </div>
  )
}

// ---------------- Retention ----------------
function RetentionTab({ isAdmin, onErr, onOk }: { isAdmin: boolean; onErr: (s: string) => void; onOk: (s: string) => void }) {
  const q = useQuery({ queryKey: ['settings'], queryFn: () => apiGet<SettingsResponse>('/api/v1/settings') })
  const usageQ = useQuery({ queryKey: ['storage-usage'], queryFn: () => apiGet<any>('/api/v1/storage/usage') })
  const [rd, setRd] = useState<RetentionDays | null>(null)
  const [preview, setPreview] = useState<Record<string, number> | null>(null)
  useEffect(() => { if (q.data && !rd) setRd(q.data.retention) }, [q.data, rd])
  const save = async () => {
    if (!rd) return
    onErr('')
    try {
      await apiPut('/api/v1/settings', { retention: rd })
      q.refetch(); usageQ.refetch(); onOk('Retention settings saved')
    } catch (e: any) { onErr(e?.message || 'Failed to save retention') }
  }
  const runPreview = async () => {
    onErr('')
    try { const res = await apiGet<any>('/api/v1/storage/retention-preview'); setPreview(res.would_delete || {}) } catch (e: any) { onErr(e?.message || 'Preview failed') }
  }
  if (!rd) return <Skeleton className="h-48" />
  const fields: [keyof RetentionDays, string, string][] = [
    ['raw_days', 'High-resolution metrics (days)', '5s/raw samples, containers, fs, network'],
    ['one_min_days', 'One-minute aggregates (days)', '60s rollups'],
    ['fifteen_min_days', 'Fifteen-minute aggregates (days)', '900s rollups'],
    ['hourly_days', 'Hourly aggregates (days)', '3600s rollups'],
    ['logs_days', 'Raw logs (days)', 'redacted log entries'],
    ['processes_days', 'Process snapshots (days)', 'top-N snapshots'],
    ['incidents_days', 'Incident summaries (days)', 'preserved longer; evidence retained'],
  ]
  return (
    <div className="space-y-4">
      <Card>
        <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Retention policy</div>
        <CardContent>
          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            {fields.map(([key, label, hint]) => (
              <Field key={key} label={label} hint={hint}>
                <Input disabled={!isAdmin} type="number" min={1} max={3650} value={rd[key] as number} onChange={(e) => setRd({ ...rd, [key]: Number(e.target.value) })} />
              </Field>
            ))}
            <Field label="Storage ceiling (GB)" hint="0 = unlimited. Emergency low-disk behavior preserves incidents and trims raw/log/process data first.">
              <Input disabled={!isAdmin} type="number" min={0} step="0.5" value={rd.storage_ceiling_gb} onChange={(e) => setRd({ ...rd, storage_ceiling_gb: Number(e.target.value) })} />
            </Field>
          </div>
          <div className="mt-3 flex flex-wrap gap-2">
            {isAdmin && <Button onClick={save}><Save size={13} /> Save retention</Button>}
            <Button variant="secondary" onClick={runPreview}><Database size={13} /> Preview deletion</Button>
          </div>
          <p className="mt-2 text-[10px] leading-relaxed text-muted">Background retention runs automatically and deletes expired data in bounded chunks. BlackBox must never fill the disk it monitors: when the storage ceiling is exceeded, emergency trimming reduces low-priority data while preserving incident summaries and configuration.</p>
        </CardContent>
      </Card>
      {preview && (
        <Card>
          <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Retention preview (what would be deleted now)</div>
          <CardContent className="grid gap-2 text-[11px] sm:grid-cols-2 lg:grid-cols-4">
            {Object.keys(preview).length === 0 && <div className="text-muted">Nothing would be deleted with the current policy.</div>}
            {Object.entries(preview).map(([k, v]) => <div key={k} className="flex justify-between rounded border border-border bg-bg-2 px-2.5 py-1.5"><span className="text-muted">{k}</span><span className="mono text-fg">{(v as number).toLocaleString()}</span></div>)}
          </CardContent>
        </Card>
      )}
      {usageQ.data && (
        <Card>
          <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Current storage usage</div>
          <CardContent className="grid gap-2 text-[11px] sm:grid-cols-3">
            <div className="rounded border border-border bg-bg-2 p-2.5"><div className="text-[10px] uppercase text-muted">Total</div><div className="mono mt-0.5 text-base text-fg">{formatBytes(usageQ.data.total_bytes)}</div></div>
            <div className="rounded border border-border bg-bg-2 p-2.5"><div className="text-[10px] uppercase text-muted">WAL</div><div className="mono mt-0.5 text-base text-fg">{formatBytes(usageQ.data.wal_bytes)}</div></div>
            <div className="rounded border border-border bg-bg-2 p-2.5"><div className="text-[10px] uppercase text-muted">Ceiling</div><div className="mono mt-0.5 text-base text-fg">{usageQ.data.ceiling_bytes ? formatBytes(usageQ.data.ceiling_bytes) : 'unlimited'}</div></div>
            <div className="sm:col-span-3 text-[10px] text-muted">Row counts: {Object.entries(usageQ.data.row_counts || {}).map(([k, v]) => `${k}=${v}`).join(' · ')}</div>
          </CardContent>
        </Card>
      )}
    </div>
  )
}

// ---------------- Fleet ----------------
function FleetTab({ isAdmin, onErr, onOk, refreshAuth }: { isAdmin: boolean; onErr: (s: string) => void; onOk: (s: string) => void; refreshAuth: () => Promise<void> }) {
  const fleetMode = useAppStore((s) => s.fleetMode)
  const settingsQ = useQuery({ queryKey: ['fleet-settings'], queryFn: () => apiGet<any>('/api/v1/fleet/settings') })
  const membersQ = useQuery({ queryKey: ['fleet-members'], queryFn: () => apiGet<{ members: FleetMember[] }>('/api/v1/fleet/members') })
  const invQ = useQuery({ queryKey: ['fleet-invitations'], queryFn: () => apiGet<{ invitations: FleetInvitation[] }>('/api/v1/fleet/invitations'), enabled: isAdmin && fleetMode === 'master' })
  const enrQ = useQuery({ queryKey: ['fleet-enrollments'], queryFn: () => apiGet<{ enrollments: FleetEnrollment[] }>('/api/v1/fleet/enrollments'), enabled: isAdmin && fleetMode === 'master', refetchInterval: 5000 })
  const jobsQ = useQuery({ queryKey: ['fleet-jobs'], queryFn: () => apiGet<{ jobs: BackfillJob[] }>('/api/v1/fleet/backfill-jobs'), enabled: isAdmin && fleetMode === 'member' })
  const outboxQ = useQuery({ queryKey: ['fleet-outbox'], queryFn: () => apiGet<any>('/api/v1/fleet/outbox'), enabled: fleetMode === 'member' })

  const [connectForm, setConnectForm] = useState({ master_url: '', invitation_code: '', name: '', group: '' })
  const [pending, setPending] = useState<{ enrollment_id: string; verification_phrase: string } | null>(null)
  const [invNote, setInvNote] = useState('')
  const [newInv, setNewInv] = useState<{ code: string; expires_at: number; verification_phrase: string; master_url: string } | null>(null)
  const [approve, setApprove] = useState<Record<string, { name: string; group: string; cats: string[] }>>({})
  const [credential, setCredential] = useState<{ member: string; token: string } | null>(null)
  const [memberEdit, setMemberEdit] = useState<Record<string, { paused?: boolean; cats?: string[] }>>({})
  const [backfill, setBackfill] = useState<{ member_id: string; hours: number; cats: string[] }>({ member_id: '', hours: 1, cats: ['health', 'metrics', 'containers', 'services', 'incidents', 'gaps'] })
  const [copied, setCopied] = useState('')

  const pendingStatusQ = useQuery({
    queryKey: ['connect-status', pending?.enrollment_id],
    queryFn: () => apiGet<any>('/api/v1/fleet/connect/status'),
    enabled: !!pending && isAdmin,
    refetchInterval: pending ? 2500 : false,
  })
  useEffect(() => {
    if (pendingStatusQ.data?.status === 'approved') {
      setPending(null)
      refreshAuth().then(() => { settingsQ.refetch(); onOk('Connected to master as a Fleet member — sync starting') })
    } else if (pendingStatusQ.data?.status === 'rejected' || pendingStatusQ.data?.status === 'cancelled') {
      onErr(`Enrollment was ${pendingStatusQ.data.status}`)
      setPending(null)
    }
  }, [pendingStatusQ.data, pending, refreshAuth, settingsQ, onErr, onOk])

  const setMode = async (mode: string) => {
    onErr('')
    try {
      await apiPut('/api/v1/fleet/settings', { fleet_mode: mode })
      await refreshAuth(); settingsQ.refetch()
      if (mode === 'standalone') onOk('Fleet master mode disabled; local recording and history preserved')
      else onOk(`Fleet mode: ${mode}`)
    } catch (e: any) { onErr(e?.message || 'Failed to change fleet mode') }
  }
  const connect = async () => {
    onErr('')
    try {
      const res = await apiPost<any>('/api/v1/fleet/connect', connectForm)
      setPending({ enrollment_id: res.enrollment_id, verification_phrase: res.verification_phrase })
      settingsQ.refetch()
    } catch (e: any) { onErr(e?.message || 'Could not start enrollment') }
  }
  const disconnect = async () => {
    if (!confirm('Disconnect this installation from its master? Local history and settings are preserved on both sides.')) return
    onErr('')
    try { await apiPost('/api/v1/fleet/disconnect'); await refreshAuth(); settingsQ.refetch(); setPending(null); onOk('Disconnected. Local history is preserved.') } catch (e: any) { onErr(e?.message || 'Disconnect failed') }
  }
  const createInv = async () => {
    onErr('')
    try {
      const res = await apiPost<any>('/api/v1/fleet/invitations', { note: invNote })
      const inv = res.invitation
      setNewInv({ code: inv.code, expires_at: inv.expires_at, verification_phrase: inv.verification_phrase, master_url: res.master_url })
      setInvNote(''); invQ.refetch()
    } catch (e: any) { onErr(e?.message || 'Failed to create invitation') }
  }
  const approveEnr = async (e: FleetEnrollment) => {
    onErr('')
    const f = approve[e.id] || { name: e.name, group: e.proposed_group || '', cats: ['health', 'metrics', 'containers', 'services', 'incidents', 'gaps'] }
    try {
      await apiPost(`/api/v1/fleet/enrollments/${e.id}/approve`, { name: f.name, group: f.group, shared_categories: f.cats })
      enrQ.refetch(); membersQ.refetch(); onOk(`Approved ${f.name || e.hostname}`)
    } catch (err: any) { onErr(err?.message || 'Approval failed') }
  }
  const rejectEnr = async (id: string) => {
    try { await apiPost(`/api/v1/fleet/enrollments/${id}/reject`, { note: 'Rejected by administrator' }); enrQ.refetch() } catch (e: any) { onErr(e?.message || 'Reject failed') }
  }
  const memberAction = async (m: FleetMember, action: 'pause' | 'resume' | 'rotate' | 'revoke') => {
    onErr('')
    try {
      if (action === 'pause' || action === 'resume') {
        await apiPatch(`/api/v1/fleet/members/${m.id}`, { paused: action === 'pause' })
        membersQ.refetch()
      } else if (action === 'rotate') {
        if (!confirm('Rotate this member credential? The member must be reconfigured with the new token; the old credential stops working immediately.')) return
        const res = await apiPost<any>(`/api/v1/fleet/members/${m.id}/rotate`)
        setCredential({ member: m.name || m.host_id, token: res.credential })
      } else if (action === 'revoke') {
        if (!confirm('Revoke this member? Its credential stops working immediately; retained history on the master stays intact.')) return
        await apiPost(`/api/v1/fleet/members/${m.id}/revoke`)
        membersQ.refetch(); onOk('Member revoked; retained history preserved')
      }
    } catch (e: any) { onErr(e?.message || 'Member action failed') }
  }
  const saveMember = async (m: FleetMember) => {
    const f = memberEdit[m.id] || {}
    try {
      await apiPatch(`/api/v1/fleet/members/${m.id}`, { paused: f.paused ?? m.paused, shared_categories: f.cats ?? m.shared_categories })
      membersQ.refetch(); onOk('Member policy updated')
    } catch (e: any) { onErr(e?.message || 'Failed to update member') }
  }
  const createBackfill = async () => {
    onErr('')
    const to = Date.now()
    const from = to - Math.min(7 * 24, backfill.hours) * 3600_000
    try {
      await apiPost('/api/v1/fleet/backfill-jobs', { from_ts: from, to_ts: to, categories: backfill.cats })
      jobsQ.refetch(); onOk("Backfill job created for this member's local history")
    } catch (e: any) { onErr(e?.message || 'Backfill creation failed') }
  }
  const copy = async (text: string, key: string) => { try { await navigator.clipboard.writeText(text); setCopied(key); setTimeout(() => setCopied(''), 1500) } catch { /* ignore */ } }

  const members = membersQ.data?.members || []
  const mode = fleetMode
  return (
    <div className="space-y-4">
      <Card>
        <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Fleet role</div>
        <CardContent className="space-y-3">
          <div className="text-xs text-muted">
            Current role: <span className="font-medium capitalize text-fg">{mode}</span>. Standalone is the default and works without any network connection. Enabling master mode never wipes local history or requires reinstalling. A member keeps its own database, users, alert rules and Time Machine.
          </div>
          {isAdmin ? (
            <div className="flex flex-wrap gap-2">
              {mode === 'master' ? (
                <Button variant="danger" onClick={() => setMode('standalone')}><Unlock size={13} /> Disable master mode</Button>
              ) : (
                <Button variant="secondary" onClick={() => setMode('master')} disabled={!!settingsQ.data?.master_url && mode === 'member'}><Network size={13} /> Enable master mode</Button>
              )}
              {mode === 'member' && <Button variant="danger" onClick={disconnect}><XCircle size={13} /> Disconnect from master</Button>}
            </div>
          ) : <div className="text-[11px] text-muted">Only administrators can change Fleet roles.</div>}
          {settingsQ.data && (
            <div className="grid gap-1 text-[10px] text-muted sm:grid-cols-2">
              <span>Installation ID: <span className="mono text-fg">{settingsQ.data.installation_id}</span></span>
              <span>Local host ID: <span className="mono text-fg">{settingsQ.data.local_host_id}</span></span>
              <span>Master URL (if member): <span className="mono text-fg">{settingsQ.data.master_url || '—'}</span></span>
              <span>Advertised master URL: <span className="mono text-fg">{settingsQ.data.configured_master_url}</span></span>
            </div>
          )}
        </CardContent>
      </Card>

      {isAdmin && mode !== 'master' && (
        <Card>
          <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Connect to a master (member)</div>
          <CardContent className="space-y-3">
            <div className="text-[11px] leading-relaxed text-muted">
              Enter the master HTTPS address and the single-use invitation code, then confirm the matching verification phrase on both screens. Members initiate outbound HTTPS only — no inbound ports are required. Telemetry is never sent before approval. Default shared categories: health, metrics, containers, services, incident summaries and recording gaps; raw logs, process data, paths and change details remain local by default.
            </div>
            {pending ? (
              <div className="rounded border border-warn/40 bg-warn/10 p-3 text-xs">
                <div className="font-medium text-warn">Waiting for approval on the master</div>
                <div className="mt-2 text-[11px] text-muted">Enrollment ID <span className="mono text-fg">{pending.enrollment_id}</span></div>
                <div className="mt-2">Verification phrase to compare on both screens:</div>
                <div className="mono mt-1 inline-block rounded border border-border bg-bg px-3 py-1.5 text-base font-semibold tracking-wider text-brand-2">{pending.verification_phrase}</div>
                <div className="mt-2 text-[11px] text-muted">{pendingStatusQ.data?.poll_error ? `Poll issue: ${pendingStatusQ.data.poll_error}` : 'Polling for approval…'}</div>
                <Button size="sm" variant="ghost" className="mt-2" onClick={() => setPending(null)}>Cancel waiting</Button>
              </div>
            ) : (
              <>
                <div className="grid gap-3 sm:grid-cols-2">
                  <Field label="Master URL" hint="https:// or loopback http:// for development"><Input value={connectForm.master_url} onChange={(e) => setConnectForm({ ...connectForm, master_url: e.target.value })} placeholder="https://blackbox.example.com" /></Field>
                  <Field label="Invitation code"><Input value={connectForm.invitation_code} onChange={(e) => setConnectForm({ ...connectForm, invitation_code: e.target.value })} placeholder="bbinv_…" /></Field>
                  <Field label="Proposed server name (optional)"><Input value={connectForm.name} onChange={(e) => setConnectForm({ ...connectForm, name: e.target.value })} /></Field>
                  <Field label="Proposed group (optional)"><Input value={connectForm.group} onChange={(e) => setConnectForm({ ...connectForm, group: e.target.value })} /></Field>
                </div>
                <div className="rounded border border-border bg-bg-2 p-3 text-[11px] text-muted">
                  <b className="text-fg">Shared by default:</b> host health, resource metrics, container/service status, redacted incident summaries, availability and recording gaps.
                  <br /><b className="text-fg">Kept local by default:</b> raw logs, detailed process data, file paths and configuration contents. The master cannot broaden these permissions.
                </div>
                <Button onClick={connect} disabled={!connectForm.master_url || !connectForm.invitation_code}><Link2 size={13} /> Request enrollment</Button>
              </>
            )}
            {mode === 'member' && outboxQ.data && (
              <div className="rounded border border-border bg-bg-2 p-3 text-[11px] text-muted">
                Sync outbox: {outboxQ.data.pending} pending batches · {formatBytes(outboxQ.data.total_bytes || 0)} buffered · last seq {outboxQ.data.last_seq} · local recording continues during master outages.
              </div>
            )}
          </CardContent>
        </Card>
      )}

      {isAdmin && mode === 'master' && (
        <>
          <Card>
            <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Master invitations & pairing</div>
            <CardContent className="space-y-3">
              <div className="text-[11px] leading-relaxed text-muted">
                Create a single-use invitation (valid 10 minutes). On the other BlackBox installation open Settings → Fleet → Connect to master, enter the master address and invitation, then compare the verification phrase shown on both screens and approve. Secrets are never placed in URLs or request logs. Master URL: <span className="mono text-fg">{newInv?.master_url || settingsQ.data?.configured_master_url}</span>
              </div>
              <div className="flex flex-wrap items-end gap-2">
                <Field label="Invitation note (optional)" className="min-w-[220px] flex-1"><Input value={invNote} onChange={(e) => setInvNote(e.target.value)} placeholder="e.g. Living room NAS" maxLength={200} /></Field>
                <Button onClick={createInv}><Plus size={13} /> Generate invitation</Button>
              </div>
              {newInv && (
                <div className="rounded border border-brand/40 bg-brand/10 p-3 text-xs">
                  <div className="font-medium text-brand-2">Invitation created — shown once, expires {formatDateTime(newInv.expires_at)}</div>
                  <div className="mt-2 flex flex-wrap items-center gap-2">
                    <span className="mono break-all rounded border border-border bg-bg px-2 py-1.5 text-[12px] text-fg">{newInv.code}</span>
                    <Button size="sm" variant="secondary" onClick={() => copy(newInv.code, 'inv')}><Copy size={12} /> {copied === 'inv' ? 'Copied' : 'Copy code'}</Button>
                  </div>
                  <div className="mt-2 text-[11px] text-muted">Verification phrase (also shown on the member): <span className="mono text-fg">{newInv.verification_phrase}</span></div>
                  <div className="mt-1 text-[10px] text-muted">QR option: encode the same invitation manually on the member — do not paste secrets into analytics, URLs or shell history.</div>
                </div>
              )}
              {invQ.data?.invitations && invQ.data.invitations.length > 0 && (
                <div className="space-y-1.5">
                  <div className="text-[10px] font-semibold uppercase tracking-wider text-muted">Recent invitations</div>
                  {invQ.data.invitations.slice(0, 8).map((inv) => (
                    <div key={inv.id} className="flex flex-wrap items-center justify-between gap-2 rounded border border-border bg-bg-2 px-2.5 py-1.5 text-[11px]">
                      <span className="text-muted">created {formatShortDate(inv.created_at)} · expires {formatShortDate(inv.expires_at)} · {inv.used_at ? 'used' : inv.expires_at < Date.now() ? 'expired' : 'unused'}{inv.note ? ` · ${inv.note}` : ''}</span>
                      <span className="mono text-[10px] text-muted">id {inv.id}</span>
                    </div>
                  ))}
                </div>
              )}
              {(enrQ.data?.enrollments || []).filter((e) => e.status === 'pending').length > 0 && (
                <div className="space-y-2">
                  <div className="text-[10px] font-semibold uppercase tracking-wider text-warn">Pending approval</div>
                  {(enrQ.data?.enrollments || []).filter((e) => e.status === 'pending').map((e) => {
                    const f = approve[e.id] || { name: e.name, group: e.proposed_group || '', cats: ['health', 'metrics', 'containers', 'services', 'incidents', 'gaps'] }
                    return (
                      <div key={e.id} className="rounded border border-warn/40 bg-warn/5 p-3 text-[11px]">
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <div>
                            <div className="text-xs font-medium text-fg">{e.hostname || e.name}</div>
                            <div className="text-[10px] text-muted">installation <span className="mono">{e.installation_id}</span> · fingerprint <span className="mono">{e.fingerprint}</span></div>
                          </div>
                          <div className="rounded border border-border bg-bg px-2.5 py-1.5 text-center">
                            <div className="text-[9px] uppercase text-muted">Verification phrase</div>
                            <div className="mono text-sm font-semibold tracking-wider text-brand-2">{e.verification_phrase}</div>
                          </div>
                        </div>
                        <div className="mt-2 grid gap-2 sm:grid-cols-2">
                          <Field label="Assign display name"><Input value={f.name} onChange={(ev) => setApprove({ ...approve, [e.id]: { ...f, name: ev.target.value } })} /></Field>
                          <Field label="Assign group"><Input value={f.group} onChange={(ev) => setApprove({ ...approve, [e.id]: { ...f, group: ev.target.value } })} /></Field>
                        </div>
                        <div className="mt-2 flex flex-wrap gap-x-3 gap-y-1">
                          {ALL_CATS.map(([k, l]) => (
                            <label key={k} className="flex items-center gap-1 text-[10px] text-muted"><input type="checkbox" className="accent-[rgb(var(--c-brand))]" checked={f.cats.includes(k)} onChange={(ev) => setApprove({ ...approve, [e.id]: { ...f, cats: ev.target.checked ? [...f.cats, k] : f.cats.filter((c) => c !== k) } })} /> {l}</label>
                          ))}
                        </div>
                        <div className="mt-2 flex gap-2"><Button size="sm" onClick={() => approveEnr(e)}><Check size={12} /> Approve</Button><Button size="sm" variant="ghost" onClick={() => rejectEnr(e.id)}>Reject</Button></div>
                      </div>
                    )
                  })}
                </div>
              )}
            </CardContent>
          </Card>

          <Card>
            <div className="flex items-center justify-between border-b border-border/70 px-3.5 py-2.5">
              <span className="text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Members ({members.length})</span>
              <Button size="sm" variant="ghost" onClick={() => membersQ.refetch()}><RefreshCw size={12} /> Refresh</Button>
            </div>
            <CardContent className="space-y-2">
              {members.length === 0 && <div className="py-4 text-center text-xs text-muted">No members enrolled yet. Generate an invitation above and connect another BlackBox instance or recorder-only agent.</div>}
              {members.map((m) => {
                const f = memberEdit[m.id] || { cats: m.shared_categories }
                return (
                  <div key={m.id} className="rounded border border-border bg-bg-2 p-3 text-[11px]">
                    <div className="flex flex-wrap items-start justify-between gap-2">
                      <div>
                        <div className="flex flex-wrap items-center gap-2 text-xs font-medium text-fg">{m.name || m.host_name} <span className={cn('rounded border px-1.5 py-0.5 text-[9px] uppercase', m.status === 'active' ? 'border-healthy/40 text-healthy' : 'border-critical/40 text-critical')}>{m.status}</span>{m.paused && <span className="rounded bg-warn/15 px-1.5 py-0.5 text-[9px] text-warn">paused</span>}{m.member_kind === 'recorder-only' && <span className="rounded border border-border px-1.5 py-0.5 text-[9px] text-muted">recorder-only</span>}</div>
                        <div className="mt-1 text-[10px] text-muted">host <span className="mono">{m.host_id}</span> · {m.group_name || 'no group'} · credential {m.credential_prefix}… · approval {m.approved_at ? formatShortDate(m.approved_at) : '—'}</div>
                        <div className="mt-0.5 text-[10px] text-muted">first sync {m.first_sync_at ? formatShortDate(m.first_sync_at) : 'never'} · last batch {m.last_batch_at ? formatShortDate(m.last_batch_at) : 'never'} · clock offset {m.clock_offset_ms || 0}ms (one-way estimate)</div>
                      </div>
                      <div className="flex flex-wrap gap-1">
                        <Button size="sm" variant="secondary" onClick={() => memberAction(m, m.paused ? 'resume' : 'pause')}>{m.paused ? 'Resume sharing' : 'Pause sharing'}</Button>
                        <Button size="sm" variant="outline" onClick={() => memberAction(m, 'rotate')} disabled={m.status !== 'active'}>Rotate credential</Button>
                        <Button size="sm" variant="danger" onClick={() => memberAction(m, 'revoke')} disabled={m.status !== 'active'}>Revoke</Button>
                      </div>
                    </div>
                    <div className="mt-2 flex flex-wrap gap-x-3 gap-y-1">
                      {ALL_CATS.map(([k, l]) => (
                        <label key={k} className="flex items-center gap-1 text-[10px] text-muted"><input type="checkbox" className="accent-[rgb(var(--c-brand))]" checked={(f.cats || []).includes(k)} onChange={(ev) => setMemberEdit({ ...memberEdit, [m.id]: { cats: ev.target.checked ? [...(f.cats || []), k] : (f.cats || []).filter((c) => c !== k) } })} /> {l}</label>
                      ))}
                      <Button size="sm" variant="ghost" onClick={() => saveMember(m)}>Save sharing policy</Button>
                    </div>
                    {m.status !== 'active' && <div className="mt-1 text-[10px] text-muted">Removing or revoking a connection never deletes local history. Master history purge is a separate explicit action.</div>}
                  </div>
                )
              })}
            </CardContent>
          </Card>

        </>
      )}

      {isAdmin && fleetMode === 'member' && (
        <Card>
          <div className="flex items-center justify-between border-b border-border/70 px-3.5 py-2.5">
            <span className="text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Backfill this member&apos;s history</span>
            <Button size="sm" variant="ghost" onClick={() => jobsQ.refetch()}><RefreshCw size={12} /> Refresh</Button>
          </div>
          <CardContent className="space-y-2">
            <div className="text-[11px] leading-relaxed text-muted">
              Upload locally recorded history from this installation to the master through the durable outbox (lower priority than live health). Limited to local retention and 7 days. Paused intervals are skipped; previously excluded categories are never uploaded automatically.
            </div>
            <div className="flex flex-wrap items-end gap-2">
              <Field label="Lookback"><Select value={String(backfill.hours)} onChange={(e) => setBackfill({ ...backfill, hours: Number(e.target.value) })}><option value="1">Previous hour</option><option value="24">Previous 24 hours</option><option value="168">Previous 7 days</option></Select></Field>
              <Button onClick={createBackfill}>Create backfill job</Button>
            </div>
            <div className="flex flex-wrap gap-x-3 gap-y-1">{ALL_CATS.map(([k, l]) => <label key={k} className="flex items-center gap-1 text-[10px] text-muted"><input type="checkbox" className="accent-[rgb(var(--c-brand))]" checked={backfill.cats.includes(k)} onChange={(e) => setBackfill({ ...backfill, cats: e.target.checked ? [...backfill.cats, k] : backfill.cats.filter((c) => c !== k) })} /> {l}</label>)}</div>
            {(jobsQ.data?.jobs || []).length === 0 && <div className="text-[11px] text-muted">No backfill jobs yet.</div>}
            {(jobsQ.data?.jobs || []).map((j) => (
              <div key={j.id} className="flex flex-wrap items-center justify-between gap-2 rounded border border-border bg-bg-2 px-2.5 py-2 text-[11px]">
                <span>{formatShortDate(j.from_ts)} → {formatShortDate(j.to_ts)} · {j.status} · {j.sent_batches}/{j.total_batches} batches · est {formatBytes(j.estimated_bytes)} / sent {formatBytes(j.transferred_bytes)} {j.error ? `· ${j.error}` : ''}</span>
                {['pending', 'running'].includes(j.status) && <Button size="sm" variant="ghost" onClick={async () => { await apiPost(`/api/v1/fleet/backfill-jobs/${j.id}/cancel`); jobsQ.refetch() }}>Cancel</Button>}
              </div>
            ))}
            {outboxQ.data && (
              <div className="rounded border border-border bg-bg-2 p-2.5 text-[10px] text-muted">Sync outbox: {outboxQ.data.pending} pending batches · {formatBytes(outboxQ.data.total_bytes || 0)} buffered · last seq {outboxQ.data.last_seq}. New live health has priority over backfill.</div>
            )}
          </CardContent>
        </Card>
      )}

      {credential && (
        <div className="rounded border border-healthy/40 bg-healthy/10 p-3 text-xs">
          <div className="font-medium text-healthy">New credential for {credential.member} — shown once</div>
          <div className="mono mt-2 break-all rounded border border-border bg-bg px-2 py-1.5 text-[11px] text-fg">{credential.token}</div>
          <div className="mt-2 flex gap-2"><Button size="sm" variant="secondary" onClick={() => copy(credential.token, 'cred')}><Copy size={12} /> {copied === 'cred' ? 'Copied' : 'Copy'}</Button><Button size="sm" variant="ghost" onClick={() => setCredential(null)}>Dismiss</Button></div>
        </div>
      )}

      {members.length > 0 && !isAdmin && (
        <Card>
          <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Members</div>
          <CardContent className="space-y-1.5">
            {members.map((m) => <div key={m.id} className="flex items-center justify-between rounded border border-border bg-bg-2 px-2.5 py-1.5 text-[11px]"><span className="text-fg">{m.name || m.host_name}</span><span className="text-muted">{m.status} · {m.connectivity || 'pending'}</span></div>)}
          </CardContent>
        </Card>
      )}
    </div>
  )
}

// ---------------- Security ----------------
function SecurityTab({ isAdmin, onErr, onOk, refreshAuth, clearAuth, navigate }: { isAdmin: boolean; onErr: (s: string) => void; onOk: (s: string) => void; refreshAuth: () => Promise<void>; clearAuth: () => void; navigate: (to: string) => void }) {
  const user = useAppStore((s) => s.user)
  const usersQ = useQuery({ queryKey: ['users'], queryFn: () => apiGet<{ users: User[] }>('/api/v1/users'), enabled: isAdmin })
  const auditQ = useQuery({ queryKey: ['audit'], queryFn: () => apiGet<{ entries: any[] }>('/api/v1/audit?limit=100'), enabled: isAdmin })
  const hosts = useAppStore((s) => s.hosts)
  const [uModal, setUModal] = useState<{ mode: 'create' | 'edit'; user?: User } | null>(null)
  const [uForm, setUForm] = useState({ username: '', display_name: '', password: '', role: 'viewer', hosts: '', groups: '', disabled: false })
  const [totpSetup, setTotpSetup] = useState<{ secret: string; otpauth_url: string } | null>(null)
  const [totpCode, setTotpCode] = useState('')
  const [recoveryCodes, setRecoveryCodes] = useState<string[] | null>(null)
  const [totpDisablePw, setTotpDisablePw] = useState('')
  const [pwForm, setPwForm] = useState({ current_password: '', new_password: '' })
  const [showTotp, setShowTotp] = useState(false)

  const openCreateUser = () => { setUForm({ username: '', display_name: '', password: '', role: 'viewer', hosts: '', groups: '', disabled: false }); onErr(''); setUModal({ mode: 'create' }) }
  const openEditUser = (u: User) => { setUForm({ username: u.username, display_name: u.display_name, password: '', role: u.role, hosts: (u.hosts || []).join(', '), groups: (u.groups || []).join(', '), disabled: !!u.disabled }); onErr(''); setUModal({ mode: 'edit', user: u }) }
  const saveUser = async () => {
    onErr('')
    try {
      const hostsArr = uForm.hosts.split(',').map((s) => s.trim()).filter(Boolean)
      const groupsArr = uForm.groups.split(',').map((s) => s.trim()).filter(Boolean)
      if (uModal?.mode === 'edit' && uModal.user) {
        await apiPatch(`/api/v1/users/${uModal.user.id}`, { display_name: uForm.display_name, role: uForm.role, disabled: uForm.disabled, hosts: hostsArr, groups: groupsArr })
      } else {
        await apiPost('/api/v1/users', { username: uForm.username, display_name: uForm.display_name, password: uForm.password, role: uForm.role, hosts: hostsArr, groups: groupsArr })
      }
      setUModal(null); usersQ.refetch(); onOk('User saved')
    } catch (e: any) { onErr(e?.message || 'Failed to save user') }
  }
  const delUser = async (u: User) => {
    if (!confirm(`Delete user ${u.username}?`)) return
    try { await apiDelete(`/api/v1/users/${u.id}`); usersQ.refetch() } catch (e: any) { onErr(e?.message || 'Failed to delete user') }
  }
  const totpSetupStart = async () => {
    onErr('')
    try { const res = await apiPost<any>('/api/auth/totp/setup'); setTotpSetup(res); setRecoveryCodes(null); onOk('Scan the secret/key in your authenticator app, then enter the 6-digit code') } catch (e: any) { onErr(e?.message || 'TOTP setup failed') }
  }
  const totpEnable = async () => {
    onErr('')
    try { const res = await apiPost<any>('/api/auth/totp/enable', { code: totpCode }); setRecoveryCodes(res.recovery_codes || []); setTotpSetup(null); setTotpCode(''); await refreshAuth(); onOk('Two-factor authentication enabled') } catch (e: any) { onErr(e?.message || 'Invalid code') }
  }
  const totpDisable = async () => {
    onErr('')
    try { await apiPost('/api/auth/totp/disable', { password: totpDisablePw }); setTotpDisablePw(''); await refreshAuth(); onOk('Two-factor authentication disabled') } catch (e: any) { onErr(e?.message || 'Failed to disable TOTP') }
  }
  const changePassword = async () => {
    onErr('')
    try {
      await apiPost('/api/auth/password', pwForm)
      onOk('Password changed; all sessions were signed out. Please sign in again.')
      setTimeout(() => { clearAuth(); navigate('/login') }, 600)
    } catch (e: any) { onErr(e?.message || 'Password change failed') }
  }

  return (
    <div className="space-y-4">
      <Card>
        <div className="flex items-center justify-between border-b border-border/70 px-3.5 py-2.5">
          <span className="text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Your account — {user?.username} ({user?.role})</span>
        </div>
        <CardContent className="grid gap-4 lg:grid-cols-2">
          <div className="space-y-2">
            <div className="text-xs font-medium text-fg">Two-factor authentication (TOTP)</div>
            <div className="text-[11px] text-muted">Status: {user?.totp_enabled ? <span className="text-healthy">enabled</span> : 'disabled'}. TOTP secrets are encrypted with the local secret key; recovery codes are hashed and single-use.</div>
            {recoveryCodes && (
              <div className="rounded border border-warn/40 bg-warn/10 p-3 text-[11px]">
                <div className="font-medium text-warn">Recovery codes — store these securely now (shown once)</div>
                <div className="mono mt-2 grid grid-cols-2 gap-1 text-fg">{recoveryCodes.map((c) => <span key={c}>{c}</span>)}</div>
              </div>
            )}
            {totpSetup && !recoveryCodes && (
              <div className="rounded border border-border bg-bg-2 p-3 text-[11px] space-y-2">
                <div>Secret: <span className="mono break-all text-brand-2">{totpSetup.secret}</span></div>
                <div className="break-all text-[10px] text-muted">{totpSetup.otpauth_url}</div>
                <div className="flex flex-wrap items-end gap-2">
                  <Field label="6-digit code"><Input value={totpCode} onChange={(e) => setTotpCode(e.target.value)} maxLength={6} inputMode="numeric" /></Field>
                  <Button size="sm" onClick={totpEnable} disabled={totpCode.length !== 6}>Verify & enable</Button>
                </div>
              </div>
            )}
            {!user?.totp_enabled && !totpSetup && <Button size="sm" variant="secondary" onClick={totpSetupStart}><KeyRound size={13} /> Set up TOTP</Button>}
            {user?.totp_enabled && (
              <div className="flex flex-wrap items-end gap-2">
                <Field label="Password to disable TOTP"><Input type="password" value={totpDisablePw} onChange={(e) => setTotpDisablePw(e.target.value)} /></Field>
                <Button size="sm" variant="danger" onClick={totpDisable} disabled={!totpDisablePw}>Disable TOTP</Button>
              </div>
            )}
          </div>
          <div className="space-y-2">
            <div className="text-xs font-medium text-fg">Change password</div>
            <div className="text-[11px] text-muted">At least 10 characters. Changing your password signs out all sessions.</div>
            <Field label="Current password"><Input type="password" value={pwForm.current_password} onChange={(e) => setPwForm({ ...pwForm, current_password: e.target.value })} autoComplete="current-password" /></Field>
            <Field label="New password"><Input type="password" value={pwForm.new_password} onChange={(e) => setPwForm({ ...pwForm, new_password: e.target.value })} autoComplete="new-password" /></Field>
            <Button size="sm" variant="secondary" onClick={changePassword} disabled={!pwForm.current_password || pwForm.new_password.length < 10}>Change password</Button>
          </div>
        </CardContent>
      </Card>

      {isAdmin && (
        <Card>
          <div className="flex items-center justify-between border-b border-border/70 px-3.5 py-2.5">
            <span className="text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Users</span>
            <Button size="sm" variant="secondary" onClick={openCreateUser}><UserPlus size={13} /> Add user</Button>
          </div>
          <CardContent className="p-0">
            {usersQ.isLoading && !usersQ.data && <div className="p-3"><Skeleton className="h-16" /></div>}
            <div className="overflow-auto">
              <table className="w-full text-xs">
                <thead className="bg-panel text-[10px] uppercase tracking-wide text-muted"><tr><th className="border-b border-border px-3 py-2 text-left">User</th><th className="border-b border-border px-2 py-2 text-left">Role</th><th className="border-b border-border px-2 py-2 text-left">Scopes</th><th className="border-b border-border px-2 py-2 text-left">TOTP</th><th className="border-b border-border px-2 py-2 text-left">Status</th><th className="border-b border-border px-3 py-2" /></tr></thead>
                <tbody>
                  {(usersQ.data?.users || []).map((u) => (
                    <tr key={u.id} className="border-b border-border/40">
                      <td className="px-3 py-2"><div className="font-medium text-fg">{u.username}</div><div className="text-[10px] text-muted">{u.display_name} · last login {u.last_login_at ? formatShortDate(u.last_login_at) : 'never'}</div></td>
                      <td className="px-2 py-2"><span className="rounded border border-border px-1.5 py-0.5 text-[10px] uppercase text-muted">{u.role}</span></td>
                      <td className="px-2 py-2 text-[10px] text-muted">{u.role === 'admin' ? 'all hosts' : <>hosts: {(u.hosts || []).join(', ') || 'none'} · groups: {(u.groups || []).join(', ') || 'none'}</>}</td>
                      <td className="px-2 py-2 text-[10px]">{u.totp_enabled ? <span className="text-healthy">enabled</span> : <span className="text-muted">off</span>}</td>
                      <td className="px-2 py-2 text-[10px]">{u.disabled ? <span className="text-critical">disabled</span> : <span className="text-healthy">active</span>}</td>
                      <td className="px-3 py-2 text-right"><Button size="sm" variant="ghost" onClick={() => openEditUser(u)}>Edit</Button><Button size="sm" variant="ghost" onClick={() => delUser(u)} aria-label="Delete user"><Trash2 size={12} /></Button></td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </CardContent>
        </Card>
      )}

      {isAdmin && (
        <Card>
          <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Authentication audit trail (latest 100)</div>
          <CardContent className="p-0">
            <div className="max-h-[300px] overflow-auto">
              <table className="w-full text-[11px]">
                <thead className="sticky top-0 bg-panel text-[10px] uppercase text-muted"><tr><th className="border-b border-border px-3 py-1.5 text-left">Time</th><th className="border-b border-border px-2 py-1.5 text-left">Actor</th><th className="border-b border-border px-2 py-1.5 text-left">Action</th><th className="border-b border-border px-2 py-1.5 text-left">Target</th><th className="border-b border-border px-3 py-1.5 text-left">IP</th></tr></thead>
                <tbody>
                  {(auditQ.data?.entries || []).map((e) => (
                    <tr key={e.id} className="border-b border-border/40"><td className="px-3 py-1.5 mono text-[10px] text-muted">{formatShortDate(e.ts)}</td><td className="px-2 py-1.5 text-fg">{e.actor}</td><td className="px-2 py-1.5 text-muted">{e.action}</td><td className="px-2 py-1.5 mono text-[10px] text-muted">{e.target}{e.detail ? ` · ${e.detail}` : ''}</td><td className="px-3 py-1.5 mono text-[10px] text-muted">{e.ip}</td></tr>
                  ))}
                </tbody>
              </table>
            </div>
          </CardContent>
        </Card>
      )}

      <Modal open={!!uModal} onClose={() => setUModal(null)} title={uModal?.mode === 'edit' ? `Edit user ${uModal.user?.username}` : 'Add user'} footer={<><Button variant="ghost" onClick={() => setUModal(null)}>Cancel</Button><Button onClick={saveUser}>Save user</Button></>}>
        <div className="grid gap-3 sm:grid-cols-2">
          {uModal?.mode === 'create' && <Field label="Username"><Input value={uForm.username} onChange={(e) => setUForm({ ...uForm, username: e.target.value })} autoComplete="off" /></Field>}
          <Field label="Display name"><Input value={uForm.display_name} onChange={(e) => setUForm({ ...uForm, display_name: e.target.value })} /></Field>
          {uModal?.mode === 'create' && <Field label="Password (min 10 chars)" className="sm:col-span-2"><Input type="password" value={uForm.password} onChange={(e) => setUForm({ ...uForm, password: e.target.value })} autoComplete="new-password" /></Field>}
          <Field label="Role" hint="admin: full control · operator: ack/acknowledge incidents, annotations · viewer: read-only">
            <Select value={uForm.role} onChange={(e) => setUForm({ ...uForm, role: e.target.value })}><option value="viewer">Viewer</option><option value="operator">Operator</option><option value="admin">Administrator</option></Select>
          </Field>
          {uModal?.mode === 'edit' && <div className="flex items-center gap-2"><Switch checked={uForm.disabled} onChange={(v) => setUForm({ ...uForm, disabled: v })} label="Disabled" /><span className="text-xs text-muted">Disabled</span></div>}
          <Field label="Allowed host ids (comma separated)" hint="Non-admin users with no host/group scopes see no hosts. Admins see all hosts."><Input value={uForm.hosts} onChange={(e) => setUForm({ ...uForm, hosts: e.target.value })} placeholder="host-id-1, host-id-2" /></Field>
          <Field label="Allowed groups (comma separated)"><Input value={uForm.groups} onChange={(e) => setUForm({ ...uForm, groups: e.target.value })} placeholder="production, staging" /></Field>
          <div className="text-[10px] text-muted sm:col-span-2">Available hosts: {hosts.map((h) => `${h.display_name || h.hostname} (${h.id})`).join(' · ') || 'none'}</div>
        </div>
      </Modal>
    </div>
  )
}

// ---------------- Backups ----------------
function BackupsTab({ isAdmin, onErr, onOk }: { isAdmin: boolean; onErr: (s: string) => void; onOk: (s: string) => void }) {
  const q = useQuery({ queryKey: ['backups'], queryFn: () => apiGet<{ backups: any[] }>('/api/v1/backups'), enabled: isAdmin })
  const [busy, setBusy] = useState(false)
  const create = async () => {
    onErr(''); setBusy(true)
    try { const res = await apiPost<any>('/api/v1/backups'); onOk(`Backup created: ${res.backup?.path}`); q.refetch() } catch (e: any) { onErr(e?.message || 'Backup failed') } finally { setBusy(false) }
  }
  return (
    <div className="space-y-4">
      <Card>
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/70 px-3.5 py-2.5">
          <span className="text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Database backups</span>
          {isAdmin && <Button size="sm" onClick={create} disabled={busy}><Archive size={13} /> {busy ? 'Creating backup…' : 'Create backup now'}</Button>}
        </div>
        <CardContent className="space-y-3">
          <div className="rounded border border-border bg-bg-2 p-3 text-[11px] leading-relaxed text-muted">
            Backups use SQLite <code className="mono">VACUUM INTO</code> for a consistent snapshot and record a SHA-256 checksum. Backup files live under <code className="mono">data/backups/</code> with restricted permissions (0640). The encryption key file <code className="mono">data/secret.key</code> is separate from the database: back it up separately and protect it.
            <pre className="mono mt-2 overflow-auto rounded border border-border bg-panel p-2 text-[10px] text-fg">{`# Restore (stop the server first):
blackbox restore -in /path/to/backup.db
# The CLI verifies SQLite integrity, writes a .before-restore rollback copy, and replaces the DB.
# Offline backup alternative:
blackbox backup -out /path/to/backup.db`}</pre>
          </div>
          {!isAdmin && <div className="text-xs text-muted">Backups are available to administrators.</div>}
          {isAdmin && q.isLoading && !q.data && <Skeleton className="h-16" />}
          {isAdmin && (q.data?.backups || []).length === 0 && !q.isLoading && <EmptyState icon={<Archive size={24} />} title="No backups recorded yet" description="Create a backup before upgrades or significant changes. Retention and restore procedures are documented in docs/backup-restore.md." action={<Button onClick={create} disabled={busy}>Create backup</Button>} />}
          {(q.data?.backups || []).map((b) => (
            <div key={`${b.ts}-${b.path}`} className="rounded border border-border bg-bg-2 px-3 py-2 text-[11px]">
              <div className="flex flex-wrap items-center justify-between gap-2"><span className="mono text-fg">{b.path}</span><span className="mono text-muted">{formatBytes(b.size_bytes)}</span></div>
              <div className="mt-1 flex flex-wrap items-center gap-x-3 text-[10px] text-muted"><span>created {formatDateTime(b.ts)}</span><span>sha256 <span className="mono">{b.sha256?.slice(0, 16)}…</span></span></div>
            </div>
          ))}
        </CardContent>
      </Card>
    </div>
  )
}
