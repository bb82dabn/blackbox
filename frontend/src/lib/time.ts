export type TimeMode = 'live' | 'paused' | 'historical' | 'replay' | 'comparison'

export interface RangePreset {
  key: string
  label: string
  ms: number
}

export const RANGE_PRESETS: RangePreset[] = [
  { key: '5m', label: 'Last 5 minutes', ms: 5 * 60_000 },
  { key: '15m', label: 'Last 15 minutes', ms: 15 * 60_000 },
  { key: '30m', label: 'Last 30 minutes', ms: 30 * 60_000 },
  { key: '1h', label: 'Last hour', ms: 60 * 60_000 },
  { key: '6h', label: 'Last 6 hours', ms: 6 * 60 * 60_000 },
  { key: '12h', label: 'Last 12 hours', ms: 12 * 60 * 60_000 },
  { key: '24h', label: 'Last 24 hours', ms: 24 * 60 * 60_000 },
  { key: '3d', label: 'Last 3 days', ms: 3 * 24 * 60 * 60_000 },
  { key: '7d', label: 'Last 7 days', ms: 7 * 24 * 60 * 60_000 },
  { key: '30d', label: 'Last 30 days', ms: 30 * 24 * 60 * 60_000 },
  { key: '90d', label: 'Last 90 days', ms: 90 * 24 * 60 * 60_000 },
]

export function presetMs(key: string): number {
  if (key.startsWith('custom:')) {
    const raw = Number(key.split(':')[1])
    return Number.isFinite(raw) && raw > 0 ? raw : 60 * 60_000
  }
  return RANGE_PRESETS.find((p) => p.key === key)?.ms ?? 60 * 60_000
}

export const REPLAY_SPEEDS = [0.25, 0.5, 1, 2, 5, 10, 30, 60, 300]

export function formatClock(ms: number, withDate = false): string {
  if (!ms) return '—'
  const d = new Date(ms)
  if (Number.isNaN(d.getTime())) return '—'
  const time = d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false })
  if (!withDate) return time
  return `${d.toLocaleDateString(undefined, { month: 'short', day: '2-digit' })} ${time}`
}

export function formatDateTime(ms: number): string {
  if (!ms) return '—'
  const d = new Date(ms)
  if (Number.isNaN(d.getTime())) return '—'
  return d.toLocaleString(undefined, {
    year: 'numeric',
    month: 'short',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
  })
}

export function formatTimeOnly(ms: number): string {
  if (!ms) return '—'
  return new Date(ms).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false })
}

export function formatShortDate(ms: number): string {
  if (!ms) return '—'
  return new Date(ms).toLocaleString(undefined, { month: 'short', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false })
}

export function formatRelative(ms: number, now: number): string {
  if (!ms) return '—'
  const diff = Math.max(0, now - ms)
  if (diff < 5_000) return 'just now'
  if (diff < 60_000) return `${Math.floor(diff / 1000)}s ago`
  if (diff < 3_600_000) return `${Math.floor(diff / 60_000)}m ago`
  if (diff < 86_400_000) return `${Math.floor(diff / 3_600_000)}h ago`
  return `${Math.floor(diff / 86_400_000)}d ago`
}

export function formatAge(ms: number): string {
  if (ms < 1000) return '0s'
  if (ms < 60_000) return `${Math.floor(ms / 1000)}s`
  if (ms < 3_600_000) return `${Math.floor(ms / 60_000)}m ${Math.floor((ms % 60_000) / 1000)}s`
  return `${Math.floor(ms / 3_600_000)}h ${Math.floor((ms % 3_600_000) / 60_000)}m`
}

// Convert a local datetime-local input value to UTC epoch ms. Date parsing of
// "YYYY-MM-DDTHH:mm" uses the browser's local timezone, including DST rules.
export function localInputToMs(value: string): number {
  if (!value) return 0
  const t = new Date(value).getTime()
  return Number.isFinite(t) ? t : 0
}

// Convert UTC epoch ms to a value suitable for <input type="datetime-local">
// in the browser's local timezone.
export function msToLocalInput(ms: number): string {
  if (!ms) return ''
  const d = new Date(ms)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

export function tickLabel(ms: number, spanMs: number): string {
  const d = new Date(ms)
  if (spanMs > 3 * 24 * 3600_000) {
    return d.toLocaleDateString(undefined, { month: 'short', day: '2-digit' })
  }
  if (spanMs > 12 * 3600_000) {
    return d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit', hour12: false })
  }
  return d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false })
}
