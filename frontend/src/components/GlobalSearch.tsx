import { useEffect, useRef, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { Search, Server, TriangleAlert, ScrollText } from 'lucide-react'
import { apiGet, qs } from '@/lib/api'
import { useDebounced } from '@/hooks/useDebounce'
import { useAppStore } from '@/store/app'
import { Modal, SeverityBadge, Skeleton } from '@/components/ui'
import { formatShortDate } from '@/lib/time'

export function GlobalSearch() {
  const open = useAppStore((s) => s.commandOpen)
  const setOpen = useAppStore((s) => s.setCommandOpen)
  const selectHost = useAppStore((s) => s.selectHost)
  const navigate = useNavigate()
  const [q, setQ] = useState('')
  const dq = useDebounced(q.trim(), 250)
  const inputRef = useRef<HTMLInputElement>(null)

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        setOpen(true)
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [setOpen])

  useEffect(() => {
    if (open) {
      setQ('')
      setTimeout(() => inputRef.current?.focus(), 30)
    }
  }, [open])

  const { data, isFetching } = useQuery({
    queryKey: ['search', dq],
    queryFn: () => apiGet<any>(`/api/v1/search${qs({ q: dq })}`),
    enabled: open && dq.length >= 2,
  })

  return (
    <Modal open={open} onClose={() => setOpen(false)} title="Global search" wide>
      <div className="flex items-center gap-2 rounded border border-border bg-bg-2 px-3">
        <Search size={15} className="text-muted" />
        <input
          ref={inputRef}
          value={q}
          onChange={(e) => setQ(e.target.value)}
          placeholder="Search servers, incidents, logs…"
          className="h-10 w-full bg-transparent text-sm text-fg placeholder:text-muted/70 focus:outline-none"
        />
        <kbd className="mono rounded border border-border px-1.5 py-0.5 text-[10px] text-muted">ESC</kbd>
      </div>
      <div className="mt-3 space-y-3">
        {dq.length < 2 && <div className="py-6 text-center text-xs text-muted">Type at least 2 characters to search servers, incidents and redacted logs.</div>}
        {dq.length >= 2 && isFetching && !data && <div className="space-y-2"><Skeleton className="h-8 w-full" /><Skeleton className="h-8 w-full" /></div>}
        {data && (
          <>
            {data.hosts?.length > 0 && (
              <section>
                <h4 className="mb-1 flex items-center gap-1.5 text-[10px] font-semibold uppercase tracking-wider text-muted"><Server size={11} /> Servers</h4>
                <div className="divide-y divide-border/60 rounded border border-border">
                  {data.hosts.map((h: any) => (
                    <button
                      key={h.id}
                      className="flex w-full items-center justify-between px-3 py-2 text-left text-xs hover:bg-bg-2"
                      onClick={() => { selectHost(h.id); setOpen(false); navigate('/') }}
                    >
                      <span className="font-medium">{h.name}</span>
                      <span className="text-[11px] text-muted">{[h.group, h.location].filter(Boolean).join(' · ')}</span>
                    </button>
                  ))}
                </div>
              </section>
            )}
            {data.incidents?.length > 0 && (
              <section>
                <h4 className="mb-1 flex items-center gap-1.5 text-[10px] font-semibold uppercase tracking-wider text-muted"><TriangleAlert size={11} /> Incidents</h4>
                <div className="divide-y divide-border/60 rounded border border-border">
                  {data.incidents.map((inc: any) => (
                    <button
                      key={inc.id}
                      className="flex w-full items-center justify-between gap-2 px-3 py-2 text-left text-xs hover:bg-bg-2"
                      onClick={() => { setOpen(false); navigate(`/incidents?id=${inc.id}`) }}
                    >
                      <span className="truncate">{inc.title}</span>
                      <SeverityBadge severity={inc.severity} />
                    </button>
                  ))}
                </div>
              </section>
            )}
            {data.logs?.length > 0 && (
              <section>
                <h4 className="mb-1 flex items-center gap-1.5 text-[10px] font-semibold uppercase tracking-wider text-muted"><ScrollText size={11} /> Logs</h4>
                <div className="divide-y divide-border/60 rounded border border-border">
                  {data.logs.map((l: any) => (
                    <button
                      key={`${l.host_id}-${l.id}`}
                      className="flex w-full flex-col gap-0.5 px-3 py-2 text-left text-xs hover:bg-bg-2"
                      onClick={() => { setOpen(false); navigate(`/logs?q=${encodeURIComponent(q)}&host=${l.host_id || ''}`) }}
                    >
                      <span className="mono line-clamp-2 text-[11px] text-fg">{l.message}</span>
                      <span className="text-[10px] text-muted">{formatShortDate(l.ts)} · {l.source}</span>
                    </button>
                  ))}
                </div>
              </section>
            )}
            {!isFetching && !data.hosts?.length && !data.incidents?.length && !data.logs?.length && (
              <div className="py-6 text-center text-xs text-muted">No matches for “{dq}”.</div>
            )}
          </>
        )}
      </div>
    </Modal>
  )
}
