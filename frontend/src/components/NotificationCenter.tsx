import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { Bell, X, CheckCircle2, AlertTriangle, Send } from 'lucide-react'
import { apiGet } from '@/lib/api'
import { useAppStore } from '@/store/app'
import { formatRelative } from '@/lib/time'
import { Button, SeverityBadge, Skeleton } from '@/components/ui'
import type { Notification } from '@/lib/types'

export function NotificationCenter() {
  const open = useAppStore((s) => s.notificationsOpen)
  const setOpen = useAppStore((s) => s.setNotificationsOpen)
  const now = useAppStore((s) => s.now)
  const { data, isLoading } = useQuery({
    queryKey: ['notifications'],
    queryFn: () => apiGet<{ notifications: Notification[] }>('/api/v1/notifications?limit=50'),
    enabled: open,
    refetchInterval: open ? 15_000 : false,
  })
  const items = data?.notifications || []
  return (
    <>
      <button
        type="button"
        onClick={() => setOpen(true)}
        className="relative inline-flex h-8 w-8 items-center justify-center rounded border border-border bg-bg-2 text-muted hover:text-fg"
        aria-label="Notifications"
      >
        <Bell size={15} />
        {items.length > 0 && <span className="absolute -right-0.5 -top-0.5 h-2 w-2 rounded-full bg-brand" />}
      </button>
      {open && (
        <div className="fixed inset-0 z-50 flex justify-end bg-black/50" onMouseDown={(e) => { if (e.target === e.currentTarget) setOpen(false) }}>
          <aside className="flex h-full w-full max-w-md flex-col border-l border-border bg-panel shadow-2xl" role="dialog" aria-label="Notification center">
            <div className="flex items-center justify-between border-b border-border px-4 py-3">
              <h2 className="text-sm font-semibold">Notification center</h2>
              <Button variant="ghost" size="icon" onClick={() => setOpen(false)} aria-label="Close notifications"><X size={15} /></Button>
            </div>
            <div className="flex-1 overflow-auto p-3">
              {isLoading && <div className="space-y-2"><Skeleton className="h-16 w-full" /><Skeleton className="h-16 w-full" /></div>}
              {!isLoading && items.length === 0 && (
                <div className="py-12 text-center text-xs text-muted">
                  No notifications yet. Configure a channel under <Link to="/alerts" onClick={() => setOpen(false)} className="text-brand-2 hover:underline">Alerts</Link> to receive incident notifications.
                </div>
              )}
              <div className="space-y-2">
                {items.map((n) => (
                  <div key={n.id} className="rounded border border-border bg-bg-2/50 p-3">
                    <div className="flex items-start justify-between gap-2">
                      <div className="min-w-0">
                        <div className="flex items-center gap-2">
                          <SeverityBadge severity={n.severity || 'warning'} />
                          <span className="truncate text-xs font-medium text-fg">{n.title}</span>
                        </div>
                        <p className="mt-1 whitespace-pre-wrap text-[11px] leading-relaxed text-muted">{n.body}</p>
                      </div>
                      {n.status === 'sent' ? <CheckCircle2 size={14} className="mt-0.5 shrink-0 text-healthy" aria-label="delivered" />
                        : n.status === 'failed' ? <AlertTriangle size={14} className="mt-0.5 shrink-0 text-critical" aria-label="failed" />
                          : <Send size={14} className="mt-0.5 shrink-0 text-muted" aria-label="pending" />}
                    </div>
                    <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-[10px] text-muted">
                      <span>{formatRelative(n.created_at, now)}</span>
                      {n.channel_name && <span>→ {n.channel_name}</span>}
                      <span className="uppercase">{n.status}</span>
                      {n.incident_id && (
                        <Link to={`/incidents?id=${n.incident_id}`} onClick={() => setOpen(false)} className="text-brand-2 hover:underline">Open incident</Link>
                      )}
                      {n.error && <span className="text-critical">{n.error}</span>}
                    </div>
                  </div>
                ))}
              </div>
            </div>
            <div className="border-t border-border px-4 py-2.5 text-[11px]">
              <Link to="/alerts" onClick={() => setOpen(false)} className="text-brand-2 hover:underline">Manage alert rules and channels →</Link>
            </div>
          </aside>
        </div>
      )}
    </>
  )
}
