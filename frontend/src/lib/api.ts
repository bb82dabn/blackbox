let csrfToken = ''
export function setCsrfToken(t: string) {
  csrfToken = t
  try {
    if (t) sessionStorage.setItem('bb_csrf', t)
    else sessionStorage.removeItem('bb_csrf')
  } catch {
    /* ignore */
  }
}
export function getCsrfToken(): string {
  if (csrfToken) return csrfToken
  try {
    return sessionStorage.getItem('bb_csrf') || ''
  } catch {
    return ''
  }
}

export class ApiError extends Error {
  status: number
  body: any
  constructor(status: number, message: string, body?: any) {
    super(message)
    this.status = status
    this.body = body
  }
}

type ReqOpts = {
  method?: string
  body?: any
  signal?: AbortSignal
  raw?: boolean
  headers?: Record<string, string>
}

export async function api<T = any>(path: string, opts: ReqOpts = {}): Promise<T> {
  const method = (opts.method || 'GET').toUpperCase()
  const headers: Record<string, string> = { Accept: 'application/json', ...(opts.headers || {}) }
  let body: BodyInit | undefined
  if (opts.body !== undefined) {
    if (typeof opts.body === 'string' || opts.body instanceof FormData) {
      body = opts.body
    } else {
      headers['Content-Type'] = 'application/json'
      body = JSON.stringify(opts.body)
    }
  }
  if (!['GET', 'HEAD', 'OPTIONS'].includes(method)) {
    const csrf = getCsrfToken()
    if (csrf) headers['X-CSRF-Token'] = csrf
  }
  const res = await fetch(path, { method, headers, body, credentials: 'same-origin', signal: opts.signal })
  if (opts.raw) {
    if (!res.ok) throw new ApiError(res.status, await res.text())
    return (await res.text()) as unknown as T
  }
  const text = await res.text()
  let data: any = null
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      data = text
    }
  }
  if (!res.ok) {
    const msg = (data && (data.error || data.message)) || `request failed (${res.status})`
    throw new ApiError(res.status, typeof msg === 'string' ? msg : JSON.stringify(msg), data)
  }
  return data as T
}

export const apiGet = <T = any>(path: string, signal?: AbortSignal) => api<T>(path, { signal })
export const apiPost = <T = any>(path: string, body?: any) => api<T>(path, { method: 'POST', body })
export const apiPut = <T = any>(path: string, body?: any) => api<T>(path, { method: 'PUT', body })
export const apiPatch = <T = any>(path: string, body?: any) => api<T>(path, { method: 'PATCH', body })
export const apiDelete = <T = any>(path: string) => api<T>(path, { method: 'DELETE' })

export function qs(params: Record<string, string | number | boolean | undefined | null>): string {
  const p = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) {
    if (v === undefined || v === null || v === '') continue
    p.set(k, String(v))
  }
  const s = p.toString()
  return s ? `?${s}` : ''
}

export async function downloadFile(path: string, filename: string) {
  const res = await fetch(path, { credentials: 'same-origin' })
  if (!res.ok) {
    let msg = `download failed (${res.status})`
    try {
      const j = await res.json()
      if (j.error) msg = j.error
    } catch {
      /* ignore */
    }
    throw new ApiError(res.status, msg)
  }
  const blob = await res.blob()
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  document.body.appendChild(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), 5000)
}
