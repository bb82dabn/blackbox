import { useEffect, useRef, useState } from 'react'
import { Link, NavLink, Outlet, useLocation, useNavigate } from 'react-router-dom'
import {
  Activity, BellRing, Boxes, ChevronLeft, ChevronRight, Cpu, FileText, Film, GitCompare, Globe,
  HardDrive, LayoutDashboard, LogOut, Menu, Moon, Network, ScrollText, Search, Server, Settings,
  Sun, TriangleAlert, User as UserIcon, X, History, RotateCcw,
} from 'lucide-react'
import { useAppStore } from '@/store/app'
import { useSelectedHost } from '@/hooks/useHosts'
import { useTimeWindow } from '@/hooks/useTimeWindow'
import { apiPost } from '@/lib/api'
import { cn } from '@/lib/utils'
import { formatDateTime } from '@/lib/time'
import { Logo } from '@/components/Logo'
import { ServerSelector } from '@/components/ServerSelector'
import { GlobalSearch } from '@/components/GlobalSearch'
import { NotificationCenter } from '@/components/NotificationCenter'
import { TimeControls } from '@/components/TimeControls'
import { Button } from '@/components/ui'

const NAV = [
  { to: '/', label: 'Overview', icon: LayoutDashboard, end: true },
  { to: '/time-machine', label: 'Time Machine', icon: Film },
  { to: '/incidents', label: 'Incidents', icon: TriangleAlert },
  { to: '/fleet', label: 'Fleet', icon: Network, fleetOnly: true },
  { to: '/servers', label: 'Servers', icon: Server },
  { to: '/containers', label: 'Containers', icon: Boxes },
  { to: '/processes', label: 'Processes', icon: Cpu },
  { to: '/storage', label: 'Storage', icon: HardDrive },
  { to: '/network', label: 'Network', icon: Activity },
  { to: '/services', label: 'Services', icon: Globe },
  { to: '/logs', label: 'Logs', icon: ScrollText },
  { to: '/changes', label: 'Changes', icon: GitCompare },
  { to: '/alerts', label: 'Alerts', icon: BellRing },
  { to: '/reports', label: 'Reports', icon: FileText },
  { to: '/settings', label: 'Settings', icon: Settings },
]

export function Layout() {
  const location = useLocation()
  const navigate = useNavigate()
  const sidebarCollapsed = useAppStore((s) => s.sidebarCollapsed)
  const toggleSidebar = useAppStore((s) => s.toggleSidebar)
  const theme = useAppStore((s) => s.theme)
  const setTheme = useAppStore((s) => s.setTheme)
  const user = useAppStore((s) => s.user)
  const fleetMode = useAppStore((s) => s.fleetMode)
  const authenticated = useAppStore((s) => s.authenticated)
  const clearAuth = useAppStore((s) => s.clearAuth)
  const setCommandOpen = useAppStore((s) => s.setCommandOpen)
  const mode = useAppStore((s) => s.mode)
  const anchor = useAppStore((s) => s.anchor)
  const now = useAppStore((s) => s.now)
  const replaySpeed = useAppStore((s) => s.replaySpeed)
  const playing = useAppStore((s) => s.playing)
  const returnToLive = useAppStore((s) => s.returnToLive)
  const selectedHost = useSelectedHost()
  const w = useTimeWindow()
  const [mobileOpen, setMobileOpen] = useState(false)
  const [userMenu, setUserMenu] = useState(false)
  const userRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    document.documentElement.dataset.theme = theme
  }, [theme])
  useEffect(() => {
    setMobileOpen(false)
  }, [location.pathname])
  useEffect(() => {
    if (!userMenu) return
    const onDoc = (e: MouseEvent) => {
      if (userRef.current && !userRef.current.contains(e.target as Node)) setUserMenu(false)
    }
    document.addEventListener('mousedown', onDoc)
    return () => document.removeEventListener('mousedown', onDoc)
  }, [userMenu])

  const logout = async () => {
    try { await apiPost('/api/auth/logout') } catch { /* ignore */ }
    clearAuth()
    navigate('/login')
  }

  const navItems = NAV.filter((n) => !n.fleetOnly || fleetMode === 'master')

  const sidebar = (
    <aside
      className={cn(
        'flex h-full flex-col border-r border-border bg-bg-2 transition-[width] duration-150',
        sidebarCollapsed ? 'w-[56px]' : 'w-[212px]',
      )}
    >
      <div className={cn('flex h-12 items-center gap-2 border-b border-border px-3', sidebarCollapsed && 'justify-center px-0')}>
        <Link to="/" className="flex items-center gap-2 min-w-0">
          <Logo size={26} />
          {!sidebarCollapsed && (
            <div className="min-w-0 leading-tight">
              <div className="text-[13px] font-bold tracking-[0.12em] text-fg">BLACKBOX</div>
              <div className="text-[9px] uppercase tracking-[0.14em] text-brand-2">Rewind your server</div>
            </div>
          )}
        </Link>
      </div>
      <nav className="flex-1 overflow-y-auto py-2" aria-label="Primary navigation">
        {navItems.map((item) => {
          const Icon = item.icon
          return (
            <NavLink
              key={item.to}
              to={item.to}
              end={item.end}
              title={sidebarCollapsed ? item.label : undefined}
              className={({ isActive }) =>
                cn(
                  'relative mx-1.5 mb-0.5 flex items-center gap-2.5 rounded px-2.5 py-2 text-xs transition-colors',
                  sidebarCollapsed && 'justify-center px-0',
                  isActive ? 'bg-brand/12 text-brand-2 font-medium' : 'text-muted hover:bg-panel hover:text-fg',
                )
              }
            >
              {({ isActive }) => (
                <>
                  {isActive && <span className="absolute left-0 top-1.5 bottom-1.5 w-[2px] rounded-r bg-brand" />}
                  <Icon size={15} className="shrink-0" />
                  {!sidebarCollapsed && <span className="truncate">{item.label}</span>}
                </>
              )}
            </NavLink>
          )
        })}
      </nav>
      <div className="border-t border-border p-2">
        {!sidebarCollapsed && selectedHost && (
          <div className="mb-2 rounded border border-border bg-panel px-2 py-1.5">
            <div className="flex items-center gap-1.5 text-[10px] uppercase tracking-wider text-muted">
              <span className={cn('h-1.5 w-1.5 rounded-full', selectedHost.connectivity === 'reporting' ? 'bg-healthy animate-pulse-dot' : selectedHost.connectivity === 'stale' ? 'bg-warn' : 'bg-critical')} />
              Recorder
            </div>
            <div className="mt-0.5 truncate text-[11px] text-fg">
              {mode === 'live' ? (selectedHost.connectivity === 'reporting' ? 'Recording live' : selectedHost.connectivity === 'pending' ? 'Waiting for data' : `Host ${selectedHost.connectivity}`) : `Paused (${mode})`}
            </div>
            <div className="text-[10px] text-muted">{selectedHost.source_kind === 'demo' ? 'Demo data (synthetic)' : `v${selectedHost.recorder_version || '—'}`}</div>
          </div>
        )}
        <button
          type="button"
          onClick={toggleSidebar}
          className="hidden w-full items-center justify-center gap-1 rounded px-2 py-1.5 text-[11px] text-muted hover:bg-panel hover:text-fg lg:flex"
          aria-label={sidebarCollapsed ? 'Expand sidebar' : 'Collapse sidebar'}
        >
          {sidebarCollapsed ? <ChevronRight size={14} /> : <><ChevronLeft size={14} /> Collapse</>}
        </button>
      </div>
    </aside>
  )

  const nonLive = mode !== 'live'

  return (
    <div className="flex h-full min-h-0 bg-bg">
      <div className="hidden lg:block">{sidebar}</div>
      {mobileOpen && (
        <div className="fixed inset-0 z-50 flex lg:hidden">
          <div className="h-full" onClick={(e) => e.stopPropagation()}>{sidebar}</div>
          <div className="flex-1 bg-black/60" onClick={() => setMobileOpen(false)} />
        </div>
      )}

      <div className="flex min-w-0 flex-1 flex-col">
        <header className="flex h-12 shrink-0 items-center gap-2 border-b border-border bg-bg-2 px-2 sm:px-3">
          <button
            type="button"
            onClick={() => setMobileOpen(true)}
            className="inline-flex h-8 w-8 items-center justify-center rounded border border-border text-muted hover:text-fg lg:hidden"
            aria-label="Open navigation"
          >
            <Menu size={16} />
          </button>
          <div className="lg:hidden"><Logo size={22} /></div>
          <ServerSelector />
          <button
            type="button"
            aria-label="Search servers, incidents, logs"
            title="Search servers, incidents, logs"
            onClick={() => setCommandOpen(true)}
            className="flex h-8 w-8 shrink-0 items-center justify-center gap-2 whitespace-nowrap rounded border border-border bg-bg-2 text-left text-xs text-muted hover:border-brand/40 sm:w-auto sm:px-2.5"
          >
            <Search size={13} className="shrink-0" />
            <span className="hidden sm:inline">Search</span>
            <kbd className="mono hidden rounded border border-border px-1 text-[10px] md:inline">{/Mac|iPhone|iPad/.test(navigator.platform) ? '⌘K' : 'Ctrl K'}</kbd>
          </button>
          <div className="flex-1" />
          {!nonLive && (
            <div className="hidden items-center gap-2 xl:flex">
              <TimeControls compact />
            </div>
          )}
          <NotificationCenter />
          <button
            type="button"
            onClick={() => setTheme(theme === 'dark' ? 'light' : 'dark')}
            className="inline-flex h-8 w-8 items-center justify-center rounded border border-border bg-bg-2 text-muted hover:text-fg"
            aria-label={theme === 'dark' ? 'Switch to light mode' : 'Switch to dark mode'}
            title={theme === 'dark' ? 'Light mode' : 'Dark mode'}
          >
            {theme === 'dark' ? <Sun size={15} /> : <Moon size={15} />}
          </button>
          {authenticated && (
            <div className="relative" ref={userRef}>
              <button
                type="button"
                onClick={() => setUserMenu((v) => !v)}
                className="inline-flex h-8 items-center gap-1.5 rounded border border-border bg-bg-2 px-2 text-xs text-fg hover:border-brand/50"
                aria-label={user?.display_name || user?.username || 'Account'}
                aria-haspopup="menu"
                aria-expanded={userMenu}
              >
                <UserIcon size={13} className="text-muted" />
                <span className="hidden max-w-[160px] truncate md:inline">{user?.display_name || user?.username || 'account'}</span>
              </button>
              {userMenu && (
                <div className="absolute right-0 z-40 mt-1 w-52 rounded-lg border border-border bg-panel p-1 shadow-2xl" role="menu">
                  <div className="border-b border-border px-2 py-2">
                    <div className="truncate text-xs font-medium">{user?.username}</div>
                    <div className="text-[10px] uppercase tracking-wide text-muted">{user?.role}</div>
                  </div>
                  <Link to="/settings?tab=security" onClick={() => setUserMenu(false)} className="flex items-center gap-2 rounded px-2 py-1.5 text-xs text-muted hover:bg-bg-2 hover:text-fg"><Settings size={13} /> Account & security</Link>
                  <button type="button" onClick={logout} className="flex w-full items-center gap-2 rounded px-2 py-1.5 text-left text-xs text-muted hover:bg-bg-2 hover:text-critical"><LogOut size={13} /> Sign out</button>
                </div>
              )}
            </div>
          )}
        </header>

        <div className={cn('flex shrink-0 flex-wrap items-center gap-2 border-b border-border bg-bg px-3 py-1.5', !nonLive && 'xl:hidden')}>
          <TimeControls compact />
        </div>

        {nonLive && (
          <div className={cn(
            'flex flex-wrap items-center justify-between gap-2 border-b px-3 py-1.5 text-[11px]',
            mode === 'historical' || mode === 'comparison' ? 'border-info/30 bg-info/10 text-info' : 'border-warn/30 bg-warn/10 text-warn',
          )} role="status">
            <div className="flex items-center gap-2">
              <History size={13} />
              {mode === 'paused' && <span><b>Paused</b> — showing frozen state from {formatDateTime(w.to)}. Not current conditions.</span>}
              {mode === 'historical' && <span><b>Historical view</b> — showing recorded server state at {formatDateTime(w.anchor)}. This is not current system state.</span>}
              {mode === 'replay' && <span><b>Replay</b> — {formatDateTime(w.anchor)} at {replaySpeed}x ({playing ? 'playing' : 'paused'}).</span>}
              {mode === 'comparison' && <span><b>Comparison</b> — A: {formatDateTime(w.anchor)} vs B: {formatDateTime(w.compareAt)}.</span>}
            </div>
            <Button size="sm" variant="default" onClick={returnToLive}><RotateCcw size={12} /> Return to Live</Button>
          </div>
        )}
        {selectedHost?.source_kind === 'demo' && (
          <div className="flex items-center gap-2 border-b border-brand/30 bg-brand/10 px-3 py-1 text-[11px] text-brand-2">
            <span className="rounded bg-brand px-1.5 py-0.5 text-[9px] font-bold text-black">DEMO</span>
            This is an isolated synthetic demo environment. All metrics, logs and incidents on this host are generated for demonstration and replay.
          </div>
        )}

        <main className="min-h-0 flex-1 overflow-auto p-3 sm:p-4">
          <Outlet />
        </main>
      </div>
      <GlobalSearch />
    </div>
  )
}
