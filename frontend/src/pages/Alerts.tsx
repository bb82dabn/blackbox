import { useEffect, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { BellRing, Plus, Send, Trash2, Edit3, Webhook, Wrench, CheckCircle2, AlertTriangle, Clock } from 'lucide-react'
import { apiDelete, apiGet, apiPatch, apiPost, qs } from '@/lib/api'
import { useAppStore } from '@/store/app'
import { formatDateTime, formatShortDate } from '@/lib/time'
import { cn } from '@/lib/utils'
import { Button, Card, CardContent, EmptyState, ErrorBanner, Field, Input, Modal, PageHeader, Select, SeverityBadge, Skeleton, Switch, Tabs, Textarea } from '@/components/ui'
import type { AlertRule, MaintenanceWindow, Notification, NotificationChannel } from '@/lib/types'

const METRICS = [
  ['cpu_pct', 'CPU utilization (%)'], ['mem_used_pct', 'Memory used (%)'], ['swap_used_pct', 'Swap used (%)'],
  ['disk_used_pct', 'Disk used (%)'], ['disk_free_bytes', 'Disk free bytes'], ['disk_latency_ms', 'Disk latency (ms)'],
  ['pressure_io', 'IO pressure stall'], ['pressure_mem', 'Memory pressure stall'], ['load1', 'Load average (1m)'],
  ['temp_c', 'Temperature (°C)'], ['net_rx_bps', 'Network receive B/s'], ['net_tx_bps', 'Network transmit B/s'],
  ['proc_count', 'Process count'], ['disk_write_bps', 'Disk write B/s'],
]
const CHANNEL_TYPES = [
  ['webhook', 'Generic webhook'], ['discord', 'Discord webhook'], ['inapp', 'In-app only'],
  ['smtp', 'Email (SMTP)'], ['ntfy', 'ntfy'], ['gotify', 'Gotify'], ['telegram', 'Telegram'],
]

export function AlertsPage() {
  const user = useAppStore((s) => s.user)
  const now = useAppStore((s) => s.now)
  const isAdmin = user?.role === 'admin'
  const [tab, setTab] = useState('rules')
  const [ruleModal, setRuleModal] = useState<{ mode: 'create' | 'edit'; rule?: AlertRule } | null>(null)
  const [chModal, setChModal] = useState<{ mode: 'create' | 'edit'; ch?: NotificationChannel } | null>(null)
  const [mwOpen, setMwOpen] = useState(false)
  const [quietOpen, setQuietOpen] = useState(false)
  const [qStart, setQStart] = useState('22:00')
  const [qEnd, setQEnd] = useState('07:00')
  const [qTz, setQTz] = useState(typeof Intl !== 'undefined' ? Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC' : 'UTC')
  const [qEnabled, setQEnabled] = useState(true)
  const [err, setErr] = useState('')
  const [msg, setMsg] = useState('')
  const [testing, setTesting] = useState('')

  const [ruleForm, setRuleForm] = useState<Partial<AlertRule>>({ name: '', metric: 'disk_used_pct', operator: '<', threshold: 10, duration_sec: 300, severity: 'warning', category: 'threshold', cooldown_sec: 3600, enabled: true, title_template: '' })
  const [chForm, setChForm] = useState<Partial<NotificationChannel>>({ name: '', type: 'webhook', enabled: false, min_severity: 'warning', config: {} })
  const [cfgFields, setCfgFields] = useState<Record<string, string>>({})
  const [mwForm, setMwForm] = useState({ name: '', starts: '', ends: '', suppress: true })

  const rulesQ = useQuery({ queryKey: ['alert-rules'], queryFn: () => apiGet<{ alert_rules: AlertRule[] }>('/api/v1/alert-rules') })
  const channelsQ = useQuery({ queryKey: ['channels'], queryFn: () => apiGet<{ channels: NotificationChannel[] }>('/api/v1/notification-channels'), enabled: isAdmin })
  const notifQ = useQuery({ queryKey: ['notifications'], queryFn: () => apiGet<{ notifications: Notification[] }>('/api/v1/notifications?limit=100'), refetchInterval: 15_000 })
  const mwQ = useQuery({ queryKey: ['maintenance-windows'], queryFn: () => apiGet<{ maintenance_windows: MaintenanceWindow[] }>('/api/v1/maintenance-windows') })
  const quietQ = useQuery({ queryKey: ['quiet-hours'], queryFn: () => apiGet<{ quiet_hours: { id: string; start_minute: number; end_minute: number; timezone: string; enabled: boolean }[] }>('/api/v1/quiet-hours') })

  const rules = rulesQ.data?.alert_rules || []
  const channels = channelsQ.data?.channels || []
  const notifications = notifQ.data?.notifications || []
  const windows = mwQ.data?.maintenance_windows || []
  const quietHours = quietQ.data?.quiet_hours || []

  const flash = (m: string) => { setMsg(m); setTimeout(() => setMsg(''), 3500) }

  const openRuleCreate = () => {
    setRuleForm({ name: '', metric: 'disk_used_pct', operator: '<', threshold: 10, duration_sec: 300, severity: 'warning', category: 'threshold', cooldown_sec: 3600, enabled: true, title_template: '' })
    setErr(''); setRuleModal({ mode: 'create' })
  }
  const openRuleEdit = (r: AlertRule) => { setRuleForm({ ...r }); setErr(''); setRuleModal({ mode: 'edit', rule: r }) }
  const saveRule = async () => {
    setErr('')
    try {
      const payload = { ...ruleForm, threshold: Number(ruleForm.threshold), duration_sec: Number(ruleForm.duration_sec), cooldown_sec: Number(ruleForm.cooldown_sec) }
      if (ruleModal?.mode === 'edit' && ruleModal.rule?.id) await apiPatch(`/api/v1/alert-rules/${ruleModal.rule.id}`, payload)
      else await apiPost('/api/v1/alert-rules', payload)
      setRuleModal(null); rulesQ.refetch(); flash('Alert rule saved')
    } catch (e: any) { setErr(e?.message || 'Failed to save rule') }
  }
  const toggleRule = async (r: AlertRule) => {
    try { await apiPatch(`/api/v1/alert-rules/${r.id}`, { ...r, enabled: !r.enabled }); rulesQ.refetch() } catch (e: any) { setErr(e?.message || 'Failed to update rule') }
  }
  const delRule = async (id: string) => {
    if (!confirm('Delete this alert rule?')) return
    try { await apiDelete(`/api/v1/alert-rules/${id}`); rulesQ.refetch() } catch (e: any) { setErr(e?.message || 'Failed to delete rule') }
  }

  const openChCreate = () => { setChForm({ name: '', type: 'webhook', enabled: false, min_severity: 'warning', config: {} }); setCfgFields({}); setErr(''); setChModal({ mode: 'create' }) }
  const openChEdit = (c: NotificationChannel) => {
    setChForm({ ...c, config: c.config || {} })
    const fields: Record<string, string> = {}
    for (const [k, v] of Object.entries(c.config || {})) fields[k] = typeof v === 'string' ? v : ''
    setCfgFields(fields); setErr(''); setChModal({ mode: 'edit', ch: c })
  }
  const chFieldsFor = (type: string): { key: string; label: string; hint?: string; secret?: boolean; required?: boolean }[] => {
    switch (type) {
      case 'webhook': return [{ key: 'url', label: 'Webhook URL', required: true }, { key: 'secret', label: 'Shared secret header (optional)', secret: true }]
      case 'discord': return [{ key: 'url', label: 'Discord webhook URL', required: true }]
      case 'ntfy': return [{ key: 'url', label: 'ntfy topic URL', required: true, hint: 'e.g. https://ntfy.sh/my-blackbox-topic' }, { key: 'token', label: 'Access token (optional)', secret: true }]
      case 'gotify': return [{ key: 'url', label: 'Gotify server URL', required: true, hint: 'e.g. https://gotify.example.com' }, { key: 'token', label: 'App token', secret: true, required: true }]
      case 'smtp': return [{ key: 'host', label: 'SMTP host', required: true }, { key: 'port', label: 'Port', hint: '587 STARTTLS (default), 25' }, { key: 'from', label: 'From address', required: true }, { key: 'to', label: 'Recipients (comma separated)', required: true }, { key: 'username', label: 'Username (optional)' }, { key: 'password', label: 'Password (optional)', secret: true }]
      case 'telegram': return [{ key: 'bot_token', label: 'Bot token', secret: true, required: true }, { key: 'chat_id', label: 'Chat ID', required: true }]
      default: return []
    }
  }
  const saveChannel = async () => {
    setErr('')
    try {
      const config: Record<string, any> = { ...(chForm.config || {}), ...cfgFields }
      const payload = { ...chForm, config }
      if (chModal?.mode === 'edit' && chModal.ch?.id) await apiPatch(`/api/v1/notification-channels/${chModal.ch.id}`, payload)
      else await apiPost('/api/v1/notification-channels', payload)
      setChModal(null); channelsQ.refetch(); flash('Notification channel saved')
    } catch (e: any) { setErr(e?.message || 'Failed to save channel') }
  }
  const testChannel = async (id: string) => {
    setErr(''); setMsg(''); setTesting(id)
    try { await apiPost(`/api/v1/notification-channels/${id}/test`); flash('Test notification sent successfully') } catch (e: any) { setErr(e?.message || 'Test notification failed') } finally { setTesting('') }
  }
  const delChannel = async (id: string) => {
    if (!confirm('Delete this notification channel?')) return
    try { await apiDelete(`/api/v1/notification-channels/${id}`); channelsQ.refetch() } catch (e: any) { setErr(e?.message || 'Failed to delete channel') }
  }
  const toggleChannel = async (c: NotificationChannel) => {
    try { await apiPatch(`/api/v1/notification-channels/${c.id}`, { ...c, enabled: !c.enabled }); channelsQ.refetch() } catch (e: any) { setErr(e?.message || 'Failed to update channel') }
  }

  const addMw = async () => {
    setErr('')
    try {
      await apiPost('/api/v1/maintenance-windows', {
        name: mwForm.name, host_id: '', starts_at: new Date(mwForm.starts).getTime(), ends_at: new Date(mwForm.ends).getTime(),
        suppress_notifications: mwForm.suppress,
      })
      setMwOpen(false); setMwForm({ name: '', starts: '', ends: '', suppress: true }); mwQ.refetch(); flash('Maintenance window created')
    } catch (e: any) { setErr(e?.message || 'Failed to create maintenance window') }
  }
  const delMw = async (id: string) => {
    try { await apiDelete(`/api/v1/maintenance-windows/${id}`); mwQ.refetch() } catch { /* ignore */ }
  }
  const toMinutes = (hhmm: string) => {
    const [h, m] = hhmm.split(':').map(Number)
    return (Number.isFinite(h) ? h : 0) * 60 + (Number.isFinite(m) ? m : 0)
  }
  const fromMinutes = (n: number) => `${String(Math.floor(n / 60)).padStart(2, '0')}:${String(n % 60).padStart(2, '0')}`
  const addQuiet = async () => {
    setErr('')
    try {
      await apiPost('/api/v1/quiet-hours', { start_minute: toMinutes(qStart), end_minute: toMinutes(qEnd), timezone: qTz.trim() || 'UTC', enabled: qEnabled })
      setQuietOpen(false); quietQ.refetch(); flash('Quiet hours saved')
    } catch (e: any) { setErr(e?.message || 'Failed to save quiet hours') }
  }
  const delQuiet = async (id: string) => {
    try { await apiDelete(`/api/v1/quiet-hours/${id}`); quietQ.refetch() } catch (_e: any) { /* ignore */ }
  }

  return (
    <div className="space-y-4">
      <PageHeader
        icon={<BellRing size={18} />}
        title="Alerts & notifications"
        subtitle="Threshold rules, opt-in destinations, delivery history and maintenance windows"
        actions={
          <div className="flex flex-wrap gap-2">
            {isAdmin && tab === 'rules' && <Button size="sm" onClick={openRuleCreate}><Plus size={13} /> New alert rule</Button>}
            {isAdmin && tab === 'channels' && <Button size="sm" onClick={openChCreate}><Plus size={13} /> Add channel</Button>}
            {isAdmin && tab === 'maintenance' && <Button size="sm" onClick={() => { setErr(''); setMwOpen(true) }}><Plus size={13} /> New maintenance window</Button>}
            {isAdmin && tab === 'quiet' && <Button size="sm" onClick={() => { setErr(''); setQuietOpen(true) }}><Plus size={13} /> Add quiet hours</Button>}
          </div>
        }
      />
      <Tabs value={tab} onChange={setTab} items={[
        { value: 'rules', label: 'Alert rules', count: rules.length },
        { value: 'channels', label: 'Destinations', count: channels.length },
        { value: 'delivery', label: 'Delivery history', count: notifications.length },
        { value: 'maintenance', label: 'Maintenance windows', count: windows.length },
        { value: 'quiet', label: 'Quiet hours', count: quietHours.length },
      ]} />
      {err && <ErrorBanner message={err} />}
      {msg && <div className="rounded border border-healthy/40 bg-healthy/10 px-3 py-2 text-xs text-healthy">{msg}</div>}

      {tab === 'rules' && (
        <>
          <div className="rounded border border-border bg-bg-2 px-3 py-2 text-[11px] text-muted">
            Rules are evaluated deterministically by the analyzer. A breach must persist for the configured duration before creating an incident. Cooldowns suppress repeat notifications. Rules are scoped to the selected server or all servers (value <code className="mono">all</code>). No remediation commands are ever executed.
          </div>
          {rulesQ.isLoading && !rulesQ.data && <Skeleton className="h-20" />}
          {!rulesQ.isLoading && rules.length === 0 && <EmptyState icon={<BellRing size={24} />} title="No alert rules yet" description="Create threshold rules such as: IF available disk space < 10% FOR 5 minutes THEN create warning incident and notify. Built-in deterministic detectors (CPU, memory, disk, thermal, containers, services, gaps) run without any rule configuration." action={isAdmin ? <Button onClick={openRuleCreate}><Plus size={13} /> New alert rule</Button> : undefined} />}
          <div className="grid gap-3 lg:grid-cols-2">
            {rules.map((r) => (
              <Card key={r.id} className={cn('p-3.5', !r.enabled && 'opacity-70')}>
                <div className="flex items-start justify-between gap-2">
                  <div className="min-w-0">
                    <div className="flex items-center gap-2"><span className="truncate text-sm font-medium text-fg">{r.name}</span><SeverityBadge severity={r.severity} /></div>
                    <div className="mt-1.5 flex flex-wrap items-center gap-1.5 text-[11px] text-muted">
                      <span className="rounded bg-bg-2 px-1.5 py-0.5 font-semibold text-brand-2">IF</span>
                      <span className="mono text-fg">{r.metric}</span>
                      <span className="mono">{r.operator}</span>
                      <span className="mono text-fg">{r.threshold}</span>
                      <span className="rounded bg-bg-2 px-1.5 py-0.5 font-semibold text-brand-2">FOR</span>
                      <span>{r.duration_sec}s</span>
                      <span className="rounded bg-bg-2 px-1.5 py-0.5 font-semibold text-brand-2">THEN</span>
                      <span>create {r.severity} incident</span>
                    </div>
                    <div className="mt-1 text-[10px] text-muted">
                      Host: {r.host_id || 'all servers'} · repeat after {r.cooldown_sec}s if unresolved · category {r.category}
                      {r.title_template ? ` · template “${r.title_template}”` : ''}
                    </div>
                  </div>
                  {isAdmin && (
                    <div className="flex shrink-0 items-center gap-1">
                      <Switch checked={r.enabled} onChange={() => toggleRule(r)} label={`Enable ${r.name}`} />
                      <Button size="icon" variant="ghost" onClick={() => openRuleEdit(r)} aria-label="Edit rule"><Edit3 size={12} /></Button>
                      <Button size="icon" variant="ghost" onClick={() => delRule(r.id!)} aria-label="Delete rule"><Trash2 size={12} /></Button>
                    </div>
                  )}
                </div>
              </Card>
            ))}
          </div>
        </>
      )}

      {tab === 'channels' && (
        <>
          {!isAdmin && <div className="rounded border border-border bg-bg-2 px-3 py-2 text-[11px] text-muted">Notification destinations can only be viewed and changed by administrators.</div>}
          {isAdmin && (
            <div className="rounded border border-border bg-bg-2 px-3 py-2 text-[11px] text-muted">
              Nothing is sent until you configure and enable a destination. Supported: in-app, Discord, generic webhook, SMTP email (STARTTLS), ntfy, Gotify and Telegram. Secrets are masked in the dashboard after saving. Delivery is at-least-once with retries/backoff.
            </div>
          )}
          {isAdmin && channelsQ.isLoading && <Skeleton className="h-20" />}
          {isAdmin && !channelsQ.isLoading && channels.length === 0 && <EmptyState icon={<Webhook size={24} />} title="No notification destinations configured" description="Add a destination to receive incident notifications. The in-app notification center shows all notifications regardless of external channels." action={<Button onClick={openChCreate}><Plus size={13} /> Add channel</Button>} />}
          {isAdmin && (
            <div className="grid gap-3 lg:grid-cols-2">
              {channels.map((c) => (
                <Card key={c.id} className={cn('p-3.5', !c.enabled && 'opacity-75')}>
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0">
                      <div className="flex items-center gap-2"><span className="text-sm font-medium text-fg">{c.name}</span><span className="rounded border border-border px-1.5 py-0.5 text-[10px] uppercase text-muted">{c.type}</span><span className={cn('rounded border px-1.5 py-0.5 text-[10px] uppercase', c.enabled ? 'border-healthy/40 text-healthy' : 'border-border text-muted')}>{c.enabled ? 'enabled' : 'disabled'}</span></div>
                      <div className="mt-1 text-[10px] text-muted">Minimum severity: {c.min_severity} · {Object.keys(c.config || {}).length} config field(s)</div>
                      {c.type === 'inapp' && <div className="mt-1 text-[10px] text-muted">In-app notifications appear in the notification center without an external destination.</div>}
                    </div>
                    <div className="flex shrink-0 items-center gap-1">
                      <Switch checked={c.enabled} onChange={() => toggleChannel(c)} label={`Enable ${c.name}`} />
                    </div>
                  </div>
                  <div className="mt-3 flex flex-wrap gap-1.5">
                    <Button size="sm" variant="secondary" onClick={() => testChannel(c.id!)} disabled={testing === c.id}><Send size={12} /> {testing === c.id ? 'Sending…' : 'Send test'}</Button>
                    <Button size="sm" variant="outline" onClick={() => openChEdit(c)}><Edit3 size={12} /> Edit</Button>
                    <Button size="sm" variant="ghost" onClick={() => delChannel(c.id!)}><Trash2 size={12} /> Delete</Button>
                  </div>
                </Card>
              ))}
            </div>
          )}
        </>
      )}

      {tab === 'delivery' && (
        <Card>
          <CardContent className="p-0">
            {notifQ.isLoading && !notifQ.data && <div className="space-y-2 p-3"><Skeleton className="h-10" /><Skeleton className="h-10" /></div>}
            {!notifQ.isLoading && notifications.length === 0 && <div className="px-4 py-10 text-center text-xs text-muted">No notifications yet. When incidents open or resolve and an enabled destination matches the severity filter, delivery attempts appear here with status, attempts and errors.</div>}
            {notifications.length > 0 && (
              <div className="overflow-auto">
                <table className="w-full text-xs">
                  <thead className="bg-panel text-[10px] uppercase text-muted"><tr><th className="border-b border-border px-3 py-2 text-left">Created</th><th className="border-b border-border px-2 py-2 text-left">Title</th><th className="border-b border-border px-2 py-2 text-left">Severity</th><th className="border-b border-border px-2 py-2 text-left">Channel</th><th className="border-b border-border px-2 py-2 text-left">Status</th><th className="border-b border-border px-2 py-2 text-left">Attempts / error</th></tr></thead>
                  <tbody>
                    {notifications.map((n) => (
                      <tr key={n.id} className="border-b border-border/40">
                        <td className="whitespace-nowrap px-3 py-1.5 mono text-[10px] text-muted">{formatShortDate(n.created_at)}</td>
                        <td className="px-2 py-1.5"><div className="text-fg">{n.title}</div>{n.body && <div className="line-clamp-2 text-[10px] text-muted">{n.body}</div>}{n.incident_id && <a href={`/incidents?id=${n.incident_id}`} className="text-[10px] text-brand-2 hover:underline">incident →</a>}</td>
                        <td className="px-2 py-1.5"><SeverityBadge severity={n.severity || 'warning'} /></td>
                        <td className="px-2 py-1.5 text-muted">{n.channel_name || '—'}</td>
                        <td className="px-2 py-1.5"><span className={cn('inline-flex items-center gap-1 text-[11px]', n.status === 'sent' ? 'text-healthy' : n.status === 'failed' ? 'text-critical' : 'text-muted')}>{n.status === 'sent' ? <CheckCircle2 size={12} /> : n.status === 'failed' ? <AlertTriangle size={12} /> : <Clock size={12} />}{n.status}</span></td>
                        <td className="px-2 py-1.5 text-[10px] text-muted">{n.attempts || 0}{n.error ? ` · ${n.error}` : ''}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </CardContent>
        </Card>
      )}

      {tab === 'maintenance' && (
        <>
          <div className="rounded border border-border bg-bg-2 px-3 py-2 text-[11px] text-muted">During an active maintenance window, incident notifications are suppressed. Observations and history are still recorded — maintenance does not erase evidence.</div>
          {mwQ.isLoading && !mwQ.data && <Skeleton className="h-16" />}
          {!mwQ.isLoading && windows.length === 0 && <EmptyState icon={<Wrench size={24} />} title="No maintenance windows" description="Create a window to suppress notifications during planned work." action={isAdmin ? <Button onClick={() => setMwOpen(true)}><Plus size={13} /> New maintenance window</Button> : undefined} />}
          <div className="space-y-2">
            {windows.map((m) => (
              <Card key={m.id} className="flex flex-wrap items-center justify-between gap-2 p-3">
                <div>
                  <div className="flex items-center gap-2 text-sm font-medium text-fg"><Wrench size={13} className="text-brand-2" /> {m.name} <span className="rounded border border-border px-1.5 py-0.5 text-[10px] uppercase text-muted">{m.host_id || 'all hosts'}</span></div>
                  <div className="mt-1 text-[11px] text-muted">{formatDateTime(m.starts_at)} → {formatDateTime(m.ends_at)} · {m.suppress_notifications ? 'notifications suppressed' : 'notifications allowed'}</div>
                </div>
                {isAdmin && <Button size="sm" variant="ghost" onClick={() => delMw(m.id!)}><Trash2 size={12} /> Delete</Button>}
              </Card>
            ))}
          </div>
        </>
      )}

      {tab === 'quiet' && (
        <>
          <div className="rounded border border-border bg-bg-2 px-3 py-2 text-[11px] leading-relaxed text-muted">
            During quiet hours, notifications with severity <b className="text-fg">info, notice or warning</b> are suppressed (including repeat reminders); <b className="text-critical">critical and emergency</b> incidents are still delivered. Times are interpreted in the schedule&apos;s timezone and support overnight ranges (for example 22:00 → 07:00). Maintenance windows still suppress all notifications for their host/range.
          </div>
          {quietQ.isLoading && !quietQ.data && <Skeleton className="h-16" />}
          {!quietQ.isLoading && quietHours.length === 0 && (
            <EmptyState icon={<Clock size={24} />} title="No quiet hours configured" description="Add a schedule to silence non-critical notifications overnight. Critical and emergency incidents are always delivered." action={isAdmin ? <Button onClick={() => setQuietOpen(true)}><Plus size={13} /> Add quiet hours</Button> : undefined} />
          )}
          <div className="space-y-2">
            {quietHours.map((q) => (
              <Card key={q.id} className="flex flex-wrap items-center justify-between gap-2 p-3">
                <div>
                  <div className="flex items-center gap-2 text-sm font-medium text-fg"><Clock size={13} className="text-brand-2" /> {fromMinutes(q.start_minute)} → {fromMinutes(q.end_minute)} <span className="rounded border border-border px-1.5 py-0.5 text-[10px] uppercase text-muted">{q.timezone}</span> <span className={cn('rounded border px-1.5 py-0.5 text-[10px] uppercase', q.enabled ? 'border-healthy/40 text-healthy' : 'border-border text-muted')}>{q.enabled ? 'enabled' : 'disabled'}</span></div>
                  <div className="mt-1 text-[10px] text-muted">Suppresses info/notice/warning notifications during this window; critical/emergency still delivered.</div>
                </div>
                {isAdmin && <Button size="sm" variant="ghost" onClick={() => delQuiet(q.id)}><Trash2 size={12} /> Delete</Button>}
              </Card>
            ))}
          </div>
        </>
      )}

      {/* Quiet hours modal */}
      <Modal open={quietOpen} onClose={() => setQuietOpen(false)} title="Add quiet hours" footer={<><Button variant="ghost" onClick={() => setQuietOpen(false)}>Cancel</Button><Button onClick={addQuiet}>Save quiet hours</Button></>}>
        <div className="grid gap-3">
          <div className="grid grid-cols-2 gap-3">
            <Field label="Start time (local to timezone)"><Input type="time" value={qStart} onChange={(e) => setQStart(e.target.value)} /></Field>
            <Field label="End time (local to timezone)"><Input type="time" value={qEnd} onChange={(e) => setQEnd(e.target.value)} /></Field>
          </div>
          <Field label="Timezone (IANA name)" hint="e.g. America/Toronto, Europe/Berlin, UTC"><Input value={qTz} onChange={(e) => setQTz(e.target.value)} placeholder="UTC" /></Field>
          <div className="flex items-center gap-2"><Switch checked={qEnabled} onChange={setQEnabled} label="Enable quiet hours" /><span className="text-xs text-muted">Enabled</span></div>
          <div className="text-[10px] leading-relaxed text-muted">Overnight ranges wrap past midnight (start &gt; end). Only non-critical notifications are suppressed; critical/emergency incidents are always delivered.</div>
        </div>
      </Modal>

      {/* Rule modal */}
      <Modal open={!!ruleModal} onClose={() => setRuleModal(null)} title={ruleModal?.mode === 'edit' ? 'Edit alert rule' : 'New alert rule'} wide footer={<><Button variant="ghost" onClick={() => setRuleModal(null)}>Cancel</Button><Button onClick={saveRule}>{ruleModal?.mode === 'edit' ? 'Save rule' : 'Create rule'}</Button></>}>
        {err && <div className="mb-3 rounded border border-critical/40 bg-critical/10 px-3 py-2 text-xs text-critical">{err}</div>}
        <div className="mb-3 rounded border border-border bg-bg-2 p-3 text-[11px] text-fg">
          <span className="rounded bg-panel px-1.5 py-0.5 font-semibold text-brand-2">IF</span> <span className="mono">{ruleForm.metric}</span> <span className="mono">{ruleForm.operator}</span> <span className="mono">{ruleForm.threshold}</span> <span className="rounded bg-panel px-1.5 py-0.5 font-semibold text-brand-2">FOR</span> {ruleForm.duration_sec}s <span className="rounded bg-panel px-1.5 py-0.5 font-semibold text-brand-2">THEN</span> create <span className="capitalize">{ruleForm.severity}</span> incident and notify enabled destinations · repeat after {ruleForm.cooldown_sec}s if unresolved
        </div>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label="Rule name" className="sm:col-span-2"><Input value={ruleForm.name || ''} onChange={(e) => setRuleForm({ ...ruleForm, name: e.target.value })} placeholder="Low disk space warning" /></Field>
          <Field label="Metric">
            <Select value={ruleForm.metric} onChange={(e) => setRuleForm({ ...ruleForm, metric: e.target.value })}>
              {METRICS.map(([v, l]) => <option key={v} value={v}>{l}</option>)}
            </Select>
          </Field>
          <div className="grid grid-cols-2 gap-2">
            <Field label="Operator"><Select value={ruleForm.operator} onChange={(e) => setRuleForm({ ...ruleForm, operator: e.target.value })}>{['<', '<=', '>', '>=', '==', '!='].map((o) => <option key={o} value={o}>{o}</option>)}</Select></Field>
            <Field label="Threshold"><Input type="number" step="any" value={ruleForm.threshold} onChange={(e) => setRuleForm({ ...ruleForm, threshold: Number(e.target.value) })} /></Field>
          </div>
          <Field label="Duration sustained (seconds)" hint="Breach must persist this long before firing"><Input type="number" min={1} max={86400} value={ruleForm.duration_sec} onChange={(e) => setRuleForm({ ...ruleForm, duration_sec: Number(e.target.value) })} /></Field>
          <Field label="Severity"><Select value={ruleForm.severity} onChange={(e) => setRuleForm({ ...ruleForm, severity: e.target.value })}>{['info', 'notice', 'warning', 'critical', 'emergency'].map((s) => <option key={s} value={s}>{s}</option>)}</Select></Field>
          <Field label="Category"><Input value={ruleForm.category || ''} onChange={(e) => setRuleForm({ ...ruleForm, category: e.target.value })} placeholder="threshold" /></Field>
          <Field label="Cooldown / repeat (seconds)"><Input type="number" min={1} max={2592000} value={ruleForm.cooldown_sec} onChange={(e) => setRuleForm({ ...ruleForm, cooldown_sec: Number(e.target.value) })} /></Field>
          <Field label="Host (optional)" hint="Leave empty for all servers or enter a host id"><Input value={ruleForm.host_id || ''} onChange={(e) => setRuleForm({ ...ruleForm, host_id: e.target.value })} /></Field>
          <Field label="Title template (optional)" hint="Placeholders: {host} {value} {threshold} {metric}"><Input value={ruleForm.title_template || ''} onChange={(e) => setRuleForm({ ...ruleForm, title_template: e.target.value })} placeholder="{host}: {metric} is {value}" /></Field>
          <div className="flex items-center gap-2 sm:col-span-2"><Switch checked={ruleForm.enabled !== false} onChange={(v) => setRuleForm({ ...ruleForm, enabled: v })} label="Enable rule" /><span className="text-xs text-muted">Enabled</span></div>
        </div>
      </Modal>

      {/* Channel modal */}
      <Modal open={!!chModal} onClose={() => setChModal(null)} title={chModal?.mode === 'edit' ? 'Edit notification channel' : 'Add notification channel'} wide footer={<><Button variant="ghost" onClick={() => setChModal(null)}>Cancel</Button><Button onClick={saveChannel}>{chModal?.mode === 'edit' ? 'Save channel' : 'Create channel'}</Button></>}>
        {err && <div className="mb-3 rounded border border-critical/40 bg-critical/10 px-3 py-2 text-xs text-critical">{err}</div>}
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label="Channel name"><Input value={chForm.name || ''} onChange={(e) => setChForm({ ...chForm, name: e.target.value })} placeholder="Ops Discord" /></Field>
          <Field label="Type">
            <Select value={chForm.type || 'webhook'} onChange={(e) => { setChForm({ ...chForm, type: e.target.value, config: {} }); setCfgFields({}) }}>
              {CHANNEL_TYPES.map(([v, l]) => <option key={v} value={v}>{l}</option>)}
            </Select>
          </Field>
          <Field label="Minimum severity">
            <Select value={chForm.min_severity || 'warning'} onChange={(e) => setChForm({ ...chForm, min_severity: e.target.value })}>
              {['info', 'notice', 'warning', 'critical', 'emergency'].map((s) => <option key={s} value={s}>{s}</option>)}
            </Select>
          </Field>
          <div className="flex items-center gap-2"><Switch checked={!!chForm.enabled} onChange={(v) => setChForm({ ...chForm, enabled: v })} label="Enable channel" /><span className="text-xs text-muted">Enabled (no sends until enabled)</span></div>
          {chFieldsFor(chForm.type || 'webhook').map((f) => (
            <Field key={f.key} label={f.label + (f.required ? ' *' : '')} hint={f.hint} className={f.key === 'url' ? 'sm:col-span-2' : ''}>
              <Input type={f.secret ? 'password' : 'text'} value={cfgFields[f.key] ?? ''} onChange={(e) => setCfgFields((v) => ({ ...v, [f.key]: e.target.value }))} placeholder={f.secret ? '••••••••' : ''} autoComplete="off" />
            </Field>
          ))}
          {chForm.type === 'inapp' && <div className="text-[11px] text-muted sm:col-span-2">In-app notifications appear in the bell menu without external requests.</div>}
          <div className="text-[10px] leading-relaxed text-muted sm:col-span-2">Secrets are masked after saving and never echoed back. For SMTP, port 587 with STARTTLS is supported. Notification delivery is attempted asynchronously with backoff and retry; failures are visible in Delivery history.</div>
        </div>
      </Modal>

      {/* Maintenance modal */}
      <Modal open={mwOpen} onClose={() => setMwOpen(false)} title="New maintenance window" footer={<><Button variant="ghost" onClick={() => setMwOpen(false)}>Cancel</Button><Button onClick={addMw} disabled={!mwForm.name || !mwForm.starts || !mwForm.ends}>Create window</Button></>}>
        <div className="grid gap-3">
          <Field label="Name"><Input value={mwForm.name} onChange={(e) => setMwForm({ ...mwForm, name: e.target.value })} placeholder="Planned backup maintenance" /></Field>
          <div className="grid grid-cols-2 gap-3">
            <Field label="Starts (local time)"><Input type="datetime-local" value={mwForm.starts} onChange={(e) => setMwForm({ ...mwForm, starts: e.target.value })} /></Field>
            <Field label="Ends (local time)"><Input type="datetime-local" value={mwForm.ends} onChange={(e) => setMwForm({ ...mwForm, ends: e.target.value })} /></Field>
          </div>
          <div className="flex items-center gap-2"><Switch checked={mwForm.suppress} onChange={(v) => setMwForm({ ...mwForm, suppress: v })} label="Suppress notifications" /><span className="text-xs text-muted">Suppress notifications during this window</span></div>
        </div>
      </Modal>
    </div>
  )
}
