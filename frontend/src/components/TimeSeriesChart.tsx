import { useEffect, useRef } from 'react'
import uPlot from 'uplot'
import 'uplot/dist/uPlot.min.css'
import { formatClock, tickLabel } from '@/lib/time'
import { cn } from '@/lib/utils'

export interface ChartSeries {
  label: string
  color: string
  values: (number | null)[]
  fill?: boolean
  width?: number
}

interface Props {
  x: number[] // epoch ms
  series: ChartSeries[]
  height?: number
  yLabel?: string
  yMax?: number
  yMin?: number
  syncKey?: string
  tooltipValue?: (v: number, label: string) => string
  className?: string
  showLegend?: boolean
  onCursor?: (tsMs: number | null) => void
}

let syncCounter = 0

export function TimeSeriesChart({
  x, series, height = 160, yLabel, yMax, yMin, syncKey, tooltipValue, className, showLegend = false, onCursor,
}: Props) {
  const wrapRef = useRef<HTMLDivElement>(null)
  const plotRef = useRef<uPlot | null>(null)
  const fmtRef = useRef(tooltipValue)
  fmtRef.current = tooltipValue
  const onCursorRef = useRef(onCursor)
  onCursorRef.current = onCursor
  const syncIdRef = useRef<string>(syncKey || `bb-single-${++syncCounter}`)
  if (syncKey) syncIdRef.current = syncKey

  useEffect(() => {
    const el = wrapRef.current
    if (!el) return
    if (x.length === 0 || series.length === 0) {
      if (plotRef.current) { plotRef.current.destroy(); plotRef.current = null }
      return
    }
    // uPlot time scale uses seconds.
    const xs = x.map((t) => t / 1000)
    const data: uPlot.AlignedData = [xs, ...series.map((s) => s.values.map((v) => (v === null || !Number.isFinite(v) ? null : v)))]
    const width = Math.max(120, el.clientWidth || 600)
    const syncKeyVal = syncIdRef.current
    if (syncKey) {
      try { uPlot.sync(syncKeyVal) } catch { /* already registered */ }
    }
    const spanMs = (x[x.length - 1] - x[0]) || 60_000
    const opts: uPlot.Options = {
      width,
      height,
      pxAlign: false,
      legend: { show: showLegend, live: true },
      cursor: {
        drag: { x: true, y: false, setScale: false },
        points: { show: false },
        ...(syncKey ? { sync: { key: syncKeyVal } } : {}),
      },
      scales: {
        x: { time: true },
        y: {
          auto: yMax === undefined,
          range: (_u, min, max) => {
            const lo = yMin !== undefined ? yMin : Math.min(0, min)
            const hi = yMax !== undefined ? yMax : Math.max(max * 1.12, lo + 1)
            return [lo, hi]
          },
        },
      },
      axes: [
        {
          stroke: 'rgba(148,163,184,0.55)',
          grid: { stroke: 'rgba(38,48,60,0.55)', width: 1 },
          ticks: { stroke: 'rgba(38,48,60,0.7)', width: 1, size: 4 },
          font: '11px JetBrains Mono, monospace',
          values: (_u, vals) => vals.map((v) => tickLabel(v * 1000, spanMs)),
          space: 70,
        },
        {
          stroke: 'rgba(148,163,184,0.55)',
          grid: { stroke: 'rgba(38,48,60,0.55)', width: 1 },
          ticks: { stroke: 'rgba(38,48,60,0.7)', width: 1, size: 4 },
          font: '11px JetBrains Mono, monospace',
          size: 52,
          label: yLabel,
          labelSize: yLabel ? 14 : 0,
          labelFont: '10px Inter, sans-serif',
        },
      ],
      series: [
        { label: 'Time', value: (_u, v) => (v == null ? '—' : formatClock(v * 1000, true)) },
        ...series.map((s) => ({
          label: s.label,
          stroke: s.color,
          width: s.width ?? 1.6,
          fill: s.fill === false ? undefined : s.color + '18',
          spanGaps: false,
          points: { show: false },
          value: (_u: uPlot, v: number | null) => {
            if (v == null) return '—'
            const f = fmtRef.current
            return f ? f(v, s.label) : v.toFixed(2)
          },
        })),
      ],
      hooks: {
        setCursor: [
          (u) => {
            const idx = u.cursor.idx
            const cb = onCursorRef.current
            if (!cb) return
            if (idx == null) cb(null)
            else cb(x[idx])
          },
        ],
      },
    }
    try {
      plotRef.current?.destroy()
    } catch { /* ignore */ }
    const plot = new uPlot(opts, data, el)
    plotRef.current = plot
    const ro = new ResizeObserver(() => {
      if (!wrapRef.current) return
      const w = Math.max(120, wrapRef.current.clientWidth)
      if (plot.width !== w) plot.setSize({ width: w, height })
    })
    ro.observe(el)
    return () => {
      ro.disconnect()
      try { plot.destroy() } catch { /* ignore */ }
      if (plotRef.current === plot) plotRef.current = null
    }
  }, [x, series, height, yLabel, yMax, yMin, syncKey, showLegend])

  return (
    <div className={cn('relative w-full', className)}>
      <div ref={wrapRef} className="w-full" style={{ minHeight: height }} role="img" aria-label={series.map((s) => s.label).join(', ') + ' time series chart'} />
      {x.length === 0 && (
        <div className="flex items-center justify-center text-[11px] text-muted" style={{ height }}>No recorded data in this range</div>
      )}
    </div>
  )
}
