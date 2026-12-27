import { cn } from '@devxpro/mcp-gatekeeper-ui'
import { ChevronDown, ChevronLeft, ChevronRight, ChevronUp, ClipboardPaste, Keyboard } from 'lucide-react'
import { useEffect, useRef, useState, type CSSProperties, type PointerEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { nearestCorner, STICK_CORNERS, STICK_DEAD, stickDelay, stickKnob, stickRate, WHEEL_NOTCH, type Point, type Size, type StickCorner } from '@/lib/live'

/** The corner the person moved the stick to, a setting of this device. */
const KEY = 'fh.live.stick'
/** A press this long without a move picks the stick up, to move it to another corner. */
const LONG_PRESS_MS = 500
/** Idle this long, the stick fades to 60 % (not lower: it must stay easy to see). */
const FADE_MS = 2000
/** The stick's base and the ⌨ button, CSS px, and their distance from the area's edges. */
const BASE = 64
const KEY_BUTTON = 44
const INSET = 14
/** The notches of one VoiceOver action (a third of a screen), and their spacing. */
const ACTION_NOTCHES = 3
const ACTION_GAP_MS = 60

/** jitter is a fresh 0…1 for a notch's interval; now the clock in ms (both only ever read in the stick's handlers). */
const jitter = () => Math.random()
const now = () => Date.now()

function storedCorner(): StickCorner {
  try {
    const v = localStorage.getItem(KEY)
    return STICK_CORNERS.includes(v as StickCorner) ? (v as StickCorner) : 'br'
  } catch {
    return 'br'
  }
}

type Grip =
  | { mode: 'idle' }
  /** the finger holds the knob: its offset from the base's centre scrolls */
  | { mode: 'stick'; id: number; centre: Point; knob: Point }
  /** a long press picked the stick up: it follows the finger (`at`, CSS px of the area) and snaps to a corner on release */
  | { mode: 'move'; id: number; at: Point }

/**
 * ScrollStick is the live viewer's thumbstick (JOY part 1, A) with the ⌨ button above it (T1) and the round «Вставить»
 * above ⌨ (LIVE-SPEC; mirrored in a top corner, always the farthest from the stick): a 64 px ball in a corner
 * of the free area, floating over the picture at any zoom. Pull the knob and the page scrolls that way, faster the
 * further it goes: one wheel notch at a time, at a human cadence with jitter (stickRate, stickDelay), so the page sees
 * a hand's wheel, never a burst. Release and it springs back. A long press picks it up to move it to another corner,
 * remembered on the device. It fades when idle; VoiceOver gets four actions (three notches each) instead of the drag.
 * `area` is the free area's size; `onStart` fixes the scroll's anchor for one drag, `onNotch` sends one notch.
 */
export function ScrollStick({
  area,
  onStart,
  onNotch,
  onKeyboard,
  onPaste,
}: {
  area: Size
  onStart: () => void
  onNotch: (dx: number, dy: number) => void
  /** ⌨: raises the phone's keyboard by hand (in the tap itself, so iOS Safari lets it) */
  onKeyboard?: () => void
  /** «Вставить»: the phone's clipboard into the page's field (in the tap itself, where the clipboard may be read) */
  onPaste?: () => void
}) {
  const { t } = useTranslation()
  const [corner, setCorner] = useState(storedCorner)
  const [grip, setGripState] = useState<Grip>({ mode: 'idle' })
  const gripRef = useRef(grip)
  const setGrip = (g: Grip) => {
    gripRef.current = g
    setGripState(g)
  }
  const cluster = useRef<HTMLDivElement>(null)
  /** inArea is a point of the screen in the free area's coordinates (the cluster sits in it). */
  const inArea = (x: number, y: number): Point => {
    const r = cluster.current?.offsetParent?.getBoundingClientRect()
    return r ? { x: x - r.left, y: y - r.top } : { x, y }
  }
  const [faded, setFaded] = useState(false)
  const fadeTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  const pressTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  /** Each axis's next notch: its timer, when the last one went and when the next is due (ms). */
  const axes = useRef<Partial<Record<'x' | 'y', { timer: ReturnType<typeof setTimeout>; last: number; due: number }>>>({})
  const notch = useRef(onNotch)
  useEffect(() => {
    notch.current = onNotch
  })

  const wake = () => {
    setFaded(false)
    clearTimeout(fadeTimer.current)
    fadeTimer.current = setTimeout(() => setFaded(true), FADE_MS)
  }
  const stopAxes = () => {
    clearTimeout(axes.current.x?.timer)
    clearTimeout(axes.current.y?.timer)
    axes.current = {}
  }
  useEffect(() => {
    fadeTimer.current = setTimeout(() => setFaded(true), FADE_MS)
    return () => {
      clearTimeout(fadeTimer.current)
      clearTimeout(pressTimer.current)
      stopAxes()
    }
  }, [])

  /** tick sends one notch along an axis and waits for the next at the knob's rate then; none in the dead zone. */
  const tick = (axis: 'x' | 'y') => {
    const g = gripRef.current
    const d = g.mode === 'stick' ? g.knob[axis] : 0
    const rate = stickRate(d)
    if (!rate) {
      axes.current[axis] = undefined
      return
    }
    const n = Math.sign(d) * WHEEL_NOTCH
    notch.current(axis === 'x' ? n : 0, axis === 'y' ? n : 0)
    const last = now()
    const wait = stickDelay(rate, jitter())
    axes.current[axis] = { timer: setTimeout(() => tick(axis), wait), last, due: last + wait }
  }

  /** pace follows the knob: an axis that left the dead zone sends its first notch at once, and a pull further out
   * brings the next notch forward to the new rate (the wait of a slow nudge never holds up a full pull). */
  const pace = (knob: Point) => {
    for (const axis of ['x', 'y'] as const) {
      const rate = stickRate(knob[axis])
      const a = axes.current[axis]
      if (!rate) continue
      if (!a) {
        tick(axis)
        continue
      }
      const due = a.last + stickDelay(rate, jitter())
      if (due < a.due) {
        clearTimeout(a.timer)
        axes.current[axis] = { ...a, timer: setTimeout(() => tick(axis), Math.max(0, due - now())), due }
      }
    }
  }

  const onPointerDown = (e: PointerEvent<HTMLDivElement>) => {
    if (gripRef.current.mode !== 'idle') return
    e.preventDefault()
    e.stopPropagation()
    e.currentTarget.setPointerCapture?.(e.pointerId)
    const r = e.currentTarget.getBoundingClientRect()
    const centre = { x: r.left + r.width / 2, y: r.top + r.height / 2 }
    setGrip({ mode: 'stick', id: e.pointerId, centre, knob: { x: 0, y: 0 } })
    onStart()
    wake()
    const at = inArea(e.clientX, e.clientY)
    clearTimeout(pressTimer.current)
    pressTimer.current = setTimeout(() => {
      const g = gripRef.current
      if (g.mode === 'stick' && Math.hypot(g.knob.x, g.knob.y) <= STICK_DEAD) {
        stopAxes()
        setGrip({ mode: 'move', id: g.id, at })
      }
    }, LONG_PRESS_MS)
  }

  const onPointerMove = (e: PointerEvent<HTMLDivElement>) => {
    const g = gripRef.current
    if (g.mode === 'idle' || g.id !== e.pointerId) return
    e.stopPropagation()
    wake()
    if (g.mode === 'move') {
      setGrip({ ...g, at: inArea(e.clientX, e.clientY) })
      return
    }
    const knob = stickKnob({ x: e.clientX - g.centre.x, y: e.clientY - g.centre.y })
    if (Math.hypot(knob.x, knob.y) > STICK_DEAD) clearTimeout(pressTimer.current)
    setGrip({ ...g, knob })
    pace(knob)
  }

  const onPointerEnd = (e: PointerEvent<HTMLDivElement>) => {
    const g = gripRef.current
    if (g.mode === 'idle' || g.id !== e.pointerId) return
    e.stopPropagation()
    clearTimeout(pressTimer.current)
    stopAxes()
    if (g.mode === 'move') {
      const c = nearestCorner(g.at, area)
      setCorner(c)
      try {
        localStorage.setItem(KEY, c)
      } catch {
        // storage blocked: the corner lasts while this page is open
      }
    }
    setGrip({ mode: 'idle' })
    wake()
  }

  /** action is a VoiceOver action: three notches one way, spaced like a hand's. */
  const action = (dx: number, dy: number) => {
    onStart()
    wake()
    for (let i = 0; i < ACTION_NOTCHES; i++) setTimeout(() => notch.current(dx * WHEEL_NOTCH, dy * WHEEL_NOTCH), i * ACTION_GAP_MS)
  }

  const bottom = corner[0] === 'b'
  const right = corner[1] === 'r'
  const moving = grip.mode === 'move'
  const knob = grip.mode === 'stick' ? grip.knob : { x: 0, y: 0 }
  const held = grip.mode === 'stick'
  // Picked up, the cluster follows the finger (the stick's centre under it), in the area's coordinates.
  let place: CSSProperties = { [bottom ? 'bottom' : 'top']: INSET, [right ? 'right' : 'left']: INSET }
  if (moving && grip.mode === 'move') {
    place = { left: grip.at.x, top: grip.at.y, transform: 'translate(-50%, -50%)' }
  }
  const arrow = (lit: boolean) => cn('absolute size-3', held && lit ? 'text-accent' : 'text-label-2')
  const round =
    'grid place-items-center rounded-full bg-white/80 shadow-[0_0_0_1px_rgba(0,0,0,0.12),0_8px_22px_rgba(0,0,0,0.25)] backdrop-blur-md dark:bg-[rgba(44,44,46,0.78)] dark:shadow-[0_0_0_1px_rgba(255,255,255,0.28),0_8px_22px_rgba(0,0,0,0.55)]'
  const pasteButton = onPaste && !moving && (
    <button
      type="button"
      aria-label={t('live.paste')}
      onClick={onPaste}
      // Like ⌨: never takes the focus, so an open keyboard and the hidden field keep it.
      onPointerDown={(e) => e.preventDefault()}
      onMouseDown={(e) => e.preventDefault()}
      style={{ width: KEY_BUTTON, height: KEY_BUTTON }}
      className={cn(round, 'text-accent')}
    >
      <ClipboardPaste aria-hidden className="size-[22px]" strokeWidth={1.9} />
    </button>
  )
  const keyButton = onKeyboard && !moving && (
    <button
      type="button"
      aria-label={t('live.keyboard')}
      onClick={onKeyboard}
      // The button never takes the focus: the hidden field keeps it.
      onPointerDown={(e) => e.preventDefault()}
      onMouseDown={(e) => e.preventDefault()}
      style={{ width: KEY_BUTTON, height: KEY_BUTTON }}
      className={cn(round, 'text-label')}
    >
      <Keyboard aria-hidden className="size-[22px]" strokeWidth={1.8} />
    </button>
  )
  return (
    <div
      ref={cluster}
      data-stick={corner}
      style={place}
      className={cn('absolute z-10 flex items-center gap-3 transition-opacity duration-300', bottom ? 'flex-col' : 'flex-col-reverse', faded && !held && !moving ? 'opacity-60' : 'opacity-100')}
    >
      {pasteButton}
      {keyButton}
      <div role="group" aria-label={t('live.stick')} className="relative">
        <div
          aria-hidden
          data-testid="scroll-stick"
          style={{ width: BASE, height: BASE }}
          onPointerDown={onPointerDown}
          onPointerMove={onPointerMove}
          onPointerUp={onPointerEnd}
          onPointerCancel={onPointerEnd}
          onContextMenu={(e) => e.preventDefault()}
          className={cn(
            'relative touch-none rounded-full bg-white/80 backdrop-blur-md select-none dark:bg-[rgba(44,44,46,0.78)]',
            held || moving
              ? 'shadow-[0_0_0_2px_var(--color-accent),0_8px_22px_rgba(0,0,0,0.35)] dark:bg-[rgba(44,44,46,0.9)]'
              : 'shadow-[0_0_0_1px_rgba(0,0,0,0.12),0_8px_22px_rgba(0,0,0,0.25)] dark:shadow-[0_0_0_1px_rgba(255,255,255,0.28),0_8px_22px_rgba(0,0,0,0.55)]',
            moving && 'scale-110',
          )}
        >
          <ChevronUp className={cn(arrow(knob.y < -STICK_DEAD), 'top-1 left-1/2 -translate-x-1/2')} strokeWidth={2.4} />
          <ChevronDown className={cn(arrow(knob.y > STICK_DEAD), 'bottom-1 left-1/2 -translate-x-1/2')} strokeWidth={2.4} />
          <ChevronLeft className={cn(arrow(knob.x < -STICK_DEAD), 'top-1/2 left-1 -translate-y-1/2')} strokeWidth={2.4} />
          <ChevronRight className={cn(arrow(knob.x > STICK_DEAD), 'top-1/2 right-1 -translate-y-1/2')} strokeWidth={2.4} />
          <span
            style={{ transform: `translate(${knob.x}px, ${knob.y}px)` }}
            className={cn(
              'absolute top-[17px] left-[17px] size-[30px] rounded-full shadow-[0_2px_6px_rgba(0,0,0,0.45)]',
              'bg-[radial-gradient(circle_at_40%_35%,#8e8e93,#48484a)] dark:bg-[radial-gradient(circle_at_40%_35%,#f2f2f7,#aeaeb2)]',
              !held && 'transition-transform duration-150',
            )}
          />
        </div>
        {/* VoiceOver and keyboards: four buttons in place of the drag, three notches each. */}
        <button type="button" className="sr-only" onClick={() => action(0, -1)}>
          {t('live.stick.up')}
        </button>
        <button type="button" className="sr-only" onClick={() => action(0, 1)}>
          {t('live.stick.down')}
        </button>
        <button type="button" className="sr-only" onClick={() => action(-1, 0)}>
          {t('live.stick.left')}
        </button>
        <button type="button" className="sr-only" onClick={() => action(1, 0)}>
          {t('live.stick.right')}
        </button>
      </div>
    </div>
  )
}
