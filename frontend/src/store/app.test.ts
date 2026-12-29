import { beforeEach, describe, expect, it } from 'vitest'
import { useAppStore } from './app'

function reset() {
  useAppStore.setState({
    mode: 'live', rangeKey: '1h', frozenFrom: 0, frozenTo: 0, anchor: 0, replaySpeed: 1, playing: false,
    replayEnd: 0, replayFrom: 0, viewEpoch: 0, now: 1_800_000_000_000, compareEnabled: false, compareHostId: '', compareAt: 0,
    selectedHostId: 'h1', hosts: [] as any[],
  })
}

describe('global time context store', () => {
  beforeEach(reset)

  it('switches LIVE -> PAUSED -> LIVE', () => {
    const s = useAppStore.getState()
    s.pauseLive()
    const paused = useAppStore.getState()
    expect(paused.mode).toBe('paused')
    expect(paused.frozenTo).toBe(1_800_000_000_000)
    expect(paused.frozenTo - paused.frozenFrom).toBe(3600_000)
    paused.returnToLive()
    expect(useAppStore.getState().mode).toBe('live')
    expect(useAppStore.getState().anchor).toBe(0)
  })

  it('selecting a historical timestamp anchors the global context', () => {
    useAppStore.getState().setHistorical(1_790_000_000_000)
    const s = useAppStore.getState()
    expect(s.mode).toBe('historical')
    expect(s.anchor).toBe(1_790_000_000_000)
    expect(s.playing).toBe(false)
  })

  it('setAnchor from live switches to historical in one step', () => {
    useAppStore.getState().setAnchor(1_700_000_000_000, true)
    const s = useAppStore.getState()
    expect(s.mode).toBe('historical')
    expect(s.anchor).toBe(1_700_000_000_000)
  })

  it('applies range presets in live and historical modes', () => {
    useAppStore.getState().setRange('24h')
    expect(useAppStore.getState().rangeKey).toBe('24h')
    useAppStore.getState().setHistorical(1_700_000_000_000)
    useAppStore.getState().setRange('15m')
    const s = useAppStore.getState()
    expect(s.rangeKey).toBe('15m')
    expect(s.anchor).toBe(1_700_000_000_000)
    expect(s.mode).toBe('historical')
  })

  it('custom ranges switch to historical and preserve exact bounds', () => {
    const from = 1_700_000_000_000
    const to = 1_700_000_600_000
    useAppStore.getState().setCustomRange(from, to)
    const s = useAppStore.getState()
    expect(s.mode).toBe('historical')
    expect(s.frozenFrom).toBe(from)
    expect(s.frozenTo).toBe(to)
    expect(s.anchor).toBe(to)
    expect(s.rangeKey).toBe('custom:600000')
  })

  it('replays forward at the selected speed and clamps at replayEnd', () => {
    useAppStore.getState().setNow(1_800_000_000_000)
    useAppStore.getState().startReplay(1_800_000_000_000 - 10_000, 1_800_000_000_000)
    let s = useAppStore.getState()
    expect(s.mode).toBe('replay')
    expect(s.playing).toBe(true)
    expect(s.anchor).toBe(1_800_000_000_000 - 10_000)
    s.setReplaySpeed(5)
    s.tickPlayback(1000)
    s = useAppStore.getState()
    expect(s.anchor).toBe(1_800_000_000_000 - 5_000)
    s.tickPlayback(20_000)
    s = useAppStore.getState()
    expect(s.anchor).toBe(1_800_000_000_000)
    expect(s.playing).toBe(false)
    expect(s.mode).toBe('replay')
  })

  it('toggleReplay restarts from the window start after reaching the end', () => {
    useAppStore.getState().startReplay(1000, 5000)
    useAppStore.getState().tickPlayback(100_000)
    expect(useAppStore.getState().playing).toBe(false)
    useAppStore.getState().toggleReplay()
    expect(useAppStore.getState().playing).toBe(true)
    expect(useAppStore.getState().anchor).toBe(5000 - 3600_000 < 0 ? 0 : 5000 - 3600_000)
  })

  it('comparison mode switches back to historical when disabled', () => {
    useAppStore.getState().setHistorical(1_700_000_000_000)
    useAppStore.getState().setCompare(true, 'h2', 1_700_000_100_000)
    let s = useAppStore.getState()
    expect(s.mode).toBe('comparison')
    expect(s.compareEnabled).toBe(true)
    expect(s.compareHostId).toBe('h2')
    expect(s.compareAt).toBe(1_700_000_100_000)
    s.setCompare(false)
    s = useAppStore.getState()
    expect(s.compareEnabled).toBe(false)
    expect(s.mode).toBe('historical')
  })

  it('setHosts keeps valid selection and falls back to the local host', () => {
    useAppStore.setState({ selectedHostId: 'missing', hosts: [] })
    useAppStore.getState().setHosts([
      { id: 'other', hostname: 'a', display_name: 'A', created_at: 1, updated_at: 1 },
      { id: 'local', hostname: 'b', display_name: 'B', is_self: true, created_at: 1, updated_at: 1 },
    ] as any)
    expect(useAppStore.getState().selectedHostId).toBe('local')
  })

  it('returning to live resets compare and replay state', () => {
    useAppStore.getState().setHistorical(1_700_000_000_000)
    useAppStore.getState().setCompare(true, 'h2', 1_700_000_000_000)
    useAppStore.getState().returnToLive()
    const s = useAppStore.getState()
    expect(s.mode).toBe('live')
    expect(s.playing).toBe(false)
    expect(s.compareEnabled).toBe(false)
    expect(s.anchor).toBe(0)
  })
})
