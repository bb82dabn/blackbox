import { useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { ArrowRight, KeyRound, Lock, ShieldCheck, User } from 'lucide-react'
import { apiGet, apiPost, setCsrfToken } from '@/lib/api'
import { useAppStore } from '@/store/app'
import { Logo } from '@/components/Logo'
import { Button, Field, Input } from '@/components/ui'

export function LoginPage() {
  const navigate = useNavigate()
  const setAuth = useAppStore((s) => s.setAuth)
  const needsSetup = useAppStore((s) => s.needsSetup)
  const installationName = useAppStore((s) => s.installationName)
  const isDemo = installationName.toUpperCase().includes('DEMO')
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [totp, setTotp] = useState('')
  const [recovery, setRecovery] = useState('')
  const [need2fa, setNeed2fa] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setError('')
    setBusy(true)
    try {
      const res = await apiPost<{ user: any; csrf_token: string }>('/api/auth/login', {
        username, password, totp_code: totp || undefined, recovery_code: recovery || undefined,
      })
      setCsrfToken(res.csrf_token)
      const me = await apiGet<any>('/api/auth/me')
      setAuth({
        authenticated: true, user: me.user, csrfToken: csrf_token_from(me, res.csrf_token),
        needsSetup: !!me.needs_setup, setupComplete: !!me.setup_complete,
        fleetMode: me.fleet_mode || 'standalone', version: me.version || '', installationName: me.installation_name || 'BlackBox',
      })
      navigate('/', { replace: true })
    } catch (err: any) {
      if (err?.status === 401 && /two-factor/i.test(err.message || '')) setNeed2fa(true)
      setError(err?.message || 'Login failed')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="flex min-h-full items-center justify-center bg-bg p-4">
      <div className="grid w-full max-w-4xl overflow-hidden rounded-lg border border-border bg-panel shadow-2xl md:grid-cols-[1.05fr_1fr]">
        <div className="hidden flex-col justify-between border-r border-border bg-bg-2 p-8 md:flex">
          <div>
            <div className="flex items-center gap-3">
              <Logo size={40} />
              <div>
                <div className="text-lg font-bold tracking-[0.14em]">BLACKBOX</div>
                <div className="text-xs tracking-wide text-brand-2">Rewind your server.</div>
              </div>
            </div>
            <h1 className="mt-10 text-2xl font-semibold leading-tight tracking-tight">
              Find out what happened at 3:47 AM without spending your morning digging through logs.
            </h1>
            <p className="mt-3 text-xs leading-relaxed text-muted">
              Self-hosted server flight recorder. Continuous historical recording, synchronized timelines,
              incident reconstruction and evidence-based explanations — entirely local, with no cloud dependency.
            </p>
          </div>
          <div className="space-y-2 text-[11px] text-muted">
            <div className="flex items-center gap-2"><ShieldCheck size={13} className="text-healthy" /> Local-first recording and SQLite storage</div>
            <div className="flex items-center gap-2"><Lock size={13} className="text-brand-2" /> HttpOnly sessions, CSRF protection, Argon2id passwords</div>
            <div className="flex items-center gap-2"><KeyRound size={13} className="text-info" /> Optional TOTP two-factor authentication</div>
          </div>
        </div>
        <div className="p-8">
          <div className="mb-6 flex items-center gap-2 md:hidden"><Logo size={30} /><span className="font-bold tracking-[0.12em]">BLACKBOX</span></div>
          <h2 className="text-base font-semibold">Sign in</h2>
          <p className="mt-1 text-xs text-muted">Administrator, operator or viewer account.</p>
          {isDemo && (
            <div className="mt-3 rounded border border-brand/40 bg-brand/10 px-3 py-2 text-[11px] leading-relaxed text-brand-2">
              <b>Demo environment (synthetic data only).</b> Sign in with username <code className="mono">demo</code> and password <code className="mono">demo-blackbox-123</code> (or BLACKBOX_DEMO_PASSWORD if set). This account exists only in isolated demo databases.
            </div>
          )}
          <form onSubmit={submit} className="mt-6 space-y-3">
            <Field label="Username">
              <div className="relative">
                <User size={13} className="pointer-events-none absolute left-2.5 top-2.5 text-muted" />
                <Input className="pl-8" aria-label="Username" value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="username" autoFocus required />
              </div>
            </Field>
            <Field label="Password">
              <div className="relative">
                <Lock size={13} className="pointer-events-none absolute left-2.5 top-2.5 text-muted" />
                <Input className="pl-8" aria-label="Password" type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="current-password" required />
              </div>
            </Field>
            {(need2fa || totp || recovery) && (
              <div className="space-y-3 rounded border border-border bg-bg-2/60 p-3">
                <Field label="Authenticator code">
                  <Input value={totp} onChange={(e) => setTotp(e.target.value)} inputMode="numeric" placeholder="6-digit code" maxLength={6} />
                </Field>
                <Field label="or recovery code">
                  <Input value={recovery} onChange={(e) => setRecovery(e.target.value)} placeholder="xxxxx-xxxxx" />
                </Field>
              </div>
            )}
            {error && <div className="rounded border border-critical/40 bg-critical/10 px-3 py-2 text-xs text-critical" role="alert">{error}</div>}
            <Button type="submit" size="lg" className="w-full" disabled={busy}>
              {busy ? 'Signing in…' : <>Sign in <ArrowRight size={14} /></>}
            </Button>
            {!need2fa && !totp && (
              <button type="button" onClick={() => setNeed2fa(true)} className="w-full text-center text-[11px] text-muted hover:text-brand-2">
                Signing in with two-factor authentication?
              </button>
            )}
          </form>
          {needsSetup && (
            <div className="mt-6 rounded border border-brand/30 bg-brand/10 px-3 py-2 text-xs text-brand-2">
              First-run setup is required. <Link to="/setup" className="underline">Open the setup wizard</Link>.
            </div>
          )}
          <p className="mt-6 text-[11px] leading-relaxed text-muted">
            BlackBox runs entirely on your infrastructure. No telemetry, no cloud accounts, no hidden outbound requests.
          </p>
        </div>
      </div>
    </div>
  )
}

function csrf_token_from(me: any, fallback: string) {
  return me?.csrf_token || fallback || ''
}
