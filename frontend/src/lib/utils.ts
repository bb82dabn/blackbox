import { clsx, type ClassValue } from 'clsx'
import { twMerge } from 'tailwind-merge'

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs))
}

export function formatBytes(bytes: number | undefined | null, digits = 1): string {
  if (bytes === undefined || bytes === null || Number.isNaN(bytes)) return '—'
  if (bytes === 0) return '0 B'
  const neg = bytes < 0
  let v = Math.abs(bytes)
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB']
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${neg ? '-' : ''}${v >= 100 || i === 0 ? v.toFixed(0) : v.toFixed(digits)} ${units[i]}`
}

export function formatBps(bps: number | undefined | null): string {
  if (bps === undefined || bps === null) return '—'
  return `${formatBytes(bps, 1)}/s`
}

export function formatPct(v: number | undefined | null, digits = 1): string {
  if (v === undefined || v === null || Number.isNaN(v)) return '—'
  return `${v.toFixed(digits)}%`
}

export function formatNumber(v: number | undefined | null, digits = 1): string {
  if (v === undefined || v === null || Number.isNaN(v)) return '—'
  if (Math.abs(v) >= 1_000_000) return `${(v / 1_000_000).toFixed(digits)}M`
  if (Math.abs(v) >= 1_000) return `${(v / 1_000).toFixed(digits)}k`
  return v.toFixed(digits)
}

export function formatDuration(ms: number | undefined | null): string {
  if (ms === undefined || ms === null || ms < 0) return '—'
  const s = Math.floor(ms / 1000)
  if (s < 60) return `${s}s`
  const m = Math.floor(s / 60)
  if (m < 60) return `${m}m ${s % 60}s`
  const h = Math.floor(m / 60)
  if (h < 24) return `${h}h ${m % 60}m`
  const d = Math.floor(h / 24)
  return `${d}d ${h % 24}h`
}

export function formatUptime(sec: number | undefined | null): string {
  if (!sec || sec <= 0) return '—'
  return formatDuration(sec * 1000)
}

export function severityColor(sev: string): string {
  switch (sev) {
    case 'emergency':
    case 'critical':
      return 'text-critical'
    case 'warning':
      return 'text-warn'
    case 'notice':
      return 'text-info'
    case 'healthy':
    case 'resolved':
    case 'reporting':
      return 'text-healthy'
    default:
      return 'text-muted'
  }
}

export function severityBg(sev: string): string {
  switch (sev) {
    case 'emergency':
    case 'critical':
      return 'bg-critical/15 text-critical border-critical/40'
    case 'warning':
      return 'bg-warn/15 text-warn border-warn/40'
    case 'notice':
      return 'bg-info/15 text-info border-info/40'
    case 'info':
      return 'bg-info/10 text-info border-info/30'
    case 'healthy':
      return 'bg-healthy/15 text-healthy border-healthy/40'
    default:
      return 'bg-muted/10 text-muted border-border'
  }
}

export function classForMetric(v: number, warn: number, crit: number): string {
  if (v >= crit) return 'text-critical'
  if (v >= warn) return 'text-warn'
  return 'text-fg'
}

export function titleCase(s: string): string {
  return s.replace(/[_-]/g, ' ').replace(/\b\w/g, (c) => c.toUpperCase())
}

export function clamp(v: number, lo: number, hi: number): number {
  return Math.min(hi, Math.max(lo, v))
}
