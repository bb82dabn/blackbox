import { useMemo } from 'react'
import { presetMs } from '@/lib/time'
import { useAppStore } from '@/store/app'
import type { TimeMode } from '@/store/app'

export interface TimeWindow {
  mode: TimeMode
  live: boolean
  from: number
  to: number
  at: number
  anchor: number
  now: number
  rangeMs: number
  rangeKey: string
  compareEnabled: boolean
  compareHostId: string
  compareAt: number
  replaySpeed: number
  playing: boolean
  replayEnd: number
}

export function useTimeWindow(): TimeWindow {
  const mode = useAppStore((s) => s.mode)
  const rangeKey = useAppStore((s) => s.rangeKey)
  const frozenFrom = useAppStore((s) => s.frozenFrom)
  const frozenTo = useAppStore((s) => s.frozenTo)
  const anchor = useAppStore((s) => s.anchor)
  const now = useAppStore((s) => s.now)
  const compareEnabled = useAppStore((s) => s.compareEnabled)
  const compareHostId = useAppStore((s) => s.compareHostId)
  const compareAt = useAppStore((s) => s.compareAt)
  const replaySpeed = useAppStore((s) => s.replaySpeed)
  const playing = useAppStore((s) => s.playing)
  const replayEnd = useAppStore((s) => s.replayEnd)

  return useMemo(() => {
    const rangeMs = presetMs(rangeKey)
    if (mode === 'live') {
      return {
        mode, live: true, from: now - rangeMs, to: now, at: 0, anchor: 0, now, rangeMs, rangeKey,
        compareEnabled, compareHostId, compareAt, replaySpeed, playing, replayEnd,
      }
    }
    if (mode === 'paused') {
      return {
        mode, live: false, from: frozenFrom, to: frozenTo, at: frozenTo, anchor: frozenTo, now, rangeMs, rangeKey,
        compareEnabled, compareHostId, compareAt, replaySpeed, playing, replayEnd,
      }
    }
    // historical, replay, comparison
    const a = anchor || now
    return {
      mode, live: false, from: a - rangeMs, to: a, at: a, anchor: a, now, rangeMs, rangeKey,
      compareEnabled, compareHostId, compareAt, replaySpeed, playing, replayEnd,
    }
  }, [mode, rangeKey, frozenFrom, frozenTo, anchor, now, compareEnabled, compareHostId, compareAt, replaySpeed, playing, replayEnd])
}

// timeQuery returns query params for time-aware endpoints.
export function timeQuery(w: TimeWindow, extra: Record<string, string | number | undefined> = {}) {
  const params: Record<string, string | number | undefined> = { from: w.from, to: w.to, ...extra }
  if (w.at) params.at = w.at
  return params
}
