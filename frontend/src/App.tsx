import { useEffect, useRef, useState } from 'react'
import { Navigate, Route, Routes, useLocation, useNavigate } from 'react-router-dom'
import { useQueryClient } from '@tanstack/react-query'
import { apiGet } from '@/lib/api'
import { useAppStore } from '@/store/app'
import { useLiveSSE } from '@/hooks/useSSE'
import { Layout } from '@/components/Layout'
import { Logo } from '@/components/Logo'
import { Spinner } from '@/components/ui'
import { LoginPage } from '@/pages/Login'
import { SetupPage } from '@/pages/Setup'
import { OverviewPage } from '@/pages/Overview'
import { TimeMachinePage } from '@/pages/TimeMachine'
import { IncidentsPage } from '@/pages/Incidents'
import { FleetPage } from '@/pages/Fleet'
import { ServersPage } from '@/pages/Servers'
import { ContainersPage } from '@/pages/Containers'
import { ProcessesPage } from '@/pages/Processes'
import { StoragePage } from '@/pages/Storage'
import { NetworkPage } from '@/pages/Network'
import { ServicesPage } from '@/pages/Services'
import { LogsPage } from '@/pages/Logs'
import { ChangesPage } from '@/pages/Changes'
import { AlertsPage } from '@/pages/Alerts'
import { ReportsPage } from '@/pages/Reports'
import { SettingsPage } from '@/pages/Settings'

export default function App() {
  const ready = useAppStore((s) => s.ready)
  const authenticated = useAppStore((s) => s.authenticated)
  const needsSetup = useAppStore((s) => s.needsSetup)
  const setupComplete = useAppStore((s) => s.setupComplete)
  const setAuth = useAppStore((s) => s.setAuth)
  const setNow = useAppStore((s) => s.setNow)
  const tickPlayback = useAppStore((s) => s.tickPlayback)
  const location = useLocation()
  const navigate = useNavigate()
  const qc = useQueryClient()
  const [bootError, setBootError] = useState('')
  const urlInit = useRef(false)
  const lastTick = useRef(Date.now())
  const writeSkip = useRef(false)
  const landed = useRef(false)
  const selectedHostId = useAppStore((s) => s.selectedHostId)
  const timeMode = useAppStore((s) => s.mode)
  const rangeKey = useAppStore((s) => s.rangeKey)
  const anchor = useAppStore((s) => s.anchor)
  const frozenFrom = useAppStore((s) => s.frozenFrom)
  const frozenTo = useAppStore((s) => s.frozenTo)
  const replaySpeed = useAppStore((s) => s.replaySpeed)
  const compareEnabled = useAppStore((s) => s.compareEnabled)
  const compareHostId = useAppStore((s) => s.compareHostId)
  const compareAt = useAppStore((s) => s.compareAt)
  const fleetMode = useAppStore((s) => s.fleetMode)

  // Bootstrap session state.
  useEffect(() => {
    let cancelled = false
    apiGet<any>('/api/auth/me')
      .then((me) => {
        if (cancelled) return
        setAuth({
          authenticated: !!me.authenticated,
          user: me.user || null,
          csrfToken: me.csrf_token || '',
          needsSetup: !!me.needs_setup,
          setupComplete: !!me.setup_complete,
          fleetMode: me.fleet_mode || 'standalone',
          version: me.version || '',
          installationName: me.installation_name || 'BlackBox',
        })
      })
      .catch((e) => {
        if (cancelled) return
        setBootError(e?.message || 'Unable to reach the BlackBox server')
        setAuth({ authenticated: false, user: null, csrfToken: '', needsSetup: false, setupComplete: false, fleetMode: 'standalone', version: '', installationName: 'BlackBox' })
      })
    return () => { cancelled = true }
  }, [setAuth])

  // Re-sync fleet mode / setup flags periodically (settings may change them).
  useEffect(() => {
    if (!ready || !authenticated) return
    const t = setInterval(() => {
      apiGet<any>('/api/auth/me').then((me) => {
        const st = useAppStore.getState()
        if (st.fleetMode !== (me.fleet_mode || 'standalone') || st.setupComplete !== !!me.setup_complete) {
          setAuth({
            authenticated: !!me.authenticated, user: me.user || st.user, csrfToken: me.csrf_token || st.csrfToken,
            needsSetup: !!me.needs_setup, setupComplete: !!me.setup_complete, fleetMode: me.fleet_mode || 'standalone',
            version: me.version || st.version, installationName: me.installation_name || st.installationName,
          })
        }
      }).catch(() => { /* ignore transient */ })
    }, 20_000)
    return () => clearInterval(t)
  }, [ready, authenticated, setAuth])

  // Global clock tick (live updates) and playback clock.
  useEffect(() => {
    lastTick.current = Date.now()
    const clock = setInterval(() => setNow(Date.now()), 1000)
    const play = setInterval(() => {
      const now = Date.now()
      const dt = now - lastTick.current
      lastTick.current = now
      tickPlayback(dt)
    }, 250)
    return () => { clearInterval(clock); clearInterval(play) }
  }, [setNow, tickPlayback])

  // Consume shareable URL state once authenticated.
  useEffect(() => {
    if (!ready || !authenticated || urlInit.current) return
    urlInit.current = true
    const p = new URLSearchParams(location.search)
    const host = p.get('host')
    const range = p.get('range')
    const mode = p.get('mode')
    const at = Number(p.get('time') || p.get('at') || 0)
    const from = Number(p.get('from') || 0)
    const to = Number(p.get('to') || 0)
    const st = useAppStore.getState()
    writeSkip.current = true
    try {
      if (host && st.hosts.some((h) => h.id === host)) st.selectHost(host)
      else if (host && st.hosts.length === 0) useAppStore.setState({ selectedHostId: host })
      if (mode === 'historical' || mode === 'replay' || mode === 'comparison') {
        if (from && to && to > from && range === null) st.setCustomRange(from, to)
        else if (range) { st.setRange(range); if (at) st.setHistorical(at) }
        else if (at) st.setHistorical(at)
        const cmpHost = p.get('cmp_host')
        const cmpAt = Number(p.get('cmp_at') || 0)
        if (mode === 'comparison' && cmpAt) st.setCompare(true, cmpHost || st.selectedHostId, cmpAt)
      } else if (mode === 'paused') {
        if (range) st.setRange(range)
        st.pauseLive()
      } else {
        if (range) st.goLive(range)
      }
    } finally {
      setTimeout(() => { writeSkip.current = false }, 0)
    }
  }, [ready, authenticated, location.search, location.pathname])

  // Write shareable URL state while keeping unrelated query params.
  useEffect(() => {
    if (!ready || !authenticated || writeSkip.current) return
    if (location.pathname === '/setup' || location.pathname === '/login') return
    const st = useAppStore.getState()
    const p = new URLSearchParams(window.location.search)
    for (const k of ['host', 'mode', 'range', 'from', 'to', 'time', 'sp', 'cmp_host', 'cmp_at']) p.delete(k)
    if (st.selectedHostId) p.set('host', st.selectedHostId)
    if (st.mode === 'live') {
      p.set('mode', 'live')
      p.set('range', st.rangeKey)
    } else {
      p.set('mode', st.mode)
      if (st.rangeKey.startsWith('custom:')) {
        p.set('from', String(st.frozenFrom))
        p.set('to', String(st.frozenTo))
      } else {
        p.set('range', st.rangeKey)
      }
      p.set('time', String(Math.round(st.mode === 'paused' ? st.frozenTo : st.anchor)))
      if (st.mode === 'replay') p.set('sp', String(st.replaySpeed))
      if (st.mode === 'comparison') {
        p.set('cmp_host', st.compareHostId || st.selectedHostId)
        p.set('cmp_at', String(Math.round(st.compareAt)))
      }
    }
    const next = `${location.pathname}${p.toString() ? `?${p.toString()}` : ''}`
    const cur = `${location.pathname}${location.search}`
    if (next !== cur) window.history.replaceState(null, '', next)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ready, authenticated, location.pathname, location.search, selectedHostId, timeMode, rangeKey, anchor, frozenFrom, frozenTo, replaySpeed, compareEnabled, compareHostId, compareAt])

  // Fetch hosts once authenticated.
  useEffect(() => {
    if (!ready || !authenticated) return
    apiGet<{ hosts: any[] }>('/api/v1/hosts').then((r) => {
      const st = useAppStore.getState()
      const wanted = new URLSearchParams(window.location.search).get('host')
      if (wanted && r.hosts.some((h) => h.id === wanted)) {
        useAppStore.setState({ hosts: r.hosts })
        st.selectHost(wanted)
      } else {
        st.setHosts(r.hosts)
      }
    }).catch(() => { /* handled by pages */ })
  }, [ready, authenticated])

  useLiveSSE()

  useEffect(() => {
    if (!authenticated) qc.clear()
  }, [authenticated, qc])

  // In master mode Fleet is the default landing page (once per browser tab so
  // the master's own Overview remains reachable via navigation).
  useEffect(() => {
    if (!ready || !authenticated || !setupComplete || landed.current) return
    landed.current = true
    if (fleetMode === 'master' && location.pathname === '/' && !new URLSearchParams(location.search).get('host')) {
      navigate('/fleet', { replace: true })
    }
  }, [ready, authenticated, setupComplete, fleetMode, location.pathname, location.search, navigate])

  // Auth/setup gating.
  useEffect(() => {
    if (!ready) return
    const onSetup = location.pathname === '/setup'
    const onLogin = location.pathname === '/login'
    if (needsSetup && !onSetup) {
      navigate('/setup', { replace: true })
      return
    }
    if (!needsSetup && !authenticated && !onLogin && !onSetup) {
      navigate('/login', { replace: true })
      return
    }
    if (authenticated && !setupComplete && !onSetup) {
      navigate('/setup', { replace: true })
      return
    }
    if (authenticated && setupComplete && (onLogin || onSetup)) {
      navigate('/', { replace: true })
    }
  }, [ready, authenticated, needsSetup, setupComplete, location.pathname, navigate])

  if (!ready) {
    return (
      <div className="flex h-full items-center justify-center bg-bg">
        <div className="flex flex-col items-center gap-3">
          <Logo size={44} />
          <div className="flex items-center gap-2 text-xs text-muted"><Spinner /> Loading BlackBox…</div>
          {bootError && <div className="max-w-sm text-center text-xs text-critical">{bootError}</div>}
        </div>
      </div>
    )
  }

  return (
    <Routes>
      <Route path="/setup" element={<SetupPage />} />
      <Route path="/login" element={<LoginPage />} />
      <Route element={<Layout />}>
        <Route path="/" element={<OverviewPage />} />
        <Route path="/time-machine" element={<TimeMachinePage />} />
        <Route path="/incidents" element={<IncidentsPage />} />
        <Route path="/fleet" element={<FleetPage />} />
        <Route path="/servers" element={<ServersPage />} />
        <Route path="/containers" element={<ContainersPage />} />
        <Route path="/processes" element={<ProcessesPage />} />
        <Route path="/storage" element={<StoragePage />} />
        <Route path="/network" element={<NetworkPage />} />
        <Route path="/services" element={<ServicesPage />} />
        <Route path="/logs" element={<LogsPage />} />
        <Route path="/changes" element={<ChangesPage />} />
        <Route path="/alerts" element={<AlertsPage />} />
        <Route path="/reports" element={<ReportsPage />} />
        <Route path="/settings" element={<SettingsPage />} />
        <Route path="*" element={<Navigate to="/" replace />} />
      </Route>
    </Routes>
  )
}
