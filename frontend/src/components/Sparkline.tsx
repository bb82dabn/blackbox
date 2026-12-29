import { useMemo } from 'react'

export function Sparkline({
  data,
  width = 110,
  height = 28,
  color = '#FF6B21',
  max,
  className,
  ariaLabel,
}: {
  data: number[]
  width?: number
  height?: number
  color?: string
  max?: number
  className?: string
  ariaLabel?: string
}) {
  const { path, area, lastPoint } = useMemo(() => {
    const vals = data.filter((v) => Number.isFinite(v))
    if (vals.length === 0) return { path: '', area: '', lastPoint: null as null | { x: number; y: number } }
    const lo = 0
    const hi = max ?? Math.max(1, ...vals) * 1.15
    const pad = 2
    const w = width - pad * 2
    const h = height - pad * 2
    const pts = vals.map((v, i) => {
      const x = vals.length === 1 ? width / 2 : pad + (i / (vals.length - 1)) * w
      const y = pad + h - Math.max(0, Math.min(1, (v - lo) / (hi - lo))) * h
      return [x, y] as const
    })
    let d = `M ${pts[0][0].toFixed(1)} ${pts[0][1].toFixed(1)}`
    for (let i = 1; i < pts.length; i++) d += ` L ${pts[i][0].toFixed(1)} ${pts[i][1].toFixed(1)}`
    const a = `${d} L ${pts[pts.length - 1][0].toFixed(1)} ${(height - pad).toFixed(1)} L ${pts[0][0].toFixed(1)} ${(height - pad).toFixed(1)} Z`
    const lp = pts[pts.length - 1]
    return { path: d, area: a, lastPoint: { x: lp[0], y: lp[1] } }
  }, [data, width, height, max])

  if (!path) {
    return <svg width={width} height={height} className={className} role="img" aria-label={ariaLabel || 'No data available'}><line x1="2" y1={height / 2} x2={width - 2} y2={height / 2} stroke="currentColor" strokeOpacity="0.2" strokeDasharray="2 3" /></svg>
  }
  return (
    <svg width={width} height={height} viewBox={`0 0 ${width} ${height}`} className={className} role="img" aria-label={ariaLabel || 'Sparkline'}>
      <path d={area} fill={color} opacity={0.12} />
      <path d={path} fill="none" stroke={color} strokeWidth={1.5} strokeLinejoin="round" strokeLinecap="round" />
      {lastPoint && <circle cx={lastPoint.x} cy={lastPoint.y} r={2} fill={color} />}
    </svg>
  )
}
