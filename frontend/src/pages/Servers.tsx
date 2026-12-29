import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Copy, Cpu, Edit3, HardDrive, Plus, Server as ServerIcon, Terminal, Trash2, X } from 'lucide-react'
import { apiDelete, apiGet, apiPatch, apiPost } from '@/lib/api'
import { useAppStore } from '@/store/app'
import { useHosts, useSelectedHost } from '@/hooks/useHosts'
import { formatAge, formatDateTime, formatRelative, formatShortDate } from '@/lib/time'
import { cn, formatBytes } from '@/lib/utils'
import { Button, Card, CardContent, EmptyState, ErrorBanner, Field, Input, Modal, PageHeader, Skeleton, StatusDot, Textarea } from '@/components/ui'
import { useNavigate } from 'react-router-dom'

export function ServersPage() {
  const navigate = useNavigate()
  const user = useAppStore((s) => s.user)
  const now = useAppStore((s) => s.now)
  const selectHost = useAppStore((s) => s.selectHost)
  const selectedHost = useSelectedHost()
  const hostsQ = useHosts()
  const [editHost, setEditHost] = useState<any | null>(null)
  const [form, setForm] = useState({ display_name: '', description: '', group_name: '', location: '', tags: '' })
  const [err, setErr] = useState('')
  const [recorderHost, setRecorderHost] = useState<any | null>(null)
  const [recorderName, setRecorderName] = useState('Native recorder')
  const [newRecorder, setNewRecorder] = useState<{ token: string; id: string } | null>(null)
  const [copied, setCopied] = useState('')
  const [installOpen, setInstallOpen] = useState(false)
  const isAdmin = user?.role === 'admin'
  const canEdit = isAdmin || user?.role === 'operator'

  const hosts = hostsQ.data?.hosts || []

  const openEdit = (h: any) => {
    setEditHost(h)
    setForm({ display_name: h.display_name || '', description: h.description || '', group_name: h.group_name || '', location: h.location || '', tags: (h.tags || []).join(', ') })
    setErr('')
  }
  const saveEdit = async () => {
    if (!editHost) return
    setErr('')
    try {
      const tags = form.tags.split(',').map((t) => t.trim()).filter(Boolean)
      await apiPatch(`/api/v1/hosts/${editHost.id}`, { display_name: form.display_name, description: form.description, group_name: form.group_name, location: form.location, tags })
      setEditHost(null)
      hostsQ.refetch()
    } catch (e: any) { setErr(e?.message || 'Failed to save') }
  }

  const recorderQ = useQuery({
    queryKey: ['recorders', recorderHost?.id],
    queryFn: () => apiGet<{ recorders: any[] }>(`/api/v1/hosts/${recorderHost!.id}/recorders`),
    enabled: !!recorderHost && isAdmin,
  })
  const createRecorder = async () => {
    if (!recorderHost) return
    setErr('')
    try {
      const res = await apiPost<any>(`/api/v1/hosts/${recorderHost.id}/recorders`, { name: recorderName || 'Native recorder', kind: 'independent' })
      setNewRecorder({ token: res.token, id: res.id })
      recorderQ.refetch()
    } catch (e: any) { setErr(e?.message || 'Failed to create recorder token') }
  }
  const revokeRecorder = async (id: string) => {
    try {
      // Recorder revocation endpoint is not exposed; tokens can be removed by admins via API only if implemented.
    } catch { /* ignore */ }
  }
  const copy = async (text: string, key: string) => {
    try { await navigator.clipboard.writeText(text); setCopied(key); setTimeout(() => setCopied(''), 1500) } catch { /* ignore */ }
  }

  return (
    <div className="space-y-4">
      <PageHeader
        icon={<ServerIcon size={18} />}
        title="Servers"
        subtitle="Monitored hosts, identities, metadata and recorder credentials"
        actions={<>
          <Button variant="secondary" size="sm" onClick={() => setInstallOpen(true)}><Terminal size={13} /> Native recorder setup</Button>
          {selectedHost && (
            <Button size="sm" variant="outline" onClick={() => navigate(`/time-machine`)}>History for {selectedHost.display_name || selectedHost.hostname}</Button>
          )}
        </>}
      />

      {hostsQ.error && <ErrorBanner message={(hostsQ.error as any)?.message || 'Failed to load hosts'} onRetry={() => hostsQ.refetch()} />}
      {hostsQ.isLoading && hosts.length === 0 && <div className="space-y-2"><Skeleton className="h-28" /><Skeleton className="h-28" /></div>}
      {!hostsQ.isLoading && hosts.length === 0 && <EmptyState icon={<ServerIcon size={24} />} title="No servers yet" description="This BlackBox instance records its local host automatically when the embedded recorder is enabled." />}

      <div className="grid gap-3 lg:grid-cols-2">
        {hosts.map((h) => {
          const conn = h.connectivity || 'pending'
          const last = Math.max(h.last_heartbeat || 0, h.last_observation || 0)
          const isSelected = selectedHost?.id === h.id
          return (
            <Card key={h.id} className={cn('p-3.5', isSelected && 'border-brand/50')}>
              <div className="flex items-start justify-between gap-3">
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <StatusDot status={conn} />
                    <span className="truncate text-sm font-semibold text-fg">{h.display_name || h.hostname}</span>
                    {h.is_self && <span className="rounded border border-border px-1 text-[9px] uppercase text-muted">this server</span>}
                    {h.source_kind === 'demo' && <span className="rounded bg-brand/20 px-1 text-[9px] font-bold text-brand-2">DEMO</span>}
                    {h.sharing_paused && <span className="rounded bg-warn/15 px-1 text-[9px] text-warn">sharing paused</span>}
                  </div>
                  <div className="mt-0.5 text-[11px] text-muted">
                    <span className="mono">{h.hostname}</span>
                    {h.group_name && <> · {h.group_name}</>}
                    {h.location && <> · {h.location}</>}
                    <span className="capitalize"> · {conn}</span>
                    {last > 0 && <> · last contact {formatRelative(last, now)}</>}
                  </div>
                  {h.description && <p className="mt-1.5 text-[11px] leading-relaxed text-muted">{h.description}</p>}
                  {h.tags && h.tags.length > 0 && (
                    <div className="mt-1.5 flex flex-wrap gap-1">{h.tags.map((t) => <span key={t} className="rounded border border-border bg-bg-2 px-1.5 py-0.5 text-[10px] text-muted">#{t}</span>)}</div>
                  )}
                </div>
                <div className="flex shrink-0 gap-1">
                  {canEdit && <Button size="icon" variant="ghost" onClick={() => openEdit(h)} title="Edit server metadata"><Edit3 size={13} /></Button>}
                </div>
              </div>

              <div className="mt-3 grid grid-cols-2 gap-x-4 gap-y-1.5 text-[11px] sm:grid-cols-3">
                <div><span className="text-muted">OS:</span> <span className="text-fg">{h.os || '—'}</span></div>
                <div><span className="text-muted">Kernel:</span> <span className="mono text-fg">{h.kernel || '—'}</span></div>
                <div><span className="text-muted">Arch:</span> <span className="text-fg">{h.arch || '—'}</span></div>
                <div className="truncate"><Cpu size={11} className="mr-1 inline text-muted" /><span className="text-fg">{h.cores || '—'}× {h.cpu_model || 'CPU unavailable'}</span></div>
                <div><HardDrive size={11} className="mr-1 inline text-muted" /><span className="text-fg">{formatBytes(h.mem_total || 0)} RAM</span></div>
                <div><span className="text-muted">Recorder:</span> <span className="mono text-fg">{h.recorder_version || '—'}</span></div>
                <div><span className="text-muted">Role:</span> <span className="text-fg">{h.role || '—'} / {h.source_kind || '—'}</span></div>
                <div><span className="text-muted">Clock offset:</span> <span className="mono text-fg">{h.clock_offset_ms || 0} ms</span></div>
                <div><span className="text-muted">Last sample:</span> <span className="mono text-fg">{h.last_observation ? formatShortDate(h.last_observation) : '—'}</span></div>
              </div>

              <div className="mt-3 flex flex-wrap items-center gap-2 border-t border-border/60 pt-2.5">
                <Button size="sm" variant="secondary" onClick={() => { selectHost(h.id); navigate('/') }}>Open overview</Button>
                <Button size="sm" variant="ghost" onClick={() => { selectHost(h.id); navigate('/time-machine') }}>Time Machine</Button>
                {isAdmin && <Button size="sm" variant="ghost" onClick={() => { setRecorderHost(h); setNewRecorder(null); setRecorderName('Native recorder'); setErr('') }}><Plus size={13} /> Recorder token</Button>}
              </div>
            </Card>
          )
        })}
      </div>

      {/* Edit metadata modal */}
      <Modal
        open={!!editHost}
        onClose={() => setEditHost(null)}
        title={`Edit server — ${editHost?.hostname || ''}`}
        footer={<><Button variant="ghost" onClick={() => setEditHost(null)}>Cancel</Button><Button onClick={saveEdit}>Save changes</Button></>}
      >
        {err && <div className="mb-3 rounded border border-critical/40 bg-critical/10 px-3 py-2 text-xs text-critical">{err}</div>}
        <div className="grid gap-3">
          <Field label="Display name"><Input value={form.display_name} onChange={(e) => setForm({ ...form, display_name: e.target.value })} /></Field>
          <Field label="Description"><Textarea rows={2} value={form.description} onChange={(e) => setForm({ ...form, description: e.target.value })} /></Field>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label="Group"><Input value={form.group_name} onChange={(e) => setForm({ ...form, group_name: e.target.value })} placeholder="production" /></Field>
            <Field label="Location"><Input value={form.location} onChange={(e) => setForm({ ...form, location: e.target.value })} placeholder="Rack A / Home lab" /></Field>
          </div>
          <Field label="Tags (comma separated)"><Input value={form.tags} onChange={(e) => setForm({ ...form, tags: e.target.value })} placeholder="web, critical" /></Field>
        </div>
      </Modal>

      {/* Recorder tokens modal */}
      <Modal
        open={!!recorderHost}
        onClose={() => { setRecorderHost(null); setNewRecorder(null) }}
        title={`Recorder credentials — ${recorderHost?.display_name || recorderHost?.hostname || ''}`}
        wide
        footer={<Button variant="secondary" onClick={() => { setRecorderHost(null); setNewRecorder(null) }}>Close</Button>}
      >
        {err && <div className="mb-3 rounded border border-critical/40 bg-critical/10 px-3 py-2 text-xs text-critical">{err}</div>}
        {newRecorder && (
          <div className="mb-4 rounded border border-healthy/40 bg-healthy/10 p-3">
            <div className="text-xs font-medium text-healthy">Recorder token created — shown once</div>
            <div className="mono mt-2 break-all rounded border border-border bg-bg px-2 py-1.5 text-[11px] text-fg">{newRecorder.token}</div>
            <div className="mt-2 flex flex-wrap items-center gap-2 text-[11px] text-muted">
              <Button size="sm" variant="secondary" onClick={() => copy(newRecorder.token, 'tok')}><Copy size={12} /> {copied === 'tok' ? 'Copied' : 'Copy token'}</Button>
              <span>Store it with 0600 permissions on the monitored host. It is not displayed again.</span>
            </div>
            <pre className="mono mt-2 overflow-auto rounded border border-border bg-panel p-2 text-[10px] text-fg">{`BLACKBOX_RECORDER_TOKEN=${newRecorder.token} \\
blackbox-recorder -master ${window.location.origin} -data-dir /var/lib/blackbox-recorder`}</pre>
          </div>
        )}
        <div className="grid gap-4 sm:grid-cols-2">
          <div>
            <div className="mb-1.5 text-[11px] font-medium text-muted">Create independent recorder token</div>
            <Field label="Recorder name">
              <Input value={recorderName} onChange={(e) => setRecorderName(e.target.value)} placeholder="e.g. nas-01" />
            </Field>
            <Button className="mt-2" size="sm" onClick={createRecorder}><Plus size={13} /> Create token</Button>
            <p className="mt-2 text-[10px] leading-relaxed text-muted">
              The token can only ingest observations for this host. It cannot read dashboards, change settings or execute commands. For multi-host management use Fleet enrollment instead.
            </p>
          </div>
          <div>
            <div className="mb-1.5 text-[11px] font-medium text-muted">Existing recorders</div>
            {recorderQ.isLoading && <Skeleton className="h-16" />}
            {recorderQ.data?.recorders?.length ? (
              <div className="space-y-1.5">
                {recorderQ.data.recorders.map((r: any) => (
                  <div key={r.id} className="rounded border border-border bg-bg-2 px-2.5 py-1.5 text-[11px]">
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-fg">{r.name}</span>
                      <span className={cn('text-[10px] uppercase', r.revoked ? 'text-critical' : 'text-healthy')}>{r.revoked ? 'revoked' : 'active'}</span>
                    </div>
                    <div className="mono mt-0.5 text-[10px] text-muted">{r.token_prefix}… · {r.kind} · last seen {r.last_seen_at ? formatShortDate(r.last_seen_at) : 'never'}</div>
                  </div>
                ))}
              </div>
            ) : !recorderQ.isLoading && <div className="text-[11px] text-muted">No independent recorder tokens for this host yet.</div>}
          </div>
        </div>
      </Modal>

      {/* Native recorder instructions */}
      <Modal open={installOpen} onClose={() => setInstallOpen(false)} title="Native recorder installation" wide footer={<Button variant="secondary" onClick={() => setInstallOpen(false)}>Close</Button>}>
        <div className="space-y-3 text-xs leading-relaxed text-muted">
          <p>The lightweight <code className="mono text-fg">blackbox-recorder</code> binary collects Linux metrics, processes, filesystems, network statistics, Docker state, authorized logs and changes without requiring Python or Node.js. It supports AMD64 and ARM64.</p>
          <div>
            <div className="font-medium text-fg">1. Build or install the binary</div>
            <pre className="mono mt-1 overflow-auto rounded border border-border bg-bg-2 p-2 text-[10px] text-fg">{`# From a checkout (Go 1.24+)
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o blackbox-recorder ./cmd/blackbox-recorder
# ARM64
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o blackbox-recorder ./cmd/blackbox-recorder`}</pre>
          </div>
          <div>
            <div className="font-medium text-fg">2a. Connect with a recorder token</div>
            <p>Create a token under Servers → Recorder token, then run:</p>
            <pre className="mono mt-1 overflow-auto rounded border border-border bg-bg-2 p-2 text-[10px] text-fg">{`sudo install -d -m 750 /var/lib/blackbox-recorder
sudo BLACKBOX_RECORDER_TOKEN=<token> ./blackbox-recorder \\
  -master ${window.location.origin} -data-dir /var/lib/blackbox-recorder`}</pre>
            <p className="mt-1">The recorder writes a bounded local SQLite buffer and retries deliveries after outages without duplicating observations. State and token are stored with restricted permissions.</p>
          </div>
          <div>
            <div className="font-medium text-fg">2b. Enroll as a recorder-only Fleet source</div>
            <p>On a master, create an invitation under Settings → Fleet, then:</p>
            <pre className="mono mt-1 overflow-auto rounded border border-border bg-bg-2 p-2 text-[10px] text-fg">{`./blackbox-recorder -master ${window.location.origin} -invite <invitation-code> -name nas-01 -data-dir /var/lib/blackbox-recorder`}</pre>
            <p className="mt-1">Compare the printed verification phrase with the pending request on the master and approve it. No telemetry is sent before approval.</p>
          </div>
          <div>
            <div className="font-medium text-fg">3. systemd unit</div>
            <pre className="mono mt-1 overflow-auto rounded border border-border bg-bg-2 p-2 text-[10px] text-fg">{`[Unit]
Description=BlackBox Recorder
After=network-online.target

[Service]
ExecStart=/usr/local/bin/blackbox-recorder -master ${window.location.origin} -data-dir /var/lib/blackbox-recorder
EnvironmentFile=/etc/blackbox-recorder.env
Restart=always
RestartSec=5
User=root
NoNewPrivileges=true
ProtectSystem=strict
ReadWritePaths=/var/lib/blackbox-recorder

[Install]
WantedBy=multi-user.target`}</pre>
          </div>
          <p className="text-[11px]">Optional Docker monitoring uses read-only allowlisted Engine API calls; mount the socket only if you want container observability. Logs are opt-in and redacted before storage.</p>
        </div>
      </Modal>
    </div>
  )
}
