import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import {
  Bookmark, Boxes, ChevronDown, ChevronRight, Copy, FastForward, FileDown, Film, Filter, Info, Pause,
  Play, Plus, Rewind, RotateCcw, Search, StepBack, StepForward, TriangleAlert, X, ZoomIn, ZoomOut,
  SkipBack, SkipForward, Clock, BarChart3, CircleDot,
} from 'lucide-react'
import { apiGet, apiPost, downloadFile, qs } from '@/lib/api'
import { useAppStore } from '@/store/app'
import { useSelectedHost } from '@/hooks/useHosts'
import { useTimeWindow } from '@/hooks/useTimeWindow'
import { useSeries, seriesPoints } from '@/hooks/useSeries'
import { useDebounced } from '@/hooks/useDebounce'
import { formatBytes, formatBps, formatPct, formatDuration, formatUptime, cn, severityColor } from '@/lib/utils'
import { formatClock, formatDateTime, formatShortDate, formatTimeOnly, localInputToMs, msToLocalInput, REPLAY_SPEEDS } from '@/lib/time'
import { TrackCanvas, type TrackMarker, type TrackPoint, type TrackSpan } from '@/components/TrackCanvas'
import { Button, Card, CardContent, Field, Input, Modal, SeverityBadge, Select, Skeleton, StatusDot } from '@/components/ui'
import type { Annotation, ContainerSnapshot, Incident, LogEntry, ProcessSample, ServiceState, SnapshotResponse, TimelineResponse } from '@/lib/types'

const TRACK_METRICS = 'cpu_pct,mem_used_pct,swap_used_pct,disk_used_pct,disk_write_bps,net_rx_bps,proc_count'

const TRACK_DEFS = [
  { id: 'cpu', label: 'CPU', color: '#FF6B21', metric: 'cpu_pct', unit: '%', max: 100, kind: 'metric' },
  { id: 'memory', label: 'Memory', color: '#60A5FA', metric: 'mem_used_pct', unit: '%', max: 100, kind: 'metric' },
  { id: 'swap', label: 'Swap', color: '#A78BFA', metric: 'swap_used_pct', unit: '%', max: 100, kind: 'metric' },
  { id: 'storage', label: 'Storage', color: '#FBBF24', metric: 'disk_used_pct', unit: '%', max: 100, kind: 'metric' },
  { id: 'disk_io', label: 'Disk I/O', color: '#FF983D', metric: 'disk_write_bps', unit: 'B/s', kind: 'metric' },
  { id: 'network', label: 'Network', color: '#36D399', metric: 'net_rx_bps', unit: 'B/s', kind: 'metric' },
  { id: 'processes', label: 'Processes', color: '#94A3B8', metric: 'proc_count', unit: '', kind: 'metric' },
  { id: 'containers', label: 'Containers', color: '#36D399', unit: '', kind: 'markers' },
  { id: 'services', label: 'Services', color: '#60A5FA', unit: '', kind: 'markers' },
  { id: 'events', label: 'System events', color: '#FBBF24', unit: '', kind: 'markers' },
  { id: 'changes', label: 'Changes', color: '#A78BFA', unit: '', kind: 'markers' },
  { id: 'logs', label: 'Logs', color: '#94A3B8', unit: 'entries/bin', kind: 'bars' },
  { id: 'incidents', label: 'Incidents', color: '#F05252', unit: '', kind: 'incidents' },
  { id: 'annotations', label: 'Annotations', color: '#FF983D', unit: '', kind: 'annotations' },
  { id: 'recorder', label: 'Recorder availability', color: '#F05252', unit: '', kind: 'gaps' },
] as const

type TrackId = typeof TRACK_DEFS[number]['id']

const SEV_COLORS: Record<string, string> = {
  emergency: '#F05252', critical: '#F05252', warning: '#FBBF24', notice: '#60A5FA', info: '#60A5FA',
}

const MIN_SPAN = 30_000
const MAX_SPAN = 90 * 24 * 3600_000

interface Selection { from: number; to: number }

export function TimeMachinePage() {
  const host = useSelectedHost()
  const hostId = host?.id || useAppStore.getState().selectedHostId
  const w = useTimeWindow()
  const mode = useAppStore((s) => s.mode)
  const now = useAppStore((s) => s.now)
  const anchor = useAppStore((s) => s.anchor)
  const viewEpoch = useAppStore((s) => s.viewEpoch)
  const replaySpeed = useAppStore((s) => s.replaySpeed)
  const playing = useAppStore((s) => s.playing)
  const replayFrom = useAppStore((s) => s.replayFrom)
  const replayEnd = useAppStore((s) => s.replayEnd)
  const compareEnabled = useAppStore((s) => s.compareEnabled)
  const compareHostId = useAppStore((s) => s.compareHostId)
  const compareAt = useAppStore((s) => s.compareAt)
  const hosts = useAppStore((s) => s.hosts)
  const setAnchor = useAppStore((s) => s.setAnchor)
  const startReplay = useAppStore((s) => s.startReplay)
  const toggleReplay = useAppStore((s) => s.toggleReplay)
  const setReplaySpeed = useAppStore((s) => s.setReplaySpeed)
  const returnToLive = useAppStore((s) => s.returnToLive)
  const setCompare = useAppStore((s) => s.setCompare)

  const [view, setView] = useState<{ from: number; to: number }>({ from: w.from, to: w.to })
  const [expanded, setExpanded] = useState<Record<string, boolean>>({})
  const [selection, setSelection] = useState<Selection | null>(null)
  const [hover, setHover] = useState<{ ts: number; track: TrackId | 'ruler' } | null>(null)
  const [jumpOpen, setJumpOpen] = useState(false)
  const [jumpVal, setJumpVal] = useState('')
  const [annotOpen, setAnnotOpen] = useState(false)
  const [annotLabel, setAnnotLabel] = useState('')
  const [annotNote, setAnnotNote] = useState('')
  const [annotKind, setAnnotKind] = useState<'annotation' | 'bookmark'>('bookmark')
  const [annotSaved, setAnnotSaved] = useState(false)
  const [investigateRange, setInvestigateRange] = useState<Selection | null>(null)
  const [copied, setCopied] = useState(false)
  const [savedView, setSavedView] = useState<Selection | null>(null)
  const dragRef = useRef<{ startX: number; moved: boolean; rectLeft: number; width: number; startTs: number; track: TrackId | 'ruler' } | null>(null)
  const timelineWrapRef = useRef<HTMLDivElement>(null)

  const playhead = mode === 'live' ? now : anchor
  const span = Math.max(1000, view.to - view.from)

  // Sync view from global time context when range/mode explicitly changes.
  useEffect(() => {
    if (mode === 'live') {
      const q = Math.floor(now / 5000) * 5000
      const ms = Math.max(1000, w.rangeMs)
      setView({ from: q - ms, to: q })
    } else if (mode === 'replay' && replayFrom && replayEnd) {
      setView({ from: replayFrom, to: replayEnd })
    } else {
      setView({ from: w.from, to: w.to })
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [viewEpoch])

  // In LIVE mode keep the viewport trailing the newest data.
  const liveQ = mode === 'live' ? Math.floor(now / 5000) * 5000 : 0
  useEffect(() => {
    if (mode !== 'live') return
    const ms = Math.max(1000, w.rangeMs)
    setView({ from: liveQ - ms, to: liveQ })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [mode, liveQ])

  const clampView = (nf: number, nt: number) => {
    let from = nf
    let to = nt
    if (to - from < MIN_SPAN) { to = from + MIN_SPAN }
    if (to - from > MAX_SPAN) { to = from + MAX_SPAN }
    const upper = Math.max(now + 5000, w.to)
    if (to > upper) { to = upper; from = Math.max(0, to - Math.min(MAX_SPAN, Math.max(MIN_SPAN, nt - nf))) }
    if (from < 0) { from = 0; to = Math.min(MAX_SPAN, to - from) }
    return { from, to }
  }

  const zoomBy = useCallback((factor: number, centerTs?: number, cursorFraction?: number) => {
    const center = centerTs ?? (playhead >= view.from && playhead <= view.to ? playhead : (view.from + view.to) / 2)
    const frac = cursorFraction ?? ((center - view.from) / span)
    const newSpan = Math.max(MIN_SPAN, Math.min(MAX_SPAN, span * factor))
    const nf = center - newSpan * frac
    const nt = nf + newSpan
    const nv = clampView(nf, nt)
    if (mode === 'live') {
      // Zooming converts live into an inspection view anchored at the cursor.
      setAnchor(center, false)
    }
    setView(nv)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [view.from, view.to, playhead, span, mode, now])

  // Data queries
  const timelineQ = useQuery({
    queryKey: ['tm-timeline', hostId, Math.round(view.from / 1000), Math.round(view.to / 1000)],
    queryFn: () => apiGet<(TimelineResponse & { service_results?: any[]; service_checks?: any[] })>(`/api/v1/hosts/${hostId}/timeline${qs({ from: Math.round(view.from), to: Math.round(view.to) })}`),
    enabled: !!hostId,
    placeholderData: keepPreviousData,
  })
  const seriesQ = useSeries(hostId, TRACK_METRICS.split(','), Math.round(view.from), Math.round(view.to), { enabled: !!hostId })
  const logsQ = useQuery({
    queryKey: ['tm-logs', hostId, Math.round(view.from / 1000), Math.round(view.to / 1000)],
    queryFn: () => apiGet<{ logs: LogEntry[] }>(`/api/v1/hosts/${hostId}/logs${qs({ from: Math.round(view.from), to: Math.round(view.to), limit: 1000, order: 'asc' })}`),
    enabled: !!hostId,
    placeholderData: keepPreviousData,
  })

  const debPlayhead = useDebounced(playhead, 120)
  const snapTs = mode === 'live' ? Math.floor(debPlayhead / 5000) * 5000 : Math.round(debPlayhead / 250) * 250
  const snapshotQ = useQuery({
    queryKey: ['tm-snapshot', hostId, snapTs, mode === 'live'],
    queryFn: () => apiGet<SnapshotResponse>(`/api/v1/hosts/${hostId}/snapshot${qs({ ts: Math.round(debPlayhead) })}`),
    enabled: !!hostId && debPlayhead > 0,
    placeholderData: keepPreviousData,
  })
  const compareSnapQ = useQuery({
    queryKey: ['tm-snapshot-cmp', compareHostId, Math.round(compareAt / 250) * 250],
    queryFn: () => apiGet<SnapshotResponse>(`/api/v1/hosts/${compareHostId}/snapshot${qs({ ts: Math.round(compareAt) })}`),
    enabled: compareEnabled && !!compareHostId && compareAt > 0,
  })

  const investigating = useQuery({
    queryKey: ['tm-investigate', hostId, investigateRange?.from, investigateRange?.to],
    queryFn: () => apiGet<any>(`/api/v1/hosts/${hostId}/investigate${qs({ from: Math.round(investigateRange!.from), to: Math.round(investigateRange!.to) })}`),
    enabled: !!hostId && !!investigateRange,
  })

  // Map series by metric
  const seriesByMetric = useMemo(() => {
    const m: Record<string, TrackPoint[]> = {}
    for (const s of seriesQ.series) {
      m[s.metric] = s.points.map((p) => ({ ts: p.ts, value: p.avg }))
    }
    return m
  }, [seriesQ.series])

  const resolutionSec = useMemo(() => Math.min(...seriesQ.series.map((s) => s.resolution_sec || 0).filter(Boolean)), [seriesQ.series]).valueOf()
  const tl = timelineQ.data
  const gaps = tl?.gaps || []
  const incidents = tl?.incidents || []
  const annotations = tl?.annotations || []
  const events = tl?.events || []
  const changes = tl?.changes || []
  const containerEvents = tl?.container_events || []

  // Log density bars (120 bins).
  const logBars: TrackPoint[] = useMemo(() => {
    const logs = logsQ.data?.logs || []
    if (!logs.length) return []
    const bins = 120
    const counts = new Array(bins).fill(0)
    for (const l of logs) {
      const i = Math.min(bins - 1, Math.max(0, Math.floor(((l.ts - view.from) / span) * bins)))
      counts[i]++
    }
    const binW = span / bins
    const out: TrackPoint[] = []
    for (let i = 0; i < bins; i++) if (counts[i] > 0) out.push({ ts: view.from + binW * (i + 0.5), value: counts[i] })
    return out
  }, [logsQ.data, view.from, view.to, span])

  const markersByTrack: Record<string, TrackMarker[]> = useMemo(() => {
    const incColor = (sev: string) => SEV_COLORS[sev] || '#60A5FA'
    return {
      containers: containerEvents.map((e) => ({ ts: e.ts, color: incColor(e.severity), label: e.summary, severity: e.severity })),
      services: (tl?.service_results || []).filter((r: any) => !r.ok).map((r: any) => {
        const chk = (tl?.service_checks || []).find((c: any) => c.id === r.check_id)
        return { ts: r.ts, color: '#F05252', label: `${chk?.name || 'Service'} unavailable${r.error ? ': ' + r.error : ''}`, severity: 'critical' }
      }),
      events: events.map((e) => ({ ts: e.ts, color: incColor(e.severity), label: e.title, severity: e.severity })),
      changes: changes.map((c) => ({ ts: c.ts, color: '#A78BFA', label: c.summary })),
      annotations: annotations.filter((a) => a.kind !== 'bookmark').map((a) => ({ ts: a.ts, color: '#FF983D', label: `${a.label}${a.note ? ': ' + a.note : ''}` })),
      bookmarks: annotations.filter((a) => a.kind === 'bookmark').map((a) => ({ ts: a.ts, color: '#FF6B21', label: `Bookmark: ${a.label}${a.note ? ' — ' + a.note : ''}` })),
    }
  }, [tl, events, changes, containerEvents, annotations])

  const incidentSpans: TrackSpan[] = useMemo(() => incidents.map((inc) => ({
    start: inc.start_ts, end: inc.end_ts || Math.min(now, playhead), color: SEV_COLORS[inc.severity] || '#F05252', label: inc.title,
  })), [incidents, playhead, now])

  // All navigable event timestamps for prev/next.
  const eventTimes = useMemo(() => {
    const s = new Set<number>()
    for (const e of events) s.add(e.ts)
    for (const c of changes) s.add(c.ts)
    for (const c of containerEvents) s.add(c.ts)
    for (const a of annotations) s.add(a.ts)
    return Array.from(s).sort((a, b) => a - b)
  }, [events, changes, containerEvents, annotations])
  const incidentTimes = useMemo(() => {
    const s = new Set<number>()
    for (const i of incidents) { s.add(i.start_ts); if (i.end_ts) s.add(i.end_ts) }
    return Array.from(s).sort((a, b) => a - b)
  }, [incidents])

  const jumpTo = useCallback((ts: number, pauseReplay = true) => {
    const vspan = view.to - view.from
    if (ts < view.from || ts > view.to) {
      setView(clampView(ts - vspan, ts))
    }
    setAnchor(ts, pauseReplay)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [view.from, view.to, setAnchor])

  const stepBy = (delta: number) => jumpTo(Math.max(0, Math.min(now, playhead + delta)))
  const prevEvent = () => {
    const prev = [...eventTimes].reverse().find((t) => t < playhead - 50)
    if (prev !== undefined) jumpTo(prev)
  }
  const nextEvent = () => {
    const next = eventTimes.find((t) => t > playhead + 50)
    if (next !== undefined) jumpTo(next)
  }
  const prevIncident = () => {
    const prev = [...incidentTimes].reverse().find((t) => t < playhead - 50)
    if (prev !== undefined) jumpTo(prev)
  }
  const nextIncident = () => {
    const next = incidentTimes.find((t) => t > playhead + 50)
    if (next !== undefined) jumpTo(next)
  }

  const togglePlay = () => {
    if (mode === 'replay') toggleReplay()
    else startReplay(view.from, Math.min(view.to, now))
  }

  const fitView = () => {
    if (selection) {
      if (mode === 'live') setAnchor(selection.to, false)
      setView(clampView(selection.from, selection.to))
      return
    }
    if (mode === 'live') {
      const ms = Math.max(1000, w.rangeMs)
      setView({ from: liveQ - ms, to: liveQ })
    } else if (mode === 'replay' && replayFrom && replayEnd) {
      setView({ from: replayFrom, to: replayEnd })
    } else {
      setView({ from: w.from, to: w.to })
    }
  }

  // Mouse interaction handlers on a track timeline area.
  const onTrackMouseDown = (e: React.MouseEvent<HTMLDivElement>, track: TrackId | 'ruler') => {
    if (e.button !== 0) return
    const rect = e.currentTarget.getBoundingClientRect()
    const frac = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width))
    const ts = view.from + frac * span
    dragRef.current = { startX: e.clientX, moved: false, rectLeft: rect.left, width: rect.width, startTs: ts, track }
    e.preventDefault()
  }

  useEffect(() => {
    const onMove = (e: MouseEvent) => {
      const d = dragRef.current
      if (!d) return
      const dx = Math.abs(e.clientX - d.startX)
      if (dx > 4) d.moved = true
      const frac = Math.max(0, Math.min(1, (e.clientX - d.rectLeft) / d.width))
      const ts = view.from + frac * span
      setHover({ ts, track: d.track })
      if (d.moved) {
        setSelection({ from: Math.min(d.startTs, ts), to: Math.max(d.startTs, ts) })
      }
    }
    const onUp = (e: MouseEvent) => {
      const d = dragRef.current
      dragRef.current = null
      if (!d) return
      const frac = Math.max(0, Math.min(1, (e.clientX - d.rectLeft) / d.width))
      const ts = view.from + frac * span
      if (d.moved && Math.abs(e.clientX - d.startX) > 4) {
        const sel = { from: Math.min(d.startTs, ts), to: Math.max(d.startTs, ts) }
        if (sel.to - sel.from > 1000) setSelection(sel)
        else setSelection(null)
      } else {
        jumpTo(ts, true)
      }
    }
    window.addEventListener('mousemove', onMove)
    window.addEventListener('mouseup', onUp)
    return () => {
      window.removeEventListener('mousemove', onMove)
      window.removeEventListener('mouseup', onUp)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [view.from, view.to, span])

  const onWheel = (e: React.WheelEvent<HTMLDivElement>) => {
    e.preventDefault()
    const rect = e.currentTarget.getBoundingClientRect()
    const frac = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width))
    const ts = view.from + frac * span
    const factor = e.deltaY > 0 ? 1.25 : 0.8
    zoomBy(factor, ts, frac)
  }

  const onKeyDown = (e: React.KeyboardEvent<HTMLDivElement>) => {
    const baseStep = Math.max(1000, span / 50)
    switch (e.key) {
      case 'ArrowLeft': e.preventDefault(); stepBy(-(e.shiftKey ? baseStep * 5 : baseStep)); break
      case 'ArrowRight': e.preventDefault(); stepBy(e.shiftKey ? baseStep * 5 : baseStep); break
      case 'Home': e.preventDefault(); jumpTo(view.from); break
      case 'End': e.preventDefault(); jumpTo(view.to); break
      case ' ': e.preventDefault(); togglePlay(); break
      case '[': e.preventDefault(); prevEvent(); break
      case ']': e.preventDefault(); nextEvent(); break
      case ',': e.preventDefault(); prevIncident(); break
      case '.': e.preventDefault(); nextIncident(); break
      case 'Escape': setSelection(null); break
      case '+': case '=': e.preventDefault(); zoomBy(0.75); break
      case '-': e.preventDefault(); zoomBy(1.33); break
      case 'l': case 'L': e.preventDefault(); returnToLive(); break
    }
  }

  const openAnnot = () => {
    setAnnotLabel(''); setAnnotNote(''); setAnnotKind('bookmark'); setAnnotSaved(false); setAnnotOpen(true)
  }
  const saveAnnot = async () => {
    if (!annotLabel.trim()) return
    try {
      await apiPost(`/api/v1/hosts/${hostId}/annotations`, { ts: Math.round(playhead), label: annotLabel.trim(), note: annotNote.trim(), kind: annotKind })
      setAnnotSaved(true)
      setAnnotLabel(''); setAnnotNote('')
      timelineQ.refetch()
      setTimeout(() => setAnnotOpen(false), 500)
    } catch (e: any) {
      alert(e?.message || 'Failed to save annotation')
    }
  }

  const copyLink = async () => {
    try {
      await navigator.clipboard.writeText(window.location.href)
      setCopied(true)
      setTimeout(() => setCopied(false), 1800)
    } catch { /* ignore */ }
  }

  const snap = snapshotQ.data
  const sample = snap?.sample || null
  const playingTime = formatDateTime(playhead)

  // Value formatting for track labels / tooltips
  const trackLastValue = (def: typeof TRACK_DEFS[number]): string => {
    if (def.kind !== 'metric') return ''
    const pts = seriesByMetric[(def as any).metric] || []
    if (!pts.length) return '—'
    if (sample) {
      switch (def.id) {
        case 'cpu': return formatPct(sample.cpu_pct)
        case 'memory': return formatPct(sample.mem_total ? (100 * (sample.mem_total - sample.mem_available)) / sample.mem_total : 0)
        case 'swap': return sample.swap_total ? formatPct((100 * (sample.swap_total - sample.swap_free)) / sample.swap_total) : 'n/a'
        case 'storage': return formatPct(sample.disk_used_pct)
        case 'disk_io': return formatBps(sample.disk_write_bps)
        case 'network': return formatBps(sample.net_rx_bps)
        case 'processes': return String(sample.proc_count)
      }
    }
    const v = pts[pts.length - 1]?.value ?? 0
    if (def.id === 'disk_io' || def.id === 'network') return formatBps(v)
    if ((def as any).unit === '%') return formatPct(v)
    return v.toFixed(0)
  }

  const hoverInfo = (() => {
    if (!hover) return ''
    const time = formatClock(hover.ts, true)
    const def = TRACK_DEFS.find((t) => t.id === hover.track)
    if (!def) return time
    if (def.kind === 'metric') {
      const pts = seriesByMetric[(def as any).metric] || []
      let nearest: TrackPoint | null = null
      let best = Infinity
      for (const p of pts) {
        const d = Math.abs(p.ts - hover.ts)
        if (d < best) { best = d; nearest = p }
      }
      if (!nearest || best > Math.max(30_000, (view.to - view.from) / 100)) return `${time} · no recorded sample`
      const v = def.id === 'disk_io' || def.id === 'network' ? formatBps(nearest.value) : (def as any).unit === '%' ? formatPct(nearest.value) : nearest.value.toFixed(0)
      return `${time} · ${def.label}: ${v} (sample ${formatClock(nearest.ts, false)})`
    }
    const mkAll: Record<string, TrackMarker[]> = { ...markersByTrack, annotations: [...(markersByTrack.annotations || []), ...(markersByTrack.bookmarks || [])] }
    const mk = mkAll[hover.track] || []
    let nearest: TrackMarker | null = null
    let bestPx = 12
    for (const m of mk) {
      const px = Math.abs(((m.ts - view.from) / span) * 1000 - ((hover.ts - view.from) / span) * 1000)
      if (px < bestPx) { bestPx = px; nearest = m }
    }
    if (nearest) return `${formatClock(nearest.ts, true)} · ${nearest.label || def.label}`
    if (hover.track === 'incidents') {
      const spanHit = incidentSpans.find((s) => hover.ts >= s.start && hover.ts <= s.end)
      if (spanHit) return `${time} · ${spanHit.label}`
    }
    if (hover.track === 'logs') {
      const b = logBars.reduce((best, p) => Math.abs(p.ts - hover.ts) < Math.abs((best?.ts ?? 0) - hover.ts) ? p : best, null as TrackPoint | null)
      if (b) return `${time} · ${b.value} log entries nearby`
      return `${time} · no log entries`
    }
    if (hover.track === 'recorder') {
      const g = gaps.find((g) => hover.ts >= g.start_ts && hover.ts <= g.end_ts)
      if (g) return `${time} · recording gap: ${g.reason}`
      return `${time} · recorder availability`
    }
    return time
  })()

  if (!hostId) return <div className="p-6 text-sm text-muted">Select a server to open the Time Machine.</div>

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="flex items-center gap-2 text-lg font-semibold tracking-tight"><Film size={18} className="text-brand" /> Time Machine</h1>
          <p className="mt-0.5 text-xs text-muted">
            {host?.display_name || host?.hostname} · scrub recorded history · {mode === 'live' ? 'LIVE' : mode.toUpperCase()} · stored timestamps are UTC, displayed in local time
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="secondary" size="sm" onClick={copyLink}><Copy size={13} /> {copied ? 'Link copied' : 'Copy shareable link'}</Button>
          <Button variant="secondary" size="sm" onClick={openAnnot}><Plus size={13} /> Bookmark / annotation</Button>
          <Button size="sm" onClick={() => setInvestigateRange(selection || { from: view.from, to: view.to })}><Search size={13} /> Investigate this period</Button>
        </div>
      </div>

      {/* Controls */}
      <Card>
        <div className="flex flex-wrap items-center gap-1.5 p-2">
          <Button size="sm" variant={playing ? 'default' : 'secondary'} onClick={togglePlay} title={playing ? 'Pause replay (Space)' : 'Play replay (Space)'}>
            {playing ? <Pause size={13} /> : <Play size={13} />} {playing ? 'Pause' : mode === 'replay' ? 'Play' : 'Replay'}
          </Button>
          <Button size="icon" variant="ghost" onClick={() => stepBy(-Math.max(1000, span / 20))} title="Rewind (←)"><Rewind size={14} /></Button>
          <Button size="icon" variant="ghost" onClick={() => stepBy(Math.max(1000, span / 20))} title="Fast-forward (→)"><FastForward size={14} /></Button>
          <span className="mx-1 h-5 w-px bg-border" />
          <Button size="sm" variant="ghost" onClick={prevEvent} title="Previous event ([)"><SkipBack size={13} /> Event</Button>
          <Button size="sm" variant="ghost" onClick={nextEvent} title="Next event (])">Event <SkipForward size={13} /></Button>
          <span className="mx-1 h-5 w-px bg-border" />
          <Button size="sm" variant="ghost" onClick={prevIncident} title="Previous incident (,)"><TriangleAlert size={13} /> Incident</Button>
          <Button size="sm" variant="ghost" onClick={nextIncident} title="Next incident (.)">Incident <TriangleAlert size={13} /></Button>
          <span className="mx-1 h-5 w-px bg-border" />
          <Button size="icon" variant="ghost" onClick={() => zoomBy(0.75)} title="Zoom in (+)"><ZoomIn size={14} /></Button>
          <Button size="icon" variant="ghost" onClick={() => zoomBy(1.33)} title="Zoom out (-)"><ZoomOut size={14} /></Button>
          <Button size="sm" variant="ghost" onClick={fitView} title="Fit view"><Filter size={13} /> Fit</Button>
          <Button size="sm" variant="ghost" onClick={() => { setJumpVal(msToLocalInput(playhead)); setJumpOpen(true) }} title="Jump to timestamp"><Clock size={13} /> Jump</Button>
          <div className="flex-1" />
          {mode === 'replay' && (
            <Select value={String(replaySpeed)} onChange={(e) => setReplaySpeed(Number(e.target.value))} aria-label="Replay speed" className="h-7 w-[72px]">
              {REPLAY_SPEEDS.map((s) => <option key={s} value={s}>{s}x</option>)}
            </Select>
          )}
          {mode !== 'live' && <Button size="sm" variant="default" onClick={returnToLive}><RotateCcw size={12} /> Return to Live</Button>}
        </div>
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 border-t border-border/60 px-3 py-1.5 text-[10px] text-muted">
          <span className="mono text-fg">{playingTime}</span>
          <span>Resolution: {Number.isFinite(resolutionSec) && resolutionSec > 0 ? `${resolutionSec}s buckets (server-side aggregation)` : 'auto'}</span>
          <span>Gaps shown in red on the recorder track and overlaid on all tracks</span>
          {snap && !snap.has_data && <span className="text-warn">No recorded observation at or before the playhead</span>}
          {snap && snap.has_data && snap.sample && <span>Nearest sample: {formatClock(snap.sample.ts)} ({formatDuration(Math.abs(playhead - snap.sample.ts))} away)</span>}
          {selection && (
            <span className="inline-flex items-center gap-2 text-info">
              Selection: {formatDuration(selection.to - selection.from)} ({formatClock(selection.from, true)} → {formatClock(selection.to, true)})
              <button className="underline" onClick={() => setInvestigateRange(selection)}>INVESTIGATE THIS PERIOD</button>
              <button onClick={() => setSelection(null)} className="inline-flex items-center gap-0.5 text-muted hover:text-fg"><X size={10} /> clear</button>
            </span>
          )}
        </div>
      </Card>

      {/* Timeline */}
      <Card className="overflow-hidden">
        <div
          ref={timelineWrapRef}
          tabIndex={0}
          onKeyDown={onKeyDown}
          className="select-none outline-none"
          role="application"
          aria-label="Synchronized server history timeline. Use arrow keys to move the playhead, space to replay, brackets for events."
        >
          {/* Ruler */}
          <div className="sticky top-0 z-20 flex border-b border-border bg-panel">
            <div className="w-[156px] shrink-0 border-r border-border px-2.5 py-1.5 text-[10px] font-semibold uppercase tracking-wider text-muted">Tracks</div>
            <div
              className="relative h-8 flex-1 cursor-crosshair"
              onMouseDown={(e) => onTrackMouseDown(e, 'ruler')}
              onMouseMove={(e) => { const r = e.currentTarget.getBoundingClientRect(); setHover({ ts: view.from + Math.max(0, Math.min(1, (e.clientX - r.left) / r.width)) * span, track: 'ruler' }) }}
              onMouseLeave={() => setHover(null)}
              onWheel={onWheel}
            >
              {Array.from({ length: 6 }).map((_, i) => (
                <div key={i} className="absolute top-0 h-full border-l border-border/50 pl-1 text-[10px] leading-8 text-muted/80" style={{ left: `${(i / 5) * 100}%` }}>
                  {i < 5 || true ? formatClock(view.from + (span * i) / 5, span > 12 * 3600_000) : ''}
                </div>
              ))}
              {selection && (
                <div className="pointer-events-none absolute top-0 h-full border-x border-info/60 bg-info/20" style={{ left: `${((selection.from - view.from) / span) * 100}%`, width: `${((selection.to - selection.from) / span) * 100}%` }} />
              )}
              <div className="pointer-events-none absolute top-0 z-30 h-full" style={{ left: `${((playhead - view.from) / span) * 100}%` }}>
                <div className="absolute -left-[5px] top-0 h-0 w-0 border-l-[5px] border-r-[5px] border-t-[7px] border-l-transparent border-r-transparent border-t-brand" />
                <div className="absolute left-0 top-0 h-full w-[1.5px] bg-brand" />
              </div>
              {hover && (
                <div className="pointer-events-none absolute top-0 z-30 h-full w-px bg-fg/30" style={{ left: `${((hover.ts - view.from) / span) * 100}%` }} />
              )}
            </div>
          </div>

          {TRACK_DEFS.map((def) => {
            const isExpanded = expanded[def.id] ?? true
            const height = isExpanded ? 58 : 26
            const points = def.kind === 'metric' ? (seriesByMetric[(def as any).metric] || []) : undefined
            const markers = def.kind === 'markers' ? (markersByTrack[def.id] || []) : def.kind === 'annotations' ? [...(markersByTrack.annotations || []), ...(markersByTrack.bookmarks || [])] : undefined
            const spans = def.id === 'incidents' ? incidentSpans : undefined
            const spansForTrack = def.kind === 'gaps' ? undefined : spans
            const bars = def.kind === 'bars' ? logBars : undefined
            const trackGaps = def.id === 'recorder' ? gaps : undefined
            const markersFiltered = (def.id as string) === 'logs' ? undefined : markers
            return (
              <div key={def.id} className="flex border-b border-border/50 last:border-b-0" data-track={def.id}>
                <div className="flex w-[156px] shrink-0 items-center gap-1.5 border-r border-border px-2 py-1">
                  <button
                    type="button"
                    onClick={() => setExpanded((e) => ({ ...e, [def.id]: !isExpanded }))}
                    className="text-muted hover:text-fg"
                    aria-label={isExpanded ? `Collapse ${def.label} track` : `Expand ${def.label} track`}
                    aria-expanded={isExpanded}
                  >
                    {isExpanded ? <ChevronDown size={12} /> : <ChevronRight size={12} />}
                  </button>
                  <CircleDot size={10} style={{ color: def.color }} />
                  <div className="min-w-0 flex-1">
                    <div className="truncate text-[11px] font-medium text-fg">{def.label}</div>
                    {isExpanded && <div className="truncate text-[10px] text-muted">{trackLastValue(def) || (def.kind === 'markers' ? `${markersFiltered?.length ?? 0} hints` : def.kind === 'incidents' ? `${incidents.length} in view` : (def.id as string) === 'logs' ? `${logsQ.data?.logs?.length ?? 0} entries` : def.kind === 'annotations' ? `${annotations.length}` : `${gaps.length} gaps`)}</div>}
                  </div>
                </div>
                <div
                  className="relative min-w-0 flex-1 cursor-crosshair"
                  onMouseDown={(e) => onTrackMouseDown(e, def.id)}
                  onMouseMove={(e) => {
                    const r = e.currentTarget.getBoundingClientRect()
                    setHover({ ts: view.from + Math.max(0, Math.min(1, (e.clientX - r.left) / r.width)) * span, track: def.id })
                  }}
                  onMouseLeave={() => setHover(null)}
                  onWheel={onWheel}
                >
                  <TrackCanvas
                    from={view.from}
                    to={view.to}
                    height={height}
                    points={points}
                    color={def.color}
                    max={(def as any).max}
                    bars={bars}
                    markers={markersFiltered}
                    spans={spansForTrack}
                    gaps={trackGaps}
                    hoverTs={hover?.track === def.id ? hover.ts : null}
                    emptyLabel={isExpanded ? (def.kind === 'metric' ? 'No recorded samples in this range' : def.kind === 'incidents' ? 'No incidents in this range' : def.kind === 'annotations' ? 'No bookmarks' : 'No markers in this range') : undefined}
                  />
                  {selection && (
                    <div className="pointer-events-none absolute inset-y-0 border-x border-info/50 bg-info/10" style={{ left: `${((selection.from - view.from) / span) * 100}%`, width: `${Math.max(0.5, ((selection.to - selection.from) / span) * 100)}%` }} />
                  )}
                  <div className="pointer-events-none absolute inset-y-0 z-20 w-[1.5px] bg-brand/90" style={{ left: `${((playhead - view.from) / span) * 100}%` }} />
                  {events && containerEvents.length > 0 && def.id === 'incidents' && null}
                </div>
              </div>
            )
          })}
        </div>
        {hover && hoverInfo && (
          <div className="pointer-events-none sticky bottom-0 z-30 border-t border-border bg-bg-2/95 px-3 py-1.5 text-[11px] text-fg backdrop-blur">
            <span className="mono">{hoverInfo}</span>
          </div>
        )}
        {timelineQ.isLoading && !tl && (
          <div className="space-y-2 p-3"><Skeleton className="h-8 w-full" /><Skeleton className="h-8 w-full" /><Skeleton className="h-8 w-full" /></div>
        )}
      </Card>

      {/* Playhead state */}
      <div className="grid gap-4 xl:grid-cols-[1fr_400px]">
        <div className="space-y-4">
          <Card>
            <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/70 px-3.5 py-2.5">
              <h3 className="text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">State at playhead · <span className="mono normal-case tracking-normal text-fg">{formatDateTime(playhead)}</span></h3>
              {snap && (
                <span className="text-[10px] text-muted">
                  {snap.has_data && snap.sample ? `sample ${formatClock(snap.sample.ts)} · process snapshot ${snap.process_snapshot_ts ? formatClock(snap.process_snapshot_ts) : 'none'}` : 'no observation at or before playhead'}
                </span>
              )}
            </div>
            <CardContent>
              {snapshotQ.isLoading && !snap && <div className="grid gap-2 sm:grid-cols-3"><Skeleton className="h-14" /><Skeleton className="h-14" /><Skeleton className="h-14" /></div>}
              {snap && !snap.has_data && (
                <div className="rounded border border-dashed border-border bg-bg-2/50 p-4 text-xs text-muted">
                  No recorded sample exists at or before this timestamp. BlackBox never fabricates values between snapshots — select a later time inside a recorded interval.
                </div>
              )}
              {snap && snap.has_data && sample && (
                <>
                  <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-3 lg:grid-cols-4">
                    {[
                      { label: 'CPU', v: formatPct(sample.cpu_pct), s: `user ${sample.cpu_user.toFixed(1)}% · sys ${sample.cpu_system.toFixed(1)}% · iowait ${sample.cpu_iowait.toFixed(1)}%` },
                      { label: 'Memory', v: formatPct(sample.mem_total ? (100 * (sample.mem_total - sample.mem_available)) / sample.mem_total : 0), s: `${formatBytes(sample.mem_used)} / ${formatBytes(sample.mem_total)}` },
                      { label: 'Swap', v: sample.swap_total ? formatPct((100 * (sample.swap_total - sample.swap_free)) / sample.swap_total) : 'n/a', s: sample.swap_total ? `${formatBytes(sample.swap_total - sample.swap_free)} / ${formatBytes(sample.swap_total)}` : 'not configured' },
                      { label: 'Disk', v: formatPct(sample.disk_used_pct), s: `${formatBytes(sample.disk_free_bytes)} free` },
                      { label: 'Load', v: sample.load1.toFixed(2), s: `5m ${sample.load5.toFixed(2)} · 15m ${sample.load15.toFixed(2)}` },
                      { label: 'Disk I/O', v: formatBps(sample.disk_write_bps), s: `${sample.disk_iops.toFixed(0)} IOPS · ${sample.disk_latency_ms.toFixed(2)}ms` },
                      { label: 'Network', v: `${formatBps(sample.net_rx_bps)} in`, s: `${formatBps(sample.net_tx_bps)} out` },
                      { label: 'Temperature', v: sample.temp_c != null ? `${sample.temp_c.toFixed(1)}°C` : 'unavailable', s: sample.temp_c != null ? 'max sensor' : 'no readable sensor' },
                      { label: 'Processes', v: String(sample.proc_count), s: `uptime ${formatUptime(sample.uptime_sec)}` },
                      { label: 'Pressure', v: `CPU ${sample.pressure_cpu.toFixed(1)}`, s: `mem ${sample.pressure_mem.toFixed(1)} · io ${sample.pressure_io.toFixed(1)}` },
                      { label: 'Uptime', v: formatUptime(sample.uptime_sec), s: `boot ${sample.boot_id?.slice(0, 8) || '—'}` },
                      { label: 'Conntrack', v: sample.conntrack ? String(sample.conntrack) : 'n/a', s: 'tracked connections' },
                    ].map((m) => (
                      <div key={m.label} className="rounded border border-border bg-bg-2 p-2">
                        <div className="text-[10px] uppercase tracking-wide text-muted">{m.label}</div>
                        <div className="mono mt-0.5 text-sm font-semibold text-fg">{m.v}</div>
                        <div className="mt-0.5 truncate text-[10px] text-muted">{m.s}</div>
                      </div>
                    ))}
                  </div>
                  <div className="mt-3 text-[10px] text-muted">
                    System: {host?.os || 'Unknown OS'} · kernel {host?.kernel || '—'} · {host?.arch || '—'} · {host?.cpu_model || 'CPU unknown'} · {host?.cores || '—'} cores.
                    {(snap.gaps?.length ?? 0) > 0 && <span className="text-warn"> · {snap.gaps.length} recording gap(s) near this time.</span>}
                  </div>
                </>
              )}
            </CardContent>
          </Card>

          <div className="grid gap-4 lg:grid-cols-2">
            <Card>
              <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Process rankings at playhead</div>
              <CardContent className="p-0">
                {snap?.processes?.length ? (
                  <div className="max-h-[260px] overflow-auto">
                    <table className="w-full text-[11px]">
                      <thead className="sticky top-0 bg-panel text-[10px] uppercase text-muted"><tr><th className="px-3 py-1.5 text-left">Process</th><th className="px-2 py-1.5 text-right">CPU</th><th className="px-2 py-1.5 text-right">RSS</th><th className="px-3 py-1.5 text-left">Container/Service</th></tr></thead>
                      <tbody>
                        {[...snap.processes].sort((a, b) => b.rss_bytes - a.rss_bytes).slice(0, 12).map((p) => (
                          <tr key={`${p.pid}-${p.start_ticks}`} className="border-t border-border/40">
                            <td className="px-3 py-1"><span className="text-fg">{p.name}</span> <span className="mono text-muted">#{p.pid}</span><span className="ml-1 text-[9px] text-muted">ppid {p.ppid}</span></td>
                            <td className="px-2 py-1 text-right mono">{p.cpu_pct.toFixed(1)}%</td>
                            <td className="px-2 py-1 text-right mono">{formatBytes(p.rss_bytes)}</td>
                            <td className="px-3 py-1 truncate text-muted">{p.container_id || p.service || '—'}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                ) : (
                  <div className="px-3.5 py-6 text-center text-xs text-muted">{snap?.process_snapshot_ts ? 'No processes in nearest snapshot.' : 'No process snapshot recorded at or before this time. Snapshots are captured every 15s; BlackBox does not fabricate process activity.'}</div>
                )}
                {snap?.process_snapshot_ts ? <div className="border-t border-border/50 px-3 py-1.5 text-[10px] text-muted">Nearest process snapshot: {formatClock(snap.process_snapshot_ts, true)}</div> : null}
              </CardContent>
            </Card>

            <Card>
              <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Containers & services at playhead</div>
              <CardContent className="space-y-3">
                {snap?.containers?.length ? (
                  <div className="max-h-[150px] space-y-1.5 overflow-auto">
                    {snap.containers.map((c) => (
                      <div key={c.container_id} className="flex items-center justify-between gap-2 rounded border border-border bg-bg-2 px-2 py-1.5 text-[11px]">
                        <div className="flex min-w-0 items-center gap-2">
                          <StatusDot status={c.health === 'unhealthy' ? 'unhealthy' : c.state === 'running' ? 'running' : 'exited'} />
                          <span className="truncate text-fg">{c.name}</span>
                          <span className="truncate text-[10px] text-muted">{c.image}</span>
                        </div>
                        <div className="flex shrink-0 items-center gap-2 text-[10px]">
                          <span className="text-muted">{c.state}{c.health ? ` · ${c.health}` : ''}</span>
                          <span className="mono text-fg">{formatPct(c.cpu_pct)} · {formatBytes(c.mem_bytes)}</span>
                          {c.restart_count > 0 && <span className="rounded bg-warn/15 px-1 text-warn">{c.restart_count} restarts</span>}
                        </div>
                      </div>
                    ))}
                  </div>
                ) : <div className="text-xs text-muted">No container snapshots at or near this time. Docker monitoring is optional.</div>}
                {snap?.services?.length ? (
                  <div className="space-y-1.5">
                    {snap.services.map((sv) => (
                      <div key={sv.check.id} className="flex items-center justify-between gap-2 rounded border border-border bg-bg-2 px-2 py-1.5 text-[11px]">
                        <div className="flex min-w-0 items-center gap-2">
                          <StatusDot status={!sv.has_result ? 'pending' : sv.ok ? 'up' : 'down'} />
                          <span className="truncate text-fg">{sv.check.name}</span>
                          <span className="truncate text-[10px] text-muted">{sv.check.kind}</span>
                        </div>
                        <span className={cn('shrink-0 text-[10px]', !sv.has_result ? 'text-muted' : sv.ok ? 'text-healthy' : 'text-critical')}>
                          {!sv.has_result ? 'no data' : sv.ok ? `up · ${sv.latency_ms?.toFixed(0)}ms` : sv.error || 'down'}
                        </span>
                      </div>
                    ))}
                  </div>
                ) : <div className="text-xs text-muted">No service checks configured for this host.</div>}
              </CardContent>
            </Card>
          </div>

          <Card>
            <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Relevant logs near playhead (±60s)</div>
            <CardContent className="p-0">
              {snap?.logs?.length ? (
                <div className="max-h-[220px] divide-y divide-border/40 overflow-auto">
                  {snap.logs.map((l) => (
                    <div key={l.id} className="flex gap-2 px-3 py-1.5 text-[11px]">
                      <span className="mono shrink-0 text-muted">{formatTimeOnly(l.ts)}</span>
                      <SeverityBadge severity={l.severity} compact />
                      <span className="shrink-0 text-muted">{l.source}</span>
                      <span className="min-w-0 flex-1 break-all mono text-[10px] text-fg">{l.message}</span>
                    </div>
                  ))}
                </div>
              ) : (
                <div className="px-3.5 py-5 text-center text-xs text-muted">No log entries within ±60 seconds of the playhead. Log ingestion is opt-in.</div>
              )}
            </CardContent>
          </Card>
        </div>

        {/* Right column: incidents, annotations, compare */}
        <div className="space-y-4">
          <Card>
            <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Active incidents at playhead ({snap?.incidents?.length ?? 0})</div>
            <CardContent className="space-y-2">
              {snap?.incidents?.length ? snap.incidents.map((inc) => (
                <div key={inc.id} className="rounded border border-border bg-bg-2 p-2.5">
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0">
                      <div className="truncate text-xs font-medium text-fg">{inc.title}</div>
                      <div className="mt-0.5 text-[10px] text-muted">{inc.category} · {inc.status} · confidence {inc.confidence}%</div>
                    </div>
                    <SeverityBadge severity={inc.severity} />
                  </div>
                  {inc.causes && inc.causes.length > 0 && (
                    <div className="mt-1.5 space-y-1">
                      {inc.causes.slice(0, 2).map((c) => (
                        <div key={c.label} className="text-[10px] leading-snug text-muted"><span className="text-fg">{c.label}</span> — {c.relation}, {c.confidence}%</div>
                      ))}
                    </div>
                  )}
                  <div className="mt-2 flex flex-wrap gap-1.5">
                    <a href={`/incidents?id=${inc.id}`} className="text-[10px] text-brand-2 hover:underline">Open incident evidence →</a>
                    <button type="button" onClick={() => downloadFile(`/api/v1/incidents/${inc.id}/report?format=pdf`, `blackbox-incident-${inc.id}.pdf`).catch(() => {})} className="inline-flex items-center gap-1 text-[10px] text-muted hover:text-fg"><FileDown size={10} /> Export PDF</button>
                    <button type="button" onClick={() => downloadFile(`/api/v1/incidents/${inc.id}/report?format=html`, `blackbox-incident-${inc.id}.html`).catch(() => {})} className="text-[10px] text-muted hover:text-fg">HTML</button>
                  </div>
                </div>
              )) : <div className="py-2 text-center text-xs text-muted">No incident was active at this timestamp.</div>}
            </CardContent>
          </Card>

          <Card>
            <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Bookmarks & annotations ({annotations.length})</div>
            <CardContent className="space-y-1.5">
              {annotations.length === 0 && <div className="py-2 text-center text-xs text-muted">No bookmarks or annotations in this view. Use “Bookmark / annotation” to add one at the playhead.</div>}
              {annotations.map((a) => (
                <div key={a.id} className="flex items-start justify-between gap-2 rounded border border-border bg-bg-2 px-2 py-1.5">
                  <button type="button" onClick={() => jumpTo(a.ts)} className="min-w-0 flex-1 text-left">
                    <div className="flex items-center gap-1.5 text-[11px] text-fg"><Bookmark size={11} className="text-brand-2" /> {a.label}</div>
                    {a.note && <div className="mt-0.5 line-clamp-2 text-[10px] text-muted">{a.note}</div>}
                    <div className="mt-0.5 text-[10px] text-muted">{formatDateTime(a.ts)} · {a.kind} · {a.created_by || 'system'}</div>
                  </button>
                  <button type="button" aria-label="Delete annotation" onClick={async () => { try { await fetch(`/api/v1/hosts/${hostId}/annotations/${a.id}`, { method: 'DELETE', headers: { 'X-CSRF-Token': (await import('@/lib/api')).getCsrfToken() }, credentials: 'same-origin' }); timelineQ.refetch() } catch { /* ignore */ } }} className="text-muted hover:text-critical"><X size={12} /></button>
                </div>
              ))}
            </CardContent>
          </Card>

          {compareEnabled && snap && compareSnapQ.data && (
            <Card>
              <div className="border-b border-border/70 px-3.5 py-2.5 text-[12px] font-semibold uppercase tracking-[0.06em] text-muted">Before / after comparison</div>
              <CardContent className="space-y-2 text-[11px]">
                <div className="text-[10px] text-muted">
                  A: {formatDateTime(playhead)} · {host?.display_name || host?.hostname}
                  <br />
                  B: {formatDateTime(compareAt)} · {hosts.find((h) => h.id === compareHostId)?.display_name || hosts.find((h) => h.id === compareHostId)?.hostname || '—'}
                </div>
                {[
                  { label: 'CPU %', a: sample?.cpu_pct, b: compareSnapQ.data.sample?.cpu_pct, fmt: (v: number) => `${v.toFixed(1)}%` },
                  { label: 'Memory %', a: sample && sample.mem_total ? (100 * (sample.mem_total - sample.mem_available)) / sample.mem_total : undefined, b: compareSnapQ.data.sample && compareSnapQ.data.sample.mem_total ? (100 * (compareSnapQ.data.sample.mem_total - compareSnapQ.data.sample.mem_available)) / compareSnapQ.data.sample.mem_total : undefined, fmt: (v: number) => `${v.toFixed(1)}%` },
                  { label: 'Disk %', a: sample?.disk_used_pct, b: compareSnapQ.data.sample?.disk_used_pct, fmt: (v: number) => `${v.toFixed(1)}%` },
                  { label: 'Processes', a: sample?.proc_count, b: compareSnapQ.data.sample?.proc_count, fmt: (v: number) => String(v) },
                ].map((row) => (
                  <div key={row.label} className="grid grid-cols-3 items-center gap-2">
                    <span className="text-muted">{row.label}</span>
                    <span className="mono text-fg">{row.a !== undefined ? row.fmt(row.a) : '—'}</span>
                    <span className="mono text-brand-2">{row.b !== undefined ? row.fmt(row.b) : '—'}</span>
                  </div>
                ))}
                <div className="border-t border-border/60 pt-1.5 text-[10px] text-muted">
                  Incidents: A {snap.incidents.length} · B {compareSnapQ.data.incidents.length}
                </div>
              </CardContent>
            </Card>
          )}
        </div>
      </div>

      {/* Keyboard hints */}
      <div className="flex flex-wrap gap-x-4 gap-y-1 text-[10px] text-muted">
        <span><kbd className="mono rounded border border-border px-1">Space</kbd> play/pause</span>
        <span><kbd className="mono rounded border border-border px-1">←</kbd>/<kbd className="mono rounded border border-border px-1">→</kbd> step (Shift = larger)</span>
        <span><kbd className="mono rounded border border-border px-1">[</kbd>/<kbd className="mono rounded border border-border px-1">]</kbd> previous/next event</span>
        <span><kbd className="mono rounded border border-border px-1">,</kbd>/<kbd className="mono rounded border border-border px-1">.</kbd> previous/next incident</span>
        <span><kbd className="mono rounded border border-border px-1">+</kbd>/<kbd className="mono rounded border border-border px-1">-</kbd> zoom</span>
        <span>Mouse wheel zooms · click scrubs · drag selects a range · <kbd className="mono rounded border border-border px-1">Esc</kbd> clears selection</span>
      </div>

      {/* Jump modal */}
      <Modal
        open={jumpOpen}
        onClose={() => setJumpOpen(false)}
        title="Jump to timestamp"
        footer={
          <>
            <Button variant="ghost" onClick={() => setJumpOpen(false)}>Cancel</Button>
            <Button onClick={() => { const ms = localInputToMs(jumpVal); if (ms) jumpTo(ms); setJumpOpen(false) }}>Jump</Button>
          </>
        }
      >
        <Field label="Timestamp (local time)" hint="The playhead moves to this timestamp and the view is adjusted if needed.">
          <Input type="datetime-local" step={1} value={jumpVal} onChange={(e) => setJumpVal(e.target.value)} />
        </Field>
      </Modal>

      {/* Annotation modal */}
      <Modal
        open={annotOpen}
        onClose={() => setAnnotOpen(false)}
        title="Add bookmark or annotation"
        footer={
          <>
            <Button variant="ghost" onClick={() => setAnnotOpen(false)}>Cancel</Button>
            <Button onClick={saveAnnot} disabled={!annotLabel.trim()}>{annotSaved ? 'Saved ✓' : 'Save'}</Button>
          </>
        }
      >
        <div className="space-y-3">
          <div className="rounded border border-border bg-bg-2 px-3 py-2 text-[11px] text-muted">
            Timestamp: <span className="mono text-fg">{formatDateTime(playhead)}</span>
          </div>
          <Field label="Kind">
            <Select value={annotKind} onChange={(e) => setAnnotKind(e.target.value as any)}>
              <option value="bookmark">Bookmark</option>
              <option value="annotation">Named annotation</option>
            </Select>
          </Field>
          <Field label="Label">
            <Input value={annotLabel} onChange={(e) => setAnnotLabel(e.target.value)} placeholder="e.g. Backup started / Deployment window" maxLength={120} />
          </Field>
          <Field label="Note (optional)">
            <Input value={annotNote} onChange={(e) => setAnnotNote(e.target.value)} placeholder="Context for future investigators" maxLength={500} />
          </Field>
        </div>
      </Modal>

      {/* Investigate modal */}
      <Modal
        open={!!investigateRange}
        onClose={() => setInvestigateRange(null)}
        title="Investigation summary"
        wide
        footer={<Button onClick={() => setInvestigateRange(null)}>Close</Button>}
      >
        {investigateRange && (
          <div className="space-y-3">
            <div className="rounded border border-border bg-bg-2 px-3 py-2 text-[11px] text-muted">
              Interval: <span className="mono text-fg">{formatDateTime(investigateRange.from)} → {formatDateTime(investigateRange.to)}</span> ({formatDuration(investigateRange.to - investigateRange.from)})
            </div>
            {investigating.isLoading && <div className="space-y-2"><Skeleton className="h-6 w-full" /><Skeleton className="h-16 w-full" /></div>}
            {investigating.error && <div className="text-xs text-critical">{(investigating.error as any)?.message || 'Investigation failed'}</div>}
            {investigating.data && (
              <>
                <ul className="space-y-1.5 text-xs leading-relaxed text-fg">
                  {investigating.data.summary?.map((line: string, i: number) => (
                    <li key={i} className="flex gap-2"><span className="mt-1.5 h-1 w-1 shrink-0 rounded-full bg-brand" /><span>{line}</span></li>
                  ))}
                </ul>
                {investigating.data.incidents?.length > 0 && (
                  <div className="space-y-2 border-t border-border pt-3">
                    <div className="text-[10px] font-semibold uppercase tracking-wider text-muted">Incidents in interval</div>
                    {investigating.data.incidents.map((inc: Incident) => (
                      <div key={inc.id} className="flex flex-wrap items-center justify-between gap-2 rounded border border-border bg-bg-2 px-2.5 py-2 text-xs">
                        <div className="flex min-w-0 items-center gap-2"><SeverityBadge severity={inc.severity} /><span className="truncate">{inc.title}</span></div>
                        <div className="flex items-center gap-2 text-[10px]">
                          <a href={`/incidents?id=${inc.id}`} className="text-brand-2 hover:underline">Evidence →</a>
                          <button onClick={() => downloadFile(`/api/v1/incidents/${inc.id}/report?format=pdf`, `blackbox-incident-${inc.id}.pdf`).catch(() => {})} className="text-muted hover:text-fg">PDF</button>
                          <button onClick={() => downloadFile(`/api/v1/incidents/${inc.id}/report?format=json`, `blackbox-incident-${inc.id}.json`).catch(() => {})} className="text-muted hover:text-fg">JSON</button>
                        </div>
                      </div>
                    ))}
                  </div>
                )}
                <div className="rounded border border-border bg-bg-2 px-3 py-2 text-[10px] leading-relaxed text-muted">{investigating.data.note}</div>
              </>
            )}
          </div>
        )}
      </Modal>
    </div>
  )
}
