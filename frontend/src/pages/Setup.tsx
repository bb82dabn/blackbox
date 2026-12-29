import { useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import {
  ArrowLeft, ArrowRight, BellRing, Check, CheckCircle2, Cpu, Database, ExternalLink, FileText, HardDrive,
  KeyRound, LayoutDashboard, Radio, RefreshCw, Server, Settings2, ShieldCheck, Terminal, UserPlus, Webhook,
} from 'lucide-react'
import { apiGet, apiPost, setCsrfToken } from '@/lib/api'
import { useAppStore } from '@/store/app'
import { Logo } from '@/components/Logo'
import { Button, Field, Input, Select, Spinner, Switch } from '@/components/ui'
import { cn, formatBytes } from '@/lib/utils'
import { formatDateTime } from '@/lib/time'

interface SetupState {
  needs_setup: boolean
  setup_complete: boolean
  installation_name: string
  recording_mode: string
  integrations: Record<string, boolean>
  retention: {
    raw_days: number; one_min_days: number; fifteen_min_days: number; hourly_days: number
    logs_days: number; processes_days: number; incidents_days: number; storage_ceiling_gb: number
  }
  recorder: { connected: boolean; samples: number; last_sample?: number }
  fleet_mode: string
  hosts: any[]
  channels?: any[]
}

const STEPS = [
  { n: 1, key: 'admin', label: 'Administrator', icon: UserPlus },
  { n: 2, key: 'name', label: 'Installation', icon: Settings2 },
  { n: 3, key: 'recording', label: 'Recording mode', icon: Radio },
  { n: 4, key: 'integrations', label: 'Integrations', icon: Cpu },
  { n: 5, key: 'retention', label: 'Retention', icon: Database },
  { n: 6, key: 'notifications', label: 'Notifications', icon: BellRing },
  { n: 7, key: 'verify', label: 'Verify recorder', icon: CheckCircle2 },
  { n: 8, key: 'done', label: 'Live dashboard', icon: LayoutDashboard },
]

export function SetupPage() {
  const navigate = useNavigate()
  const authenticated = useAppStore((s) => s.authenticated)
  const needsSetup = useAppStore((s) => s.needsSetup)
  const setupComplete = useAppStore((s) => s.setupComplete)
  const setAuth = useAppStore((s) => s.setAuth)
  const version = useAppStore((s) => s.version)
  const installationName = useAppStore((s) => s.installationName)
  const [step, setStep] = useState(1)
  const [state, setState] = useState<SetupState | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [loaded, setLoaded] = useState(false)

  // Step 1 fields
  const [setupToken, setSetupToken] = useState('')
  const [username, setUsername] = useState('admin')
  const [displayName, setDisplayName] = useState('')
  const [password, setPassword] = useState('')
  const [password2, setPassword2] = useState('')
  const [instName, setInstName] = useState('My BlackBox')
  // Step 2-6 fields
  const [name, setName] = useState('')
  const [recordingMode, setRecordingMode] = useState('local')
  const [integrations, setIntegrations] = useState<Record<string, boolean>>({})
  const [retention, setRetention] = useState<SetupState['retention'] | null>(null)
  const [chName, setChName] = useState('')
  const [chType, setChType] = useState('webhook')
  const [chUrl, setChUrl] = useState('')
  const [chEnabled, setChEnabled] = useState(false)
  const [chSaved, setChSaved] = useState(false)

  const refreshState = async () => {
    try {
      const s = await apiGet<SetupState>('/api/setup/state')
      setState(s)
      setName((v) => v || s.installation_name || 'My BlackBox')
      setRecordingMode(s.recording_mode || 'local')
      setIntegrations(s.integrations || {})
      setRetention(s.retention)
      setLoaded(true)
    } catch (e: any) {
      setError(e?.message || 'Unable to load setup state')
    }
  }

  useEffect(() => {
    if (setupComplete) {
      navigate('/', { replace: true })
      return
    }
    if (authenticated) {
      refreshState().then(() => setStep((v) => (v === 1 ? 2 : v)))
    } else {
      setLoaded(true)
    }
  }, [authenticated, setupComplete, navigate])

  const hostId = state?.hosts?.find((h) => h.is_self)?.id || state?.hosts?.[0]?.id || ''
  const overview = useQuery({
    queryKey: ['setup-overview', hostId],
    queryFn: () => apiGet<any>(`/api/v1/hosts/${hostId}/overview`),
    enabled: step === 7 && !!hostId,
    refetchInterval: step === 7 ? 3000 : false,
  })

  const next = () => setStep((s) => Math.min(8, s + 1))
  const prev = () => setStep((s) => Math.max(1, s - 1))

  const initAdmin = async (e: React.FormEvent) => {
    e.preventDefault()
    setError('')
    if (password !== password2) { setError('Passwords do not match'); return }
    if (password.length < 10) { setError('Password must be at least 10 characters'); return }
    setLoading(true)
    try {
      const res = await apiPost<any>('/api/setup/init', {
        setup_token: setupToken.trim(), username, display_name: displayName, password, installation_name: instName,
      })
      setCsrfToken(res.csrf_token)
      const me = await apiGet<any>('/api/auth/me')
      setAuth({
        authenticated: true, user: me.user, csrfToken: me.csrf_token || res.csrf_token,
        needsSetup: false, setupComplete: !!me.setup_complete, fleetMode: me.fleet_mode || 'standalone',
        version: me.version || version, installationName: me.installation_name || instName,
      })
      await refreshState()
      setStep(2)
    } catch (e: any) {
      setError(e?.message || 'Could not create administrator')
    } finally {
      setLoading(false)
    }
  }

  const saveStep = async (payload: Record<string, any>, advance = true) => {
    setError('')
    setLoading(true)
    try {
      const s = await apiPost<SetupState>('/api/setup/step', payload)
      setState(s)
      if (advance) next()
    } catch (e: any) {
      setError(e?.message || 'Failed to save step')
    } finally {
      setLoading(false)
    }
  }

  const createChannel = async () => {
    setError('')
    if (!chName.trim() || !chUrl.trim()) { setError('Channel name and destination URL required'); return }
    setLoading(true)
    try {
      await apiPost('/api/v1/notification-channels', {
        name: chName.trim(), type: chType,
        config: { url: chUrl.trim() }, enabled: chEnabled, min_severity: 'warning',
      })
      setChSaved(true)
      setChName(''); setChUrl(''); setChEnabled(false)
    } catch (e: any) {
      setError(e?.message || 'Failed to create channel')
    } finally {
      setLoading(false)
    }
  }

  const finish = async () => {
    setError('')
    setLoading(true)
    try {
      await apiPost('/api/setup/complete')
      useAppStore.setState({ setupComplete: true })
      navigate('/', { replace: true })
    } catch (e: any) {
      setError(e?.message || 'Could not complete setup')
    } finally {
      setLoading(false)
    }
  }

  const canLeaveStep1 = authenticated
  const stepDisabled = (n: number) => n === 1 ? !canLeaveStep1 : !authenticated

  if (!loaded) {
    return <div className="flex h-full items-center justify-center bg-bg"><Spinner /></div>
  }

  return (
    <div className="min-h-full bg-bg">
      <div className="mx-auto max-w-5xl px-4 py-6 sm:py-10">
        <div className="mb-6 flex items-center justify-between gap-3">
          <div className="flex items-center gap-3">
            <Logo size={34} />
            <div>
              <div className="text-sm font-bold tracking-[0.14em]">BLACKBOX SETUP</div>
              <div className="text-[11px] text-muted">Rewind your server — first-run configuration</div>
            </div>
          </div>
          <div className="mono text-[11px] text-muted">v{version || '0.1.0'}</div>
        </div>

        <div className="grid gap-4 lg:grid-cols-[220px_1fr]">
          <ol className="space-y-1" aria-label="Setup steps">
            {STEPS.map((s) => {
              const Icon = s.icon
              const active = step === s.n
              const done = step > s.n
              const disabled = stepDisabled(s.n)
              return (
                <li key={s.n}>
                  <button
                    type="button"
                    disabled={disabled}
                    onClick={() => setStep(s.n)}
                    className={cn(
                      'flex w-full items-center gap-2 rounded border px-2.5 py-2 text-left text-xs transition-colors',
                      active ? 'border-brand/50 bg-brand/10 text-fg' : done ? 'border-border bg-bg-2 text-muted hover:text-fg' : 'border-transparent text-muted/70 hover:text-fg',
                      disabled && 'opacity-40 cursor-not-allowed',
                    )}
                  >
                    <span className={cn('flex h-5 w-5 shrink-0 items-center justify-center rounded-full border text-[10px]', active ? 'border-brand text-brand-2' : done ? 'border-healthy/50 text-healthy' : 'border-border')}>
                      {done ? <Check size={11} /> : s.n}
                    </span>
                    <Icon size={13} className="shrink-0" />
                    <span className="truncate">{s.label}</span>
                  </button>
                </li>
              )
            })}
          </ol>

          <div className="rounded-lg border border-border bg-panel p-4 sm:p-6">
            {error && <div className="mb-4 rounded border border-critical/40 bg-critical/10 px-3 py-2 text-xs text-critical" role="alert">{error}</div>}

            {step === 1 && (
              <form onSubmit={initAdmin}>
                <h1 className="text-base font-semibold">Step 1 — Create administrator account</h1>
                <p className="mt-1 text-xs leading-relaxed text-muted">
                  BlackBox generated a one-time local setup token on first startup. It was printed in the server log
                  and written to <code className="mono rounded bg-bg-2 px-1 py-0.5 text-[11px]">data/setup.token</code> with restricted permissions.
                </p>
                {needsSetup && (
                  <div className="mt-4 rounded border border-border bg-bg-2 p-3">
                    <div className="flex items-start gap-2 text-[11px] text-muted">
                      <Terminal size={14} className="mt-0.5 shrink-0 text-brand-2" />
                      <div>
                        <div className="font-medium text-fg">Find your setup token</div>
                        <div className="mt-1">Docker Compose: <code className="mono">docker compose logs blackbox</code> or read <code className="mono">data/setup.token</code>.</div>
                        <div className="mt-1">Native binary: <code className="mono">./blackbox setup-token</code>.</div>
                        <div className="mt-1">The token is consumed by this step and cannot be reused.</div>
                      </div>
                    </div>
                  </div>
                )}
                <div className="mt-4 grid gap-3 sm:grid-cols-2">
                  <Field label="Setup token" className="sm:col-span-2">
                    <Input value={setupToken} onChange={(e) => setSetupToken(e.target.value)} placeholder="Paste the one-time token" autoComplete="off" required />
                  </Field>
                  <Field label="Administrator username">
                    <Input value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="username" required />
                  </Field>
                  <Field label="Display name (optional)">
                    <Input value={displayName} onChange={(e) => setDisplayName(e.target.value)} />
                  </Field>
                  <Field label="Password (min. 10 characters)">
                    <Input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="new-password" required minLength={10} />
                  </Field>
                  <Field label="Confirm password">
                    <Input type="password" value={password2} onChange={(e) => setPassword2(e.target.value)} autoComplete="new-password" required minLength={10} />
                  </Field>
                  <Field label="Name your BlackBox installation" className="sm:col-span-2" hint="Shown in the dashboard header and reports.">
                    <Input value={instName} onChange={(e) => setInstName(e.target.value)} required />
                  </Field>
                </div>
                <div className="mt-5 flex justify-end">
                  <Button type="submit" size="lg" disabled={loading}>{loading ? 'Creating…' : <>Create administrator & continue <ArrowRight size={14} /></>}</Button>
                </div>
              </form>
            )}

            {step === 2 && (
              <div>
                <h1 className="text-base font-semibold">Step 2 — Name your installation</h1>
                <p className="mt-1 text-xs text-muted">This name appears in reports, the dashboard and notification messages. The monitored server has its own display name under Servers.</p>
                <div className="mt-4 max-w-md">
                  <Field label="Installation name">
                    <Input value={name} onChange={(e) => setName(e.target.value)} maxLength={120} />
                  </Field>
                </div>
                <div className="mt-5 flex justify-between">
                  <Button variant="ghost" onClick={prev}><ArrowLeft size={14} /> Back</Button>
                  <Button onClick={() => saveStep({ installation_name: name })} disabled={loading || !name.trim()}>Continue <ArrowRight size={14} /></Button>
                </div>
              </div>
            )}

            {step === 3 && (
              <div>
                <h1 className="text-base font-semibold">Step 3 — Select local or remote recording</h1>
                <p className="mt-1 text-xs leading-relaxed text-muted">
                  BlackBox Core can record the machine it runs on, receive observations from independent native recorders, or both.
                </p>
                <div className="mt-4 space-y-2">
                  {[
                    { v: 'local', title: 'Local recording (default)', desc: 'Embedded BlackBox Recorder collects this server\'s Linux metrics, processes, filesystems and Docker containers. Read-only /proc, /sys and optional Docker socket access.' },
                    { v: 'remote', title: 'Remote recording only', desc: 'Use BlackBox as a dedicated hub and connect independent blackbox-recorder agents (or full BlackBox members in Fleet mode). Embedded recorder stops on next restart.' },
                    { v: 'both', title: 'Local and remote', desc: 'Record this server and also receive observations from other hosts.' },
                  ].map((opt) => (
                    <label key={opt.v} className={cn('flex cursor-pointer items-start gap-3 rounded border p-3', recordingMode === opt.v ? 'border-brand/50 bg-brand/8' : 'border-border hover:border-border/80')}>
                      <input type="radio" name="recording_mode" checked={recordingMode === opt.v} onChange={() => setRecordingMode(opt.v)} className="mt-0.5 accent-[rgb(var(--c-brand))]" />
                      <div>
                        <div className="text-xs font-medium text-fg">{opt.title}</div>
                        <div className="mt-0.5 text-[11px] leading-relaxed text-muted">{opt.desc}</div>
                      </div>
                    </label>
                  ))}
                </div>
                <div className="mt-4 rounded border border-border bg-bg-2 p-3 text-[11px] text-muted">
                  <div className="font-medium text-fg">Independent native recorder</div>
                  <p className="mt-1">Install the lightweight <code className="mono">blackbox-recorder</code> Go binary on any Linux host (AMD64/ARM64, no Node/Python required):</p>
                  <pre className="mono mt-2 overflow-auto rounded bg-panel p-2 text-[10px] text-fg">{`blackbox-recorder -master ${window.location.origin} -invite <fleet-invitation>
# or with a recorder token from Servers > Add recorder:
blackbox-recorder -master ${window.location.origin} -token <token>`}</pre>
                  <p className="mt-2">Recorder tokens are created under Servers once you're in the dashboard. No privileged host access is enabled silently.</p>
                </div>
                <div className="mt-5 flex justify-between">
                  <Button variant="ghost" onClick={prev}><ArrowLeft size={14} /> Back</Button>
                  <Button onClick={() => saveStep({ recording_mode: recordingMode })} disabled={loading}>Continue <ArrowRight size={14} /></Button>
                </div>
              </div>
            )}

            {step === 4 && (
              <div>
                <h1 className="text-base font-semibold">Step 4 — Select monitoring integrations</h1>
                <p className="mt-1 text-xs text-muted">All integrations are optional. None are enabled without your explicit choice; each explains the access it uses.</p>
                <div className="mt-4 space-y-2">
                  {[
                    { key: 'docker', title: 'Docker monitoring', desc: 'Read-only allowlisted Docker Engine API over /var/run/docker.sock (list, inspect, stats, events). Environment variables and secret mounts are never collected. The dashboard never receives a Docker API proxy.', env: 'BLACKBOX_DOCKER_ENABLED=true (default)' },
                    { key: 'logs', title: 'Log ingestion', desc: 'Opt-in tailing of authorized log files with credential redaction before storage. Raw logs stay local by default in Fleet sharing.', env: 'BLACKBOX_LOG_PATHS=/var/log/nginx/access.log,...' },
                    { key: 'journal', title: 'Systemd journal', desc: 'Reads journal entries via journalctl with persistent cursor. Requires access to the journal (usually membership in systemd-journal).', env: 'BLACKBOX_JOURNAL_ENABLED=true' },
                    { key: 'changes', title: 'Change tracking', desc: 'Metadata-only change detection for authorized paths, package upgrades (dpkg log), reboots and systemd service transitions. File contents are not stored by default.', env: 'BLACKBOX_CHANGE_PATHS=/etc/nginx/nginx.conf,...' },
                    { key: 'services', title: 'Service health checks', desc: 'Explicitly configured HTTP/HTTPS/TCP/DNS/TLS/systemd/Docker health checks restricted to administrator-approved destinations. Configure after setup under Services.', env: 'Configured under Services' },
                  ].map((it) => (
                    <label key={it.key} className="flex cursor-pointer items-start gap-3 rounded border border-border p-3 hover:border-border/80">
                      <input
                        type="checkbox"
                        checked={!!integrations[it.key]}
                        onChange={(e) => setIntegrations((v) => ({ ...v, [it.key]: e.target.checked }))}
                        className="mt-0.5 accent-[rgb(var(--c-brand))]"
                      />
                      <div className="min-w-0">
                        <div className="text-xs font-medium text-fg">{it.title}</div>
                        <div className="mt-0.5 text-[11px] leading-relaxed text-muted">{it.desc}</div>
                        <div className="mono mt-1 text-[10px] text-muted/80">{it.env}</div>
                      </div>
                    </label>
                  ))}
                </div>
                <div className="mt-5 flex justify-between">
                  <Button variant="ghost" onClick={prev}><ArrowLeft size={14} /> Back</Button>
                  <Button onClick={() => saveStep({ integrations })} disabled={loading}>Continue <ArrowRight size={14} /></Button>
                </div>
              </div>
            )}

            {step === 5 && retention && (
              <div>
                <h1 className="text-base font-semibold">Step 5 — Retention and storage limits</h1>
                <p className="mt-1 text-xs text-muted">BlackBox downsamples automatically and deletes expired data in the background. Incident summaries and evidence are preserved longer than raw data.</p>
                <div className="mt-4 grid gap-3 sm:grid-cols-2">
                  {([
                    ['raw_days', 'High-resolution metrics (days)', '5s/raw samples'],
                    ['one_min_days', 'One-minute aggregates (days)', '60s rollups'],
                    ['fifteen_min_days', 'Fifteen-minute aggregates (days)', '900s rollups'],
                    ['hourly_days', 'Hourly aggregates (days)', '3600s rollups'],
                    ['logs_days', 'Raw logs (days)', 'redacted entries'],
                    ['processes_days', 'Process snapshots (days)', 'top-N snapshots'],
                    ['incidents_days', 'Incident summaries (days)', 'includes evidence'],
                  ] as const).map(([key, label, hint]) => (
                    <Field key={key} label={label} hint={hint}>
                      <Input
                        type="number" min={1} max={3650}
                        value={(retention as any)[key]}
                        onChange={(e) => setRetention({ ...retention, [key]: Number(e.target.value) })}
                      />
                    </Field>
                  ))}
                  <Field label="Storage ceiling (GB)" hint="0 = unlimited. Emergency low-disk behavior preserves incidents and trims low-priority data first.">
                    <Input type="number" min={0} step="0.5" value={retention.storage_ceiling_gb} onChange={(e) => setRetention({ ...retention, storage_ceiling_gb: Number(e.target.value) })} />
                  </Field>
                </div>
                <div className="mt-5 flex justify-between">
                  <Button variant="ghost" onClick={prev}><ArrowLeft size={14} /> Back</Button>
                  <Button onClick={() => saveStep({ retention })} disabled={loading}>Continue <ArrowRight size={14} /></Button>
                </div>
              </div>
            )}

            {step === 6 && (
              <div>
                <h1 className="text-base font-semibold">Step 6 — Notifications (optional)</h1>
                <p className="mt-1 text-xs leading-relaxed text-muted">
                  Notification channels are opt-in. Nothing is sent until you configure and enable a destination.
                  Supported channels: in-app, Discord webhook, generic webhook, SMTP, ntfy, Gotify and Telegram.
                  Delivery history and retries are managed under Alerts.
                </p>
                {chSaved && <div className="mt-3 rounded border border-healthy/40 bg-healthy/10 px-3 py-2 text-xs text-healthy">Channel saved. You can add more channels or rules under Alerts.</div>}
                <div className="mt-4 grid gap-3 sm:grid-cols-2">
                  <Field label="Channel name">
                    <Input value={chName} onChange={(e) => setChName(e.target.value)} placeholder="Ops webhook" />
                  </Field>
                  <Field label="Channel type">
                    <Select value={chType} onChange={(e) => setChType(e.target.value)}>
                      <option value="webhook">Generic webhook</option>
                      <option value="discord">Discord webhook</option>
                      <option value="ntfy">ntfy</option>
                      <option value="gotify">Gotify</option>
                    </Select>
                  </Field>
                  <Field label="Destination URL" className="sm:col-span-2" hint="For Gotify use the server base URL (e.g. https://gotify.example.com); configure tokens under Alerts.">
                    <Input value={chUrl} onChange={(e) => setChUrl(e.target.value)} placeholder="https://…" />
                  </Field>
                  <div className="flex items-center gap-2 sm:col-span-2">
                    <Switch checked={chEnabled} onChange={setChEnabled} label="Enable channel" />
                    <span className="text-xs text-muted">Enable this channel now (you can test it later under Alerts)</span>
                  </div>
                </div>
                <div className="mt-3 flex flex-wrap gap-2">
                  <Button variant="secondary" onClick={createChannel} disabled={loading}><Webhook size={13} /> Add channel</Button>
                  <Button variant="ghost" onClick={() => { window.open('/alerts', '_blank') }}><ExternalLink size={13} /> Open alert settings</Button>
                </div>
                <div className="mt-5 flex justify-between">
                  <Button variant="ghost" onClick={prev}><ArrowLeft size={14} /> Back</Button>
                  <div className="flex gap-2">
                    <Button variant="secondary" onClick={next}>Skip for now</Button>
                    <Button onClick={next}>Continue <ArrowRight size={14} /></Button>
                  </div>
                </div>
              </div>
            )}

            {step === 7 && (
              <div>
                <h1 className="text-base font-semibold">Step 7 — Verify recorder connectivity</h1>
                <p className="mt-1 text-xs text-muted">The embedded recorder starts shortly after launch and collects real metrics from this server every 5 seconds.</p>
                <div className="mt-4 rounded border border-border bg-bg-2 p-4">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-2 text-sm">
                      <span className={cn('h-2.5 w-2.5 rounded-full', overview.data?.has_data ? 'bg-healthy animate-pulse-dot' : 'bg-warn')} />
                      {overview.data?.has_data ? 'Recorder connected — live data received' : 'Waiting for the first recorder batch…'}
                    </div>
                    <Button variant="secondary" size="sm" onClick={() => overview.refetch()}><RefreshCw size={13} /> Refresh</Button>
                  </div>
                  {overview.data?.has_data && overview.data.sample && (
                    <div className="mt-3 grid grid-cols-2 gap-3 text-xs sm:grid-cols-4">
                      <div><div className="text-[10px] uppercase tracking-wide text-muted">CPU</div><div className="mono text-fg">{overview.data.sample.cpu_pct.toFixed(1)}%</div></div>
                      <div><div className="text-[10px] uppercase tracking-wide text-muted">Memory</div><div className="mono text-fg">{overview.data.sample.mem_total ? ((100 * (overview.data.sample.mem_total - overview.data.sample.mem_available)) / overview.data.sample.mem_total).toFixed(1) : '—'}%</div></div>
                      <div><div className="text-[10px] uppercase tracking-wide text-muted">Processes</div><div className="mono text-fg">{overview.data.sample.proc_count}</div></div>
                      <div><div className="text-[10px] uppercase tracking-wide text-muted">Last sample</div><div className="mono text-fg">{formatDateTime(overview.data.sample.ts)}</div></div>
                    </div>
                  )}
                  {!overview.data?.has_data && (
                    <div className="mt-3 text-[11px] leading-relaxed text-muted">
                      If this server is remote-only or the embedded recorder is disabled, that's expected. You can continue and connect a native recorder later.
                    </div>
                  )}
                </div>
                <div className="mt-4 rounded border border-border bg-bg-2 p-3 text-[11px] leading-relaxed text-muted">
                  <div className="flex items-center gap-1.5 font-medium text-fg"><FileText size={13} className="text-brand-2" /> Enabling additional host metrics</div>
                  <p className="mt-1">The embedded recorder reads <code className="mono">/proc</code>, <code className="mono">/sys</code> and statfs directly on the host. In Docker, mount <code className="mono">/proc:/host/proc:ro</code> and <code className="mono">/sys:/host/sys:ro</code> and set <code className="mono">BLACKBOX_ROOT=/host</code>. Docker monitoring is optional and only uses a read-only allowlist of Engine API GET endpoints.</p>
                  <p className="mt-1">For another Linux server, run <code className="mono">blackbox-recorder</code> with a recorder token (Servers → Add recorder) or conclude Fleet enrollment from the master.</p>
                </div>
                <div className="mt-5 flex justify-between">
                  <Button variant="ghost" onClick={prev}><ArrowLeft size={14} /> Back</Button>
                  <Button onClick={next}>Continue <ArrowRight size={14} /></Button>
                </div>
              </div>
            )}

            {step === 8 && (
              <div>
                <h1 className="text-base font-semibold">Step 8 — Open the live dashboard</h1>
                <div className="mt-4 rounded border border-healthy/30 bg-healthy/5 p-4">
                  <div className="flex items-center gap-2 text-sm font-medium text-healthy"><ShieldCheck size={16} /> BlackBox is ready</div>
                  <ul className="mt-3 space-y-1.5 text-xs text-muted">
                    <li className="flex items-center gap-2"><Check size={13} className="text-healthy" /> Administrator account created with Argon2id password hashing</li>
                    <li className="flex items-center gap-2"><Check size={13} className="text-healthy" /> Recording mode: <span className="font-medium text-fg">{recordingMode}</span></li>
                    <li className="flex items-center gap-2"><Check size={13} className="text-healthy" /> Automatic downsampling and retention configured</li>
                    <li className="flex items-center gap-2"><Check size={13} className="text-healthy" /> Notification destinations remain opt-in</li>
                    <li className="flex items-center gap-2"><HardDrive size={13} className="text-brand-2" /> History will accumulate over time; the Time Machine replays exactly what was recorded.</li>
                  </ul>
                </div>
                <p className="mt-4 text-xs text-muted">You can change every option later under Settings, Servers, Services, Alerts and (when enabled) Fleet.</p>
                <div className="mt-5 flex justify-between">
                  <Button variant="ghost" onClick={prev}><ArrowLeft size={14} /> Back</Button>
                  <Button onClick={finish} disabled={loading}><LayoutDashboard size={14} /> {loading ? 'Finishing…' : 'Open live dashboard'}</Button>
                </div>
              </div>
            )}
          </div>
        </div>
        <div className="mt-4 text-center text-[10px] text-muted">
          BlackBox is self-hosted and local-first. Data never leaves this installation unless you explicitly configure Fleet sharing or notification destinations.
        </div>
      </div>
    </div>
  )
}
