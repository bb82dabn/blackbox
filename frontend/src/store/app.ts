import { create } from 'zustand'
import { presetMs } from '@/lib/time'
import type { Host, User } from '@/lib/types'
import { setCsrfToken } from '@/lib/api'

export type TimeMode = 'live' | 'paused' | 'historical' | 'replay' | 'comparison'

export interface FleetFilters {
  search: string
  group: string
  location: string
  view: 'cards' | 'table'
}
export interface SavedSearch {
  name: string
  query: string
  severity?: string
  source?: string
}

interface AppState {
  // auth/bootstrap
  ready: boolean
  authenticated: boolean
  user: User | null
  csrfToken: string
  needsSetup: boolean
  setupComplete: boolean
  fleetMode: string
  version: string
  installationName: string

  // hosts
  hosts: Host[]
  selectedHostId: string

  // global time context
  mode: TimeMode
  rangeKey: string
  frozenFrom: number
  frozenTo: number
  anchor: number
  replaySpeed: number
  playing: boolean
  replayEnd: number
  replayFrom: number
  viewEpoch: number
  now: number
  compareEnabled: boolean
  compareHostId: string
  compareAt: number

  // ui
  sidebarCollapsed: boolean
  theme: 'dark' | 'light'
  commandOpen: boolean
  notificationsOpen: boolean
  fleetFilters: FleetFilters
  logsSavedSearches: SavedSearch[]

  // actions
  setAuth: (a: {
    authenticated: boolean
    user: User | null
    csrfToken: string
    needsSetup: boolean
    setupComplete: boolean
    fleetMode: string
    version: string
    installationName: string
  }) => void
  clearAuth: () => void
  setHosts: (hosts: Host[]) => void
  selectHost: (id: string) => void

  setNow: (now: number) => void
  setRange: (key: string) => void
  goLive: (rangeKey?: string) => void
  pauseLive: () => void
  setCustomRange: (from: number, to: number) => void
  setHistorical: (ts: number) => void
  setAnchor: (ts: number, pauseReplay?: boolean) => void
  startReplay: (fromTs?: number, toTs?: number) => void
  toggleReplay: () => void
  stopReplay: () => void
  setReplaySpeed: (speed: number) => void
  tickPlayback: (dtMs: number) => void
  returnToLive: () => void
  setCompare: (enabled: boolean, hostId?: string, at?: number) => void
  setCompareHost: (hostId: string) => void
  setCompareAt: (ts: number) => void

  toggleSidebar: () => void
  setTheme: (theme: 'dark' | 'light') => void
  setCommandOpen: (open: boolean) => void
  setNotificationsOpen: (open: boolean) => void
  setFleetFilters: (patch: Partial<FleetFilters>) => void
  addSavedSearch: (s: SavedSearch) => void
  removeSavedSearch: (name: string) => void
}

function load<T>(key: string, fallback: T): T {
  try {
    const raw = localStorage.getItem(key)
    if (!raw) return fallback
    return JSON.parse(raw) as T
  } catch {
    return fallback
  }
}
function save(key: string, value: unknown) {
  try {
    localStorage.setItem(key, JSON.stringify(value))
  } catch {
    /* ignore */
  }
}

const initialTheme = load<'dark' | 'light'>('bb_theme', 'dark')
const initialHost = load<string>('bb_selected_host', '')

export const useAppStore = create<AppState>((set, get) => ({
  ready: false,
  authenticated: false,
  user: null,
  csrfToken: '',
  needsSetup: false,
  setupComplete: false,
  fleetMode: 'standalone',
  version: '',
  installationName: 'BlackBox',

  hosts: [],
  selectedHostId: initialHost,

  mode: 'live',
  rangeKey: '1h',
  frozenFrom: 0,
  frozenTo: 0,
  anchor: 0,
  replaySpeed: 1,
  playing: false,
  replayEnd: 0,
  replayFrom: 0,
  viewEpoch: 0,
  now: Date.now(),
  compareEnabled: false,
  compareHostId: '',
  compareAt: 0,

  sidebarCollapsed: load<boolean>('bb_sidebar_collapsed', false),
  theme: initialTheme,
  commandOpen: false,
  notificationsOpen: false,
  fleetFilters: load<FleetFilters>('bb_fleet_filters', { search: '', group: '', location: '', view: 'cards' }),
  logsSavedSearches: load<SavedSearch[]>('bb_log_searches', []),

  setAuth: (a) => {
    setCsrfToken(a.csrfToken)
    set({
      ready: true,
      authenticated: a.authenticated,
      user: a.user,
      csrfToken: a.csrfToken,
      needsSetup: a.needsSetup,
      setupComplete: a.setupComplete,
      fleetMode: a.fleetMode,
      version: a.version,
      installationName: a.installationName,
    })
  },
  clearAuth: () => {
    setCsrfToken('')
    set({ authenticated: false, user: null, csrfToken: '' })
  },
  setHosts: (hosts) => {
    const cur = get().selectedHostId
    let next = cur
    if (!cur || !hosts.some((h) => h.id === cur)) {
      const local = hosts.find((h) => h.is_self)
      next = local?.id || hosts[0]?.id || ''
    }
    if (next !== cur) {
      save('bb_selected_host', next)
      set({ hosts, selectedHostId: next })
    } else {
      set({ hosts })
    }
  },
  selectHost: (id) => {
    save('bb_selected_host', id)
    set({ selectedHostId: id })
  },

  setNow: (now) => {
    const st = get()
    if (st.mode === 'live' || st.mode === 'historical' || (st.mode === 'replay' && st.playing)) {
      set({ now })
    } else {
      set({ now })
    }
  },
  setRange: (key) => {
    const st = get()
    const ms = presetMs(key)
    if (st.mode === 'live') {
      set({ rangeKey: key, viewEpoch: st.viewEpoch + 1 })
    } else if (st.mode === 'paused') {
      set({ rangeKey: key, frozenFrom: st.frozenTo - ms, anchor: st.frozenTo, viewEpoch: st.viewEpoch + 1 })
    } else if (st.mode === 'historical' || st.mode === 'replay' || st.mode === 'comparison') {
      set({ rangeKey: key, viewEpoch: st.viewEpoch + 1 })
    } else {
      set({ rangeKey: key })
    }
  },
  goLive: (rangeKey) => {
    set((s) => ({ mode: 'live', playing: false, anchor: 0, compareEnabled: false, rangeKey: rangeKey || s.rangeKey, now: Date.now(), viewEpoch: s.viewEpoch + 1 }))
  },
  pauseLive: () => {
    const st = get()
    const ms = presetMs(st.rangeKey)
    if (st.mode === 'live') {
      set({ mode: 'paused', frozenTo: st.now, frozenFrom: st.now - ms, anchor: st.now, playing: false })
    } else if (st.mode === 'historical' || st.mode === 'replay' || st.mode === 'comparison') {
      set({ mode: 'paused', frozenFrom: st.anchor - ms, frozenTo: st.anchor, anchor: st.anchor, playing: false, compareEnabled: false })
    } else {
      set({ playing: false })
    }
  },
  setCustomRange: (from, to) => {
    if (to <= from) return
    const key = `custom:${Math.max(1000, to - from)}`
    set((s) => ({ mode: 'historical', rangeKey: key, frozenFrom: from, frozenTo: to, anchor: to, playing: false, compareEnabled: false, viewEpoch: s.viewEpoch + 1 }))
  },
  setHistorical: (ts) => {
    set((s) => ({ mode: 'historical', anchor: ts, playing: false, compareEnabled: false, viewEpoch: s.viewEpoch + 1 }))
  },
  setAnchor: (ts, pauseReplay = false) => {
    const st = get()
    if (st.mode === 'live' || st.mode === 'paused') {
      set({ mode: 'historical', anchor: ts, playing: false })
    } else if (st.mode === 'replay') {
      set({ anchor: Math.min(ts, st.replayEnd || ts), playing: pauseReplay ? false : st.playing })
    } else {
      set({ anchor: ts })
    }
  },
  startReplay: (fromTs, toTs) => {
    const st = get()
    const ms = presetMs(st.rangeKey)
    const end = toTs || st.now
    const from = fromTs ?? (st.mode === 'historical' || st.mode === 'comparison' ? st.anchor - ms : end - ms)
    set((s) => ({ mode: 'replay', anchor: Math.max(from, 0), replayFrom: Math.max(from, 0), replayEnd: end, playing: true, compareEnabled: false, viewEpoch: s.viewEpoch + 1 }))
  },
  toggleReplay: () => {
    const st = get()
    if (st.mode !== 'replay') {
      st.startReplay()
      return
    }
    if (!st.playing) {
      // Restart from window start if at end.
      if (st.anchor >= st.replayEnd) {
        const ms = presetMs(st.rangeKey)
        set({ anchor: Math.max(0, st.replayEnd - ms), playing: true })
      } else {
        set({ playing: true })
      }
    } else {
      set({ playing: false })
    }
  },
  stopReplay: () => set({ playing: false }),
  setReplaySpeed: (speed) => set({ replaySpeed: speed }),
  tickPlayback: (dtMs) => {
    const st = get()
    if (st.mode !== 'replay' || !st.playing) return
    const next = st.anchor + dtMs * st.replaySpeed
    if (st.replayEnd && next >= st.replayEnd) {
      set({ anchor: st.replayEnd, playing: false })
    } else {
      set({ anchor: next })
    }
  },
  returnToLive: () => set((s) => ({ mode: 'live', playing: false, anchor: 0, compareEnabled: false, now: Date.now(), viewEpoch: s.viewEpoch + 1 })),
  setCompare: (enabled, hostId, at) => {
    const st = get()
    if (enabled) {
      const anchor = at ?? (st.anchor || st.now)
      set({
        mode: 'comparison',
        compareEnabled: true,
        compareAt: at ?? (st.mode === 'live' ? st.now : anchor),
        compareHostId: hostId ?? st.compareHostId ?? st.selectedHostId,
        anchor: st.mode === 'live' ? anchor : st.anchor,
        playing: false,
        viewEpoch: st.viewEpoch + 1,
      })
    } else {
      set({ mode: st.mode === 'comparison' ? 'historical' : st.mode, compareEnabled: false })
    }
  },
  setCompareHost: (hostId) => set({ compareHostId: hostId }),
  setCompareAt: (ts) => set({ compareAt: ts }),

  toggleSidebar: () =>
    set((s) => {
      const v = !s.sidebarCollapsed
      save('bb_sidebar_collapsed', v)
      return { sidebarCollapsed: v }
    }),
  setTheme: (theme) => {
    save('bb_theme', theme)
    set({ theme })
  },
  setCommandOpen: (open) => set({ commandOpen: open }),
  setNotificationsOpen: (open) => set({ notificationsOpen: open }),
  setFleetFilters: (patch) => {
    const next = { ...get().fleetFilters, ...patch }
    save('bb_fleet_filters', next)
    set({ fleetFilters: next })
  },
  addSavedSearch: (s) => {
    const next = [...get().logsSavedSearches.filter((x) => x.name !== s.name), s]
    save('bb_log_searches', next)
    set({ logsSavedSearches: next })
  },
  removeSavedSearch: (name) => {
    const next = get().logsSavedSearches.filter((x) => x.name !== name)
    save('bb_log_searches', next)
    set({ logsSavedSearches: next })
  },
}))
