import React from 'react'
import { AlertTriangle, CheckCircle2, CircleAlert, Info, OctagonAlert, ShieldAlert, X } from 'lucide-react'
import { cn, severityBg, severityColor } from '@/lib/utils'

// ---- Button ----
type ButtonVariant = 'default' | 'secondary' | 'ghost' | 'outline' | 'danger' | 'subtle'
type ButtonSize = 'sm' | 'md' | 'icon' | 'lg'

const buttonVariants: Record<ButtonVariant, string> = {
  default: 'bg-brand text-black hover:bg-brand-2 font-medium',
  secondary: 'bg-bg-2 border border-border text-fg hover:border-brand/60 hover:text-brand-2',
  outline: 'border border-border bg-transparent text-fg hover:bg-panel',
  ghost: 'text-muted hover:text-fg hover:bg-panel',
  subtle: 'bg-panel border border-border text-muted hover:text-fg hover:border-brand/40',
  danger: 'bg-critical/15 border border-critical/40 text-critical hover:bg-critical/25',
}
const buttonSizes: Record<ButtonSize, string> = {
  sm: 'h-7 px-2.5 text-xs gap-1.5',
  md: 'h-8 px-3 text-xs gap-1.5',
  lg: 'h-10 px-4 text-sm gap-2',
  icon: 'h-8 w-8 justify-center',
}

export const Button = React.forwardRef<HTMLButtonElement, React.ButtonHTMLAttributes<HTMLButtonElement> & { variant?: ButtonVariant; size?: ButtonSize }>(
  ({ className, variant = 'default', size = 'md', type = 'button', ...props }, ref) => (
    <button
      ref={ref}
      type={type}
      className={cn(
        'inline-flex items-center justify-center rounded whitespace-nowrap transition-colors disabled:opacity-45 disabled:pointer-events-none select-none',
        buttonVariants[variant],
        buttonSizes[size],
        className,
      )}
      {...props}
    />
  ),
)
Button.displayName = 'Button'

// ---- Card ----
export function Card({ className, ...props }: React.HTMLAttributes<HTMLDivElement>) {
  return <div className={cn('rounded-lg border border-border bg-panel', className)} {...props} />
}
export function CardHeader({ className, ...props }: React.HTMLAttributes<HTMLDivElement>) {
  return <div className={cn('flex items-center justify-between gap-2 px-3.5 py-2.5 border-b border-border/70', className)} {...props} />
}
export function CardTitle({ className, ...props }: React.HTMLAttributes<HTMLHeadingElement>) {
  return <h3 className={cn('text-[12px] font-semibold uppercase tracking-[0.06em] text-muted', className)} {...props} />
}
export function CardContent({ className, ...props }: React.HTMLAttributes<HTMLDivElement>) {
  return <div className={cn('p-3.5', className)} {...props} />
}

// ---- Badge ----
export function Badge({ className, variant = 'default', ...props }: React.HTMLAttributes<HTMLSpanElement> & { variant?: 'default' | 'outline' | 'brand' | 'healthy' | 'warn' | 'critical' | 'info' }) {
  const styles: Record<string, string> = {
    default: 'bg-bg-2 text-muted border-border',
    outline: 'bg-transparent text-muted border-border',
    brand: 'bg-brand/15 text-brand-2 border-brand/40',
    healthy: 'bg-healthy/15 text-healthy border-healthy/40',
    warn: 'bg-warn/15 text-warn border-warn/40',
    critical: 'bg-critical/15 text-critical border-critical/40',
    info: 'bg-info/15 text-info border-info/40',
  }
  return <span className={cn('inline-flex items-center gap-1 rounded border px-1.5 py-0.5 text-[10px] font-medium uppercase tracking-wide', styles[variant], className)} {...props} />
}

// ---- Severity badge with icon + text (color-independent) ----
export function SeverityBadge({ severity, className, compact = false }: { severity: string; className?: string; compact?: boolean }) {
  const s = (severity || 'info').toLowerCase()
  const Icon =
    s === 'emergency' || s === 'critical' ? OctagonAlert
      : s === 'warning' ? AlertTriangle
        : s === 'notice' ? CircleAlert
          : s === 'healthy' || s === 'resolved' || s === 'ok' ? CheckCircle2
            : s === 'acknowledged' ? ShieldAlert
              : Info
  return (
    <span className={cn('inline-flex items-center gap-1 rounded border px-1.5 py-0.5 text-[10px] font-semibold uppercase tracking-wide whitespace-nowrap', severityBg(s), className)}>
      <Icon size={11} aria-hidden />
      {!compact && <span>{s}</span>}
    </span>
  )
}

export function StatusDot({ status, className }: { status: string; className?: string }) {
  const color =
    status === 'reporting' || status === 'active' || status === 'running' || status === 'healthy' || status === 'up' ? 'bg-healthy'
      : status === 'stale' || status === 'pending' || status === 'recovering' || status === 'restarting' || status === 'warning' || status === 'unhealthy' ? 'bg-warn'
        : status === 'unreachable' || status === 'critical' || status === 'down' || status === 'exited' ? 'bg-critical'
          : 'bg-muted'
  return <span className={cn('inline-block h-2 w-2 rounded-full shrink-0', color, className)} aria-hidden />
}

// ---- Inputs ----
export const Input = React.forwardRef<HTMLInputElement, React.InputHTMLAttributes<HTMLInputElement>>(({ className, ...props }, ref) => (
  <input ref={ref} className={cn('h-8 w-full rounded border border-border bg-bg-2 px-2.5 text-xs text-fg placeholder:text-muted/70 focus:border-brand focus:outline-none', className)} {...props} />
))
Input.displayName = 'Input'

export const Textarea = React.forwardRef<HTMLTextAreaElement, React.TextareaHTMLAttributes<HTMLTextAreaElement>>(({ className, ...props }, ref) => (
  <textarea ref={ref} className={cn('w-full rounded border border-border bg-bg-2 px-2.5 py-2 text-xs text-fg placeholder:text-muted/70 focus:border-brand focus:outline-none', className)} {...props} />
))
Textarea.displayName = 'Textarea'

export const Select = React.forwardRef<HTMLSelectElement, React.SelectHTMLAttributes<HTMLSelectElement>>(({ className, children, ...props }, ref) => (
  <select ref={ref} className={cn('h-8 rounded border border-border bg-bg-2 px-2 text-xs text-fg focus:border-brand focus:outline-none', className)} {...props}>
    {children}
  </select>
))
Select.displayName = 'Select'

export function Label({ className, ...props }: React.LabelHTMLAttributes<HTMLLabelElement>) {
  return <label className={cn('text-[11px] font-medium text-muted', className)} {...props} />
}

export function Field({ label, hint, children, className }: { label: string; hint?: string; children: React.ReactNode; className?: string }) {
  const id = React.useId()
  const child = React.isValidElement(children)
    ? React.cloneElement(children as React.ReactElement<any>, { id: (children.props as any).id || id })
    : children
  return (
    <div className={cn('flex flex-col gap-1.5', className)}>
      <Label htmlFor={id}>{label}</Label>
      {child}
      {hint && <p className="text-[11px] text-muted/80 leading-snug">{hint}</p>}
    </div>
  )
}

export function Switch({ checked, onChange, disabled, label }: { checked: boolean; onChange: (v: boolean) => void; disabled?: boolean; label?: string }) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      disabled={disabled}
      onClick={() => onChange(!checked)}
      className={cn('relative inline-flex h-5 w-9 items-center rounded-full border transition-colors', checked ? 'bg-brand/80 border-brand' : 'bg-bg-2 border-border', disabled && 'opacity-50')}
    >
      <span className={cn('inline-block h-3.5 w-3.5 rounded-full bg-fg transition-transform', checked ? 'translate-x-[17px]' : 'translate-x-[2px]')} />
    </button>
  )
}

// ---- Table ----
export function Table({ className, ...props }: React.TableHTMLAttributes<HTMLTableElement>) {
  return <div className="overflow-auto"><table className={cn('w-full border-collapse text-xs', className)} {...props} /></div>
}
export function THead({ className, ...props }: React.HTMLAttributes<HTMLTableSectionElement>) {
  return <thead className={cn('sticky top-0 z-10 bg-panel text-[11px] uppercase tracking-wide text-muted', className)} {...props} />
}
export function TH({ className, ...props }: React.ThHTMLAttributes<HTMLTableCellElement>) {
  return <th className={cn('whitespace-nowrap border-b border-border px-2.5 py-2 text-left font-medium', className)} {...props} />
}
export function TD({ className, ...props }: React.TdHTMLAttributes<HTMLTableCellElement>) {
  return <td className={cn('border-b border-border/50 px-2.5 py-1.5 align-middle', className)} {...props} />
}
export function TR({ className, ...props }: React.HTMLAttributes<HTMLTableRowElement>) {
  return <tr className={cn('hover:bg-bg-2/60 transition-colors', className)} {...props} />
}

// ---- Tabs ----
export function Tabs({ value, onChange, items, className }: { value: string; onChange: (v: string) => void; items: { value: string; label: string; count?: number }[]; className?: string }) {
  return (
    <div className={cn('flex items-center gap-1 border-b border-border', className)} role="tablist">
      {items.map((it) => (
        <button
          key={it.value}
          role="tab"
          aria-selected={value === it.value}
          onClick={() => onChange(it.value)}
          className={cn('relative px-3 py-2 text-xs font-medium transition-colors', value === it.value ? 'text-fg' : 'text-muted hover:text-fg')}
        >
          {it.label}
          {it.count !== undefined && <span className="ml-1.5 text-[10px] text-muted">{it.count}</span>}
          {value === it.value && <span className="absolute inset-x-2 bottom-0 h-0.5 bg-brand" />}
        </button>
      ))}
    </div>
  )
}

// ---- Dialog / Modal ----
export function Modal({ open, onClose, title, children, footer, wide }: { open: boolean; onClose: () => void; title: string; children: React.ReactNode; footer?: React.ReactNode; wide?: boolean }) {
  React.useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [open, onClose])
  if (!open) return null
  return (
    <div className="fixed inset-0 z-50 flex items-start justify-center overflow-auto bg-black/60 p-4 pt-[8vh]" onMouseDown={(e) => { if (e.target === e.currentTarget) onClose() }}>
      <div className={cn('w-full rounded-lg border border-border bg-panel shadow-2xl', wide ? 'max-w-4xl' : 'max-w-lg')} role="dialog" aria-modal="true" aria-label={title}>
        <div className="flex items-center justify-between border-b border-border px-4 py-3">
          <h2 className="text-sm font-semibold">{title}</h2>
          <Button variant="ghost" size="icon" onClick={onClose} aria-label="Close"><X size={15} /></Button>
        </div>
        <div className="max-h-[70vh] overflow-auto p-4">{children}</div>
        {footer && <div className="flex items-center justify-end gap-2 border-t border-border px-4 py-3">{footer}</div>}
      </div>
    </div>
  )
}

// ---- Feedback / layout ----
export function Skeleton({ className }: { className?: string }) {
  return <div className={cn('animate-pulse rounded bg-border/50', className)} />
}

export function EmptyState({ icon, title, description, action, className }: { icon?: React.ReactNode; title: string; description?: string; action?: React.ReactNode; className?: string }) {
  return (
    <div className={cn('flex flex-col items-center justify-center gap-2 rounded-lg border border-dashed border-border bg-bg-2/40 px-4 py-10 text-center', className)}>
      {icon && <div className="text-muted/70">{icon}</div>}
      <div className="text-sm font-medium text-fg">{title}</div>
      {description && <div className="max-w-md text-xs leading-relaxed text-muted">{description}</div>}
      {action && <div className="mt-2">{action}</div>}
    </div>
  )
}

export function PageHeader({ title, subtitle, actions, icon }: { title: string; subtitle?: string; actions?: React.ReactNode; icon?: React.ReactNode }) {
  return (
    <div className="mb-4 flex flex-wrap items-start justify-between gap-3">
      <div className="flex items-start gap-2.5">
        {icon && <div className="mt-0.5 text-brand">{icon}</div>}
        <div>
          <h1 className="text-lg font-semibold tracking-tight text-fg">{title}</h1>
          {subtitle && <p className="mt-0.5 text-xs text-muted">{subtitle}</p>}
        </div>
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
    </div>
  )
}

export function Progress({ value, max = 100, className, color }: { value: number; max?: number; className?: string; color?: string }) {
  const pct = Math.max(0, Math.min(100, max > 0 ? (value / max) * 100 : 0))
  return (
    <div className={cn('h-1.5 w-full overflow-hidden rounded-full bg-border/50', className)}>
      <div className={cn('h-full rounded-full transition-all', color || 'bg-brand')} style={{ width: `${pct}%` }} />
    </div>
  )
}

export function ErrorBanner({ message, onRetry }: { message: string; onRetry?: () => void }) {
  return (
    <div className="flex items-center justify-between gap-3 rounded border border-critical/40 bg-critical/10 px-3 py-2 text-xs text-critical">
      <span className="flex items-center gap-2"><AlertTriangle size={14} /> {message}</span>
      {onRetry && <Button size="sm" variant="outline" onClick={onRetry}>Retry</Button>}
    </div>
  )
}

export function Spinner({ className }: { className?: string }) {
  return <div className={cn('h-4 w-4 animate-spin rounded-full border-2 border-muted/30 border-t-brand', className)} aria-label="Loading" />
}

export function Kbd({ children }: { children: React.ReactNode }) {
  return <kbd className="mono rounded border border-border bg-bg-2 px-1 py-0.5 text-[10px] text-muted">{children}</kbd>
}

export function MetricDelta({ value, goodWhenDown = true }: { value: number; goodWhenDown?: boolean }) {
  if (!Number.isFinite(value) || value === 0) return <span className="text-[11px] text-muted">no change</span>
  const up = value > 0
  const good = goodWhenDown ? !up : up
  return (
    <span className={cn('mono text-[11px]', good ? 'text-healthy' : 'text-warn')}>
      {up ? '▲' : '▼'} {Math.abs(value).toFixed(1)}%
    </span>
  )
}

export { severityColor }
