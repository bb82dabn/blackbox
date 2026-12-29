import { describe, expect, it, beforeAll, afterAll } from 'vitest'
import {
  RANGE_PRESETS, presetMs, localInputToMs, msToLocalInput, formatRelative, formatShortDate, tickLabel,
} from './time'
import { formatBytes, formatBps, formatPct, formatUptime, severityBg, formatDuration } from './utils'

describe('time utilities', () => {
  it('exposes all required range presets', () => {
    const keys = RANGE_PRESETS.map((p) => p.key)
    expect(keys).toEqual(['5m', '15m', '30m', '1h', '6h', '12h', '24h', '3d', '7d', '30d', '90d'])
    expect(presetMs('5m')).toBe(5 * 60_000)
    expect(presetMs('90d')).toBe(90 * 24 * 3600_000)
    expect(presetMs('custom:12345')).toBe(12345)
    expect(presetMs('unknown')).toBe(3600_000)
  })

  it('round-trips local datetime inputs to epoch ms (including seconds)', () => {
    const ms = new Date(2026, 5, 15, 14, 33, 27).getTime()
    const input = msToLocalInput(ms)
    expect(input).toBe('2026-06-15T14:33:27')
    expect(localInputToMs(input)).toBe(ms)
    expect(localInputToMs('')).toBe(0)
  })

  it('formats durations and relative times', () => {
    expect(formatDuration(0)).toBe('0s')
    expect(formatDuration(65_000)).toBe('1m 5s')
    expect(formatDuration(3 * 3600_000 + 5 * 60_000)).toBe('3h 5m')
    expect(formatDuration(2 * 86_400_000 + 3600_000)).toBe('2d 1h')
    const now = 1_800_000_000_000
    expect(formatRelative(now - 4_000, now)).toBe('just now')
    expect(formatRelative(now - 42_000, now)).toBe('42s ago')
    expect(formatRelative(now - 5 * 60_000, now)).toBe('5m ago')
    expect(formatShortDate(0)).toBe('—')
    expect(tickLabel(now, 60_000)).toMatch(/\d/)
  })
})

describe('timezone and DST conversions', () => {
  const originalTZ = process.env.TZ
  beforeAll(() => {
    process.env.TZ = 'America/New_York'
  })
  afterAll(() => {
    process.env.TZ = originalTZ || 'UTC'
  })

  it('handles spring-forward and fall-back wall-clock transitions', () => {
    // Spring forward 2026-03-08: 02:00 EST -> 03:00 EDT.
    const before = new Date(2026, 2, 8, 1, 30)
    const after = new Date(2026, 2, 8, 3, 30)
    expect(before.toISOString()).toBe('2026-03-08T06:30:00.000Z')
    expect(after.toISOString()).toBe('2026-03-08T07:30:00.000Z')
    // The wall-clock difference is 2h but the elapsed time is 1h.
    expect(after.getTime() - before.getTime()).toBe(60 * 60_000)
    expect(localInputToMs('2026-03-08T01:30:00')).toBe(before.getTime())
    expect(localInputToMs('2026-03-08T03:30:00')).toBe(after.getTime())

    // Fall back 2026-11-01: 02:00 EDT -> 01:00 EST.
    const firstOneThirty = new Date(2026, 10, 1, 0, 30)
    const laterOneThirty = new Date(2026, 10, 1, 2, 30)
    expect(firstOneThirty.toISOString()).toBe('2026-11-01T04:30:00.000Z')
    expect(laterOneThirty.toISOString()).toBe('2026-11-01T07:30:00.000Z')
    expect(laterOneThirty.getTime() - firstOneThirty.getTime()).toBe(3 * 3600_000)
    expect(localInputToMs('2026-11-01T00:30:00')).toBe(firstOneThirty.getTime())
    expect(localInputToMs('2026-11-01T02:30:00')).toBe(laterOneThirty.getTime())
  })

  it('round-trips a UTC epoch through local input across DST', () => {
    for (const iso of ['2026-03-08T06:30:00.000Z', '2026-03-08T07:30:00.000Z', '2026-11-01T04:30:00.000Z', '2026-11-01T07:30:00.000Z']) {
      const ms = Date.parse(iso)
      expect(localInputToMs(msToLocalInput(ms))).toBe(ms)
    }
  })
})

describe('formatting utilities', () => {
  it('formats bytes and rates', () => {
    expect(formatBytes(0)).toBe('0 B')
    expect(formatBytes(1024)).toBe('1.0 KiB')
    expect(formatBytes(1536)).toBe('1.5 KiB')
    expect(formatBytes(5 * 1024 ** 3)).toBe('5.0 GiB')
    expect(formatBps(2048)).toBe('2.0 KiB/s')
    expect(formatPct(42.123)).toBe('42.1%')
    expect(formatUptime(0)).toBe('—')
    expect(formatUptime(90061)).toBe('1d 1h')
  })

  it('assigns color-independent severity classes', () => {
    expect(severityBg('critical')).toContain('text-critical')
    expect(severityBg('warning')).toContain('text-warn')
    expect(severityBg('info')).toContain('text-info')
    expect(severityBg('unknown')).toContain('text-muted')
  })
})
