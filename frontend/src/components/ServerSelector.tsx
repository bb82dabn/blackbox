import { useEffect, useRef, useState } from 'react'
import { ChevronDown, Server as ServerIcon, Layers } from 'lucide-react'
import { Link } from 'react-router-dom'
import { useAppStore } from '@/store/app'
import { useTimeWindow } from '@/hooks/useTimeWindow'
import { formatAge } from '@/lib/time'
import { StatusDot } from '@/components/ui'
import { cn } from '@/lib/utils'

export function ServerSelector() {
  const hosts = useAppStore((s) => s.hosts)
  const selectedHostId = useAppStore((s) => s.selectedHostId)
  const selectHost = useAppStore((s) => s.selectHost)
  const fleetMode = useAppStore((s) => s.fleetMode)
  const mode = useAppStore((s) => s.mode)
  const now = useAppStore((s) => s.now)
  const [open, setOpen] = useState(false)
  const ref = useRef<HTMLDivElement>(null)
  const host = hosts.find((h) => h.id === selectedHostId)

  useEffect(() => {
    if (!open) return
    const onDoc = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) setOpen(false)
    }
    document.addEventListener('mousedown', onDoc)
    return () => document.removeEventListener('mousedown', onDoc)
  }, [open])

  const lastSeen = host ? Math.max(host.last_heartbeat || 0, host.last_observation || 0) : 0
  const age = lastSeen ? Math.max(0, now - lastSeen) : 0
  const conn = host?.connectivity || 'pending'

  return (
    <div className="relative min-w-0" ref={ref}>
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="flex h-8 w-full max-w-[280px] min-[1600px]:max-w-[380px] items-center gap-2 rounded border border-border bg-bg-2 px-2.5 text-xs hover:border-brand/50"
        title={host ? host.display_name || host.hostname : 'No server'}
        aria-haspopup="listbox"
        aria-expanded={open}
      >
        <StatusDot status={conn} />
        <ServerIcon size={13} className="text-muted shrink-0" />
        <span className="truncate font-medium text-fg">{host ? host.display_name || host.hostname : 'No server'}</span>
        {host?.group_name && <span className="hidden max-w-[80px] shrink-0 truncate text-[10px] text-muted min-[1600px]:inline">/ {host.group_name}</span>}
        <ChevronDown size={13} className="text-muted" />
      </button>
      {open && (
        <div className="absolute left-0 z-40 mt-1 w-[320px] rounded-lg border border-border bg-panel shadow-2xl" role="listbox">
          <div className="flex items-center justify-between border-b border-border px-3 py-2 text-[10px] uppercase tracking-wider text-muted">
            <span>Servers ({hosts.length})</span>
            <span className="mono normal-case tracking-normal">
              {mode === 'live' ? (conn === 'reporting' ? 'recording' : conn) : `recording paused (${mode})`}
            </span>
          </div>
          <div className="max-h-[320px] overflow-auto p-1">
            {hosts.length === 0 && <div className="px-2 py-4 text-center text-xs text-muted">No servers yet</div>}
            {hosts.map((h) => {
              const ls = Math.max(h.last_heartbeat || 0, h.last_observation || 0)
              const a = ls ? Math.max(0, now - ls) : 0
              return (
                <button
                  key={h.id}
                  type="button"
                  role="option"
                  aria-selected={h.id === selectedHostId}
                  onClick={() => { selectHost(h.id); setOpen(false) }}
                  className={cn('flex w-full items-center gap-2 rounded px-2 py-1.5 text-left text-xs hover:bg-bg-2', h.id === selectedHostId && 'bg-brand/10')}
                >
                  <StatusDot status={h.connectivity || 'pending'} />
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-1.5">
                      <span className="truncate font-medium text-fg">{h.display_name || h.hostname}</span>
                      {h.source_kind === 'demo' && <span className="rounded bg-brand/20 px-1 text-[9px] font-bold text-brand-2">DEMO</span>}
                      {h.is_self && <span className="rounded border border-border px-1 text-[9px] text-muted">this</span>}
                      {h.sharing_paused && <span className="rounded bg-warn/15 px-1 text-[9px] text-warn">paused</span>}
                    </div>
                    <div className="truncate text-[10px] text-muted">
                      {[h.group_name, h.location].filter(Boolean).join(' · ') || h.hostname}
                      {ls ? ` · ${formatAge(a)} ago` : ' · no contact yet'}
                    </div>
                  </div>
                </button>
              )
            })}
          </div>
          <div className="flex items-center justify-between border-t border-border px-3 py-2 text-[11px]">
            <Link to="/servers" onClick={() => setOpen(false)} className="inline-flex items-center gap-1 text-muted hover:text-brand-2"><Layers size={12} /> Manage servers</Link>
            {fleetMode === 'master' && <Link to="/fleet" onClick={() => setOpen(false)} className="text-brand-2 hover:underline">Fleet dashboard</Link>}
            {fleetMode === 'member' && <Link to="/settings?tab=fleet" onClick={() => setOpen(false)} className="text-brand-2 hover:underline">Master connection</Link>}
          </div>
        </div>
      )}
      <span className="sr-only">{host ? `${host.display_name || host.hostname} selected, status ${conn}, last contact ${age ? formatAge(age) + ' ago' : 'never'}` : 'No server selected'}</span>
    </div>
  )
}
