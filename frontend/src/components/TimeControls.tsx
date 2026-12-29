import { useState } from 'react'
import {
  CalendarClock, FastForward, GitCompareArrows, History, Pause, Play, Radio, RotateCcw, Timer,
} from 'lucide-react'
import { useAppStore } from '@/store/app'
import { useTimeWindow } from '@/hooks/useTimeWindow'
import { RANGE_PRESETS, REPLAY_SPEEDS, formatDateTime, formatClock, localInputToMs, msToLocalInput } from '@/lib/time'
import { Button, Field, Input, Modal, Select } from '@/components/ui'
import { cn } from '@/lib/utils'

export function TimeControls({ compact = false }: { compact?: boolean }) {
  const mode = useAppStore((s) => s.mode)
  const rangeKey = useAppStore((s) => s.rangeKey)
  const anchor = useAppStore((s) => s.anchor)
  const now = useAppStore((s) => s.now)
  const replaySpeed = useAppStore((s) => s.replaySpeed)
  const playing = useAppStore((s) => s.playing)
  const compareEnabled = useAppStore((s) => s.compareEnabled)
  const compareHostId = useAppStore((s) => s.compareHostId)
  const compareAt = useAppStore((s) => s.compareAt)
  const hosts = useAppStore((s) => s.hosts)
  const selectedHostId = useAppStore((s) => s.selectedHostId)
  const w = useTimeWindow()
  const setRange = useAppStore((s) => s.setRange)
  const goLive = useAppStore((s) => s.goLive)
  const pauseLive = useAppStore((s) => s.pauseLive)
  const setCustomRange = useAppStore((s) => s.setCustomRange)
  const setHistorical = useAppStore((s) => s.setHistorical)
  const startReplay = useAppStore((s) => s.startReplay)
  const toggleReplay = useAppStore((s) => s.toggleReplay)
  const setReplaySpeed = useAppStore((s) => s.setReplaySpeed)
  const returnToLive = useAppStore((s) => s.returnToLive)
  const setCompare = useAppStore((s) => s.setCompare)

  const [customOpen, setCustomOpen] = useState(false)
  const [jumpOpen, setJumpOpen] = useState(false)
  const [compareOpen, setCompareOpen] = useState(false)
  const [customFrom, setCustomFrom] = useState('')
  const [customTo, setCustomTo] = useState('')
  const [jumpVal, setJumpVal] = useState('')
  const [cmpHost, setCmpHost] = useState('')
  const [cmpAt, setCmpAt] = useState('')

  const isLive = mode === 'live'
  const displayAnchor = w.at || w.now

  const modeBadge = (() => {
    switch (mode) {
      case 'live':
        return <span className="inline-flex items-center gap-1.5 rounded border border-healthy/40 bg-healthy/10 px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-healthy"><span className="h-1.5 w-1.5 rounded-full bg-healthy animate-pulse-dot" /> LIVE</span>
      case 'paused':
        return <span className="inline-flex items-center gap-1.5 rounded border border-warn/40 bg-warn/10 px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-warn"><span className="h-1.5 w-1.5 rounded-full bg-warn" /> PAUSED</span>
      case 'historical':
        return <span className="inline-flex items-center gap-1.5 rounded border border-info/40 bg-info/10 px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-info"><History size={11} /> HISTORICAL</span>
      case 'replay':
        return <span className="inline-flex items-center gap-1.5 rounded border border-brand/40 bg-brand/10 px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-brand-2"><FastForward size={11} /> REPLAY {replaySpeed}x</span>
      case 'comparison':
        return <span className="inline-flex items-center gap-1.5 rounded border border-brand-2/50 bg-brand-2/10 px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-brand-2"><GitCompareArrows size={11} /> COMPARISON</span>
    }
  })()

  const openCustom = () => {
    setCustomFrom(msToLocalInput(w.from))
    setCustomTo(msToLocalInput(w.to))
    setCustomOpen(true)
  }
  const openJump = () => {
    setJumpVal(msToLocalInput(isLive ? now : anchor))
    setJumpOpen(true)
  }
  const openCompare = () => {
    setCmpHost(compareHostId || selectedHostId)
    setCmpAt(msToLocalInput(compareAt || (isLive ? now : anchor)))
    setCompareOpen(true)
  }

  return (
    <div className={cn('flex flex-wrap items-center gap-2', compact && 'gap-1.5')}>
      {modeBadge}
      <button
        type="button"
        onClick={openJump}
        className="mono rounded border border-border bg-bg-2 px-2 py-1 text-[11px] text-fg hover:border-brand/50"
        title="Jump to timestamp"
      >
        {mode === 'live' ? formatClock(now, false) : formatDateTime(displayAnchor)}
      </button>
      {mode === 'live' || mode === 'paused' ? (
        <Button
          size="sm"
          variant="outline"
          onClick={() => (isLive ? pauseLive() : returnToLive())}
          title={isLive ? 'Pause live updates' : 'Resume live updates'}
        >
          {isLive ? <Pause size={13} /> : <Radio size={13} />}
          {isLive ? 'Pause' : 'Live'}
        </Button>
      ) : (
        <Button size="sm" variant="default" onClick={returnToLive} title="Return to live">
          <RotateCcw size={13} /> Return to Live
        </Button>
      )}

      <Select
        value={rangeKey.startsWith('custom:') ? 'custom' : rangeKey}
        onChange={(e) => {
          if (e.target.value === 'custom') openCustom()
          else setRange(e.target.value)
        }}
        aria-label="Time range"
        className="w-[142px]"
      >
        {RANGE_PRESETS.map((p) => (
          <option key={p.key} value={p.key}>{p.label}</option>
        ))}
        <option value="custom">Custom range…</option>
      </Select>

      {mode !== 'live' && mode !== 'paused' && (
        <>
          {mode === 'replay' ? (
            <Button size="sm" variant="secondary" onClick={() => toggleReplay()} title={playing ? 'Pause replay' : 'Play replay'}>
              {playing ? <Pause size={13} /> : <Play size={13} />}
              {playing ? 'Pause' : 'Play'}
            </Button>
          ) : (
            <Button size="sm" variant="secondary" onClick={() => startReplay()} title="Replay this window">
              <Play size={13} /> Replay
            </Button>
          )}
          {mode === 'replay' && (
            <Select
              value={String(replaySpeed)}
              onChange={(e) => setReplaySpeed(Number(e.target.value))}
              aria-label="Replay speed"
              className="w-[78px]"
              title="Replay speed"
            >
              {REPLAY_SPEEDS.map((s) => (
                <option key={s} value={s}>{s}x</option>
              ))}
            </Select>
          )}
          <Button
            size="sm"
            variant={compareEnabled ? 'default' : 'outline'}
            onClick={() => (compareEnabled ? setCompare(false) : openCompare())}
            title="Compare two timestamps or hosts"
          >
            <GitCompareArrows size={13} /> {compareEnabled ? 'Exit Compare' : 'Compare'}
          </Button>
        </>
      )}

      {(mode === 'live' || mode === 'paused') && (
        <Button size="sm" variant="ghost" onClick={openJump} title="Jump to historical timestamp">
          <CalendarClock size={13} />
        </Button>
      )}
      {mode !== 'live' && !compact && (
        <span className="inline-flex items-center gap-1 text-[11px] text-muted">
          <Timer size={12} /> Window {formatClock(w.from, true)} → {formatClock(w.to, true)}
        </span>
      )}

      <Modal
        open={jumpOpen}
        onClose={() => setJumpOpen(false)}
        title="Jump to timestamp"
        footer={
          <>
            <Button variant="ghost" onClick={() => setJumpOpen(false)}>Cancel</Button>
            <Button
              onClick={() => {
                const ms = localInputToMs(jumpVal)
                if (ms) setHistorical(ms)
                setJumpOpen(false)
              }}
            >
              Jump
            </Button>
          </>
        }
      >
        <Field label="Timestamp (local time)" hint="All widgets will show recorded state at or before this timestamp. Recorded timestamps are stored in UTC.">
          <Input type="datetime-local" step={1} value={jumpVal} onChange={(e) => setJumpVal(e.target.value)} />
        </Field>
      </Modal>

      <Modal
        open={customOpen}
        onClose={() => setCustomOpen(false)}
        title="Custom date and time range"
        footer={
          <>
            <Button variant="ghost" onClick={() => setCustomOpen(false)}>Cancel</Button>
            <Button
              onClick={() => {
                const f = localInputToMs(customFrom)
                const t = localInputToMs(customTo)
                if (f && t && t > f) setCustomRange(f, t)
                setCustomOpen(false)
              }}
            >
              Apply range
            </Button>
          </>
        }
      >
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label="From (local time)">
            <Input type="datetime-local" step={1} value={customFrom} onChange={(e) => setCustomFrom(e.target.value)} />
          </Field>
          <Field label="To (local time)">
            <Input type="datetime-local" step={1} value={customTo} onChange={(e) => setCustomTo(e.target.value)} />
          </Field>
        </div>
      </Modal>

      <Modal
        open={compareOpen}
        onClose={() => setCompareOpen(false)}
        title="Compare"
        footer={
          <>
            <Button variant="ghost" onClick={() => setCompareOpen(false)}>Cancel</Button>
            <Button
              onClick={() => {
                const ms = localInputToMs(cmpAt)
                setCompare(true, cmpHost, ms || anchor || now)
                setCompareOpen(false)
              }}
            >
              Start comparison
            </Button>
          </>
        }
      >
        <div className="grid gap-3">
          <Field label="Compare against host">
            <Select value={cmpHost} onChange={(e) => setCmpHost(e.target.value)}>
              {hosts.map((h) => (
                <option key={h.id} value={h.id}>{h.display_name || h.hostname}</option>
              ))}
            </Select>
          </Field>
          <Field label="Second timestamp (local time)" hint="The main timestamp remains the selected anchor. Comparisons show both states side by side.">
            <Input type="datetime-local" step={1} value={cmpAt} onChange={(e) => setCmpAt(e.target.value)} />
          </Field>
        </div>
      </Modal>
    </div>
  )
}
