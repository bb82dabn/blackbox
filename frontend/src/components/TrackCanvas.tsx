import { useEffect, useRef, useState } from 'react'

export interface TrackPoint { ts: number; value: number }
export interface TrackMarker { ts: number; color: string; label?: string; severity?: string }
export interface TrackSpan { start: number; end: number; color: string; label?: string }
export interface TrackGap { start_ts: number; end_ts: number }

interface Props {
  from: number
  to: number
  height: number
  points?: TrackPoint[]
  color?: string
  max?: number
  min?: number
  fill?: boolean
  markers?: TrackMarker[]
  spans?: TrackSpan[]
  bars?: TrackPoint[]
  gaps?: TrackGap[]
  hoverTs?: number | null
  emptyLabel?: string
  className?: string
}

function rgba(hex: string, alpha: number): string {
  const h = hex.replace('#', '')
  const full = h.length === 3 ? h.split('').map((c) => c + c).join('') : h
  const n = parseInt(full, 16)
  if (Number.isNaN(n)) return hex
  const r = (n >> 16) & 255
  const g = (n >> 8) & 255
  const b = n & 255
  return `rgba(${r},${g},${b},${alpha})`
}

export function TrackCanvas({
  from, to, height, points = [], color = '#FF6B21', max, min = 0, fill = true, markers = [], spans = [], bars = [], gaps = [], hoverTs, emptyLabel, className,
}: Props) {
  const wrapRef = useRef<HTMLDivElement>(null)
  const canvasRef = useRef<HTMLCanvasElement>(null)
  const [width, setWidth] = useState(600)

  useEffect(() => {
    const el = wrapRef.current
    if (!el) return
    const ro = new ResizeObserver(() => setWidth(Math.max(120, el.clientWidth)))
    ro.observe(el)
    setWidth(Math.max(120, el.clientWidth))
    return () => ro.disconnect()
  }, [])

  useEffect(() => {
    const canvas = canvasRef.current
    if (!canvas) return
    const dpr = window.devicePixelRatio || 1
    const w = width
    const h = height
    canvas.width = Math.round(w * dpr)
    canvas.height = Math.round(h * dpr)
    canvas.style.width = `${w}px`
    canvas.style.height = `${h}px`
    const ctx = canvas.getContext('2d')
    if (!ctx) return
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
    ctx.clearRect(0, 0, w, h)
    const span = Math.max(1, to - from)
    const xOf = (ts: number) => ((ts - from) / span) * w
    const hasData = points.length > 0 || bars.length > 0 || markers.length > 0 || spans.length > 0 || gaps.length > 0

    // Vertical grid
    ctx.strokeStyle = 'rgba(148,163,184,0.10)'
    ctx.lineWidth = 1
    for (let i = 1; i < 5; i++) {
      const x = Math.round((w / 5) * i) + 0.5
      ctx.beginPath(); ctx.moveTo(x, 0); ctx.lineTo(x, h); ctx.stroke()
    }
    // Baseline
    ctx.strokeStyle = 'rgba(148,163,184,0.18)'
    ctx.beginPath(); ctx.moveTo(0, h - 2); ctx.lineTo(w, h - 2); ctx.stroke()

    // Gaps (recording absence)
    for (const g of gaps) {
      const x1 = Math.max(0, xOf(g.start_ts))
      const x2 = Math.min(w, xOf(g.end_ts))
      if (x2 <= x1) continue
      ctx.fillStyle = 'rgba(240,82,82,0.16)'
      ctx.fillRect(x1, 0, Math.max(1, x2 - x1), h)
      ctx.fillStyle = 'rgba(240,82,82,0.75)'
      ctx.fillRect(x1, 0, Math.max(1, x2 - x1), 2)
      ctx.strokeStyle = 'rgba(240,82,82,0.35)'
      ctx.beginPath(); ctx.moveTo(x1, h); ctx.lineTo(x2, 0); ctx.stroke()
    }

    // Incident / selection spans
    for (const s of spans) {
      const x1 = Math.max(0, xOf(s.start))
      const x2 = Math.min(w, xOf(s.end))
      if (x2 <= x1) continue
      ctx.fillStyle = rgba(s.color, 0.18)
      ctx.fillRect(x1, 0, Math.max(2, x2 - x1), h)
      ctx.fillStyle = s.color
      ctx.fillRect(x1, 0, Math.max(2, x2 - x1), 2)
    }

    // Bars (log density)
    if (bars.length > 0) {
      const maxBar = Math.max(1, ...bars.map((b) => b.value))
      const bw = Math.max(2, Math.min(8, w / Math.max(10, bars.length * 1.4)))
      for (const b of bars) {
        const x = xOf(b.ts)
        const bh = Math.max(1, (b.value / maxBar) * (h - 8))
        ctx.fillStyle = rgba(color, 0.65)
        ctx.fillRect(x - bw / 2, h - 3 - bh, bw, bh)
      }
    }

    // Line/area series
    if (points.length > 0) {
      const values = points.map((p) => p.value)
      const hi = max ?? Math.max(1, ...values) * 1.12
      const lo = min
      const padTop = 4
      const padBottom = 5
      const yOf = (v: number) => padTop + (1 - Math.max(0, Math.min(1, (v - lo) / (hi - lo || 1)))) * (h - padTop - padBottom)
      // Fill
      if (fill) {
        ctx.beginPath()
        const firstX = Math.max(0, Math.min(w, xOf(points[0].ts)))
        ctx.moveTo(firstX, h - 2)
        for (const p of points) {
          const x = xOf(p.ts)
          if (x < -2 || x > w + 2) continue
          ctx.lineTo(x, yOf(p.value))
        }
        const lastX = Math.max(0, Math.min(w, xOf(points[points.length - 1].ts)))
        ctx.lineTo(lastX, h - 2)
        ctx.closePath()
        ctx.fillStyle = rgba(color, 0.12)
        ctx.fill()
      }
      // Line
      ctx.beginPath()
      ctx.strokeStyle = color
      ctx.lineWidth = 1.5
      ctx.lineJoin = 'round'
      let started = false
      for (const p of points) {
        const x = xOf(p.ts)
        if (x < -4 || x > w + 4) continue
        const y = yOf(p.value)
        if (!started) { ctx.moveTo(x, y); started = true } else ctx.lineTo(x, y)
      }
      ctx.stroke()
    }

    // Markers
    for (const m of markers) {
      const x = xOf(m.ts)
      if (x < -2 || x > w + 2) continue
      ctx.fillStyle = m.color
      ctx.fillRect(Math.round(x), Math.max(2, h * 0.35), 2, h - Math.max(2, h * 0.35) - 3)
      ctx.beginPath()
      ctx.arc(Math.round(x) + 1, Math.max(5, h * 0.35), 2.4, 0, Math.PI * 2)
      ctx.fill()
    }

    // Hover crosshair
    if (hoverTs != null && hoverTs >= from && hoverTs <= to) {
      const hx = Math.round(xOf(hoverTs)) + 0.5
      ctx.strokeStyle = 'rgba(243,244,246,0.32)'
      ctx.lineWidth = 1
      ctx.beginPath(); ctx.moveTo(hx, 0); ctx.lineTo(hx, h); ctx.stroke()
    }

    if (!hasData && emptyLabel) {
      ctx.fillStyle = 'rgba(148,163,184,0.65)'
      ctx.font = '11px Inter, sans-serif'
      ctx.textAlign = 'center'
      ctx.fillText(emptyLabel, w / 2, h / 2 + 4)
    }
  }, [from, to, height, points, color, max, min, fill, markers, spans, bars, gaps, hoverTs, width, emptyLabel])

  return (
    <div ref={wrapRef} className={className} style={{ height }}>
      <canvas ref={canvasRef} className="block" aria-hidden="true" />
    </div>
  )
}
