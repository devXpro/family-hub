import { cn, Spinner } from '@devxpro/mcp-gatekeeper-ui'
import { Keyboard } from 'lucide-react'
import { useEffect, useLayoutEffect, useRef, useState, type ClipboardEvent, type KeyboardEvent, type PointerEvent, type ReactNode, type RefObject } from 'react'
import { useTranslation } from 'react-i18next'
import {
  baseView,
  clampView,
  doubleTap,
  fieldOnScreen,
  fieldView,
  fitBox,
  keyMsg,
  NO_ZOOM,
  pagePixels,
  panBy,
  pointerMsg,
  refitView,
  textFits,
  toPage,
  wheelMsg,
  wheelPixels,
  zoomAt,
  type LiveButton,
  type Point,
  type Size,
  type ZoomView,
} from '@/lib/live'
import { Ripples } from './Ripples'
import { useRipples } from './useRipples'
import { ScrollStick } from './ScrollStick'
import type { PhoneKeyboard } from './usePhoneKeyboard'
import type { LiveSession } from './useLiveSession'

/** A touch that moves less than this is a tap. */
const TAP_SLOP = 8
/** Two taps this close in time and place are a double tap (the zoom), not two clicks; a single tap waits this long. */
const DOUBLE_TAP_MS = 280
const DOUBLE_TAP_SLOP = 30
/** Two fingers decide between a pinch and a scroll once they moved this far. */
const TWO_SLOP = 10

type Gesture =
  | { mode: 'idle' }
  /** one finger down, not moved yet: a tap, a drag on the page, or a pan of the zoomed frame */
  | { mode: 'pending'; start: Point }
  /** one finger drags on the page (a slider captcha): pointer down, moves, up */
  | { mode: 'drag'; last: Point }
  /** one finger moves the zoomed frame */
  | { mode: 'pan'; last: Point }
  /** two fingers: a pinch zooms the frame; at no zoom, two fingers moving together scroll the page */
  | { mode: 'two'; dist0: number; c0: Point; view0: ZoomView; last: Point; kind?: 'zoom' | 'scroll' }
  /** a finger left from a two-finger gesture: ignored until every finger is up */
  | { mode: 'rest' }

const dist = (a: Point, b: Point) => Math.hypot(a.x - b.x, a.y - b.y)
const mid = (a: Point, b: Point) => ({ x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 })

/**
 * LiveFrame is the module's screen: the frames on a canvas in a box that keeps the page's ratio, centred in the free
 * area, with the person's input mapped to the page's coordinates through the local zoom. Zoomed, the picture shows
 * through the whole free area, not just the box (a phone gets its full height).
 * - A mouse clicks, drags, hovers and scrolls the page; ctrl + wheel (a trackpad's pinch) zooms the frame. In watch a
 *   mouse drag and the wheel pan a zoomed frame instead.
 * - A touch taps (a click), drags on the page, pinches and double-taps to zoom the frame (upright, to the area's full
 *   height), pans it when zoomed, and scrolls the page with two fingers at no zoom.
 * - Keys go to the page while the frame has the focus; a paste types the pasted text.
 * - On a phone in control (`keyboard`), the scroll stick and ⌨ float in a corner over the picture at any zoom (not
 *   while the phone's keyboard is up); a tap into the page's focused field raises the keyboard, one outside it lets it
 *   go down; with the keyboard up the picture zooms and pans so the field sits above it; iOS Safari's «Печатать» chip
 *   sits under the field.
 * - Every click of the person's (a mouse's press, a tap once it goes) draws a ring at its point, and so does every
 *   click of the agent's (`agentTap`, the module's `tap`), in its own colour (Ripples). On a phone in control «Вставить»
 *   (`paste`) sits above ⌨.
 * In watch (`zoomable`, not `interactive`) the zoom and its pan work alike and nothing goes to the page: a tap is no
 * click, two fingers at no zoom scroll nothing, the frame takes no focus. The page in the module's browser never
 * changes size (FORKS.md Part L). `top` is a line over the picture's top (a notice).
 */
export function LiveFrame({
  canvas,
  frame,
  interactive,
  zoomable,
  dim,
  dark,
  placeholder,
  label,
  live,
  keyboard,
  agentTap,
  paste,
  top,
  children,
}: {
  canvas: RefObject<HTMLCanvasElement | null>
  /** the page's size in pixels: the box keeps its ratio */
  frame: { w: number; h: number }
  /** the person's input goes to the page (control) */
  interactive: boolean
  /** the local zoom and its pan work (control and watch) */
  zoomable: boolean
  /** over: the picture stays, dimmed, under the state's card */
  dim: boolean
  /** «Тёмный экран»: the picture shows inverted, a light page dark; colours only, so the input maps as ever */
  dark: boolean
  /**
   * `connecting`: no frame yet in this connection, the box filled with a spinner and «Подключение…» inside (L01);
   * `empty`: over before any picture, the box filled and dimmed under the card (it keeps its place)
   */
  placeholder?: 'connecting' | 'empty'
  label: string
  live: Pick<LiveSession, 'send' | 'move' | 'wheel'>
  /** a phone's keyboard flow (usePhoneKeyboard): with it come the scroll stick and ⌨, in control */
  keyboard?: PhoneKeyboard
  /** the agent's last click (the module's `tap`): each new one draws its ring */
  agentTap?: Point & { seq: number }
  /** «Вставить» above ⌨, on a phone in control (called inside the tap: the clipboard is read there) */
  paste?: () => void
  /** a line over the top of the picture (a notice) */
  top?: ReactNode
  /** the state's card, centred on the frame */
  children?: ReactNode
}) {
  const { t } = useTranslation()
  const area = useRef<HTMLDivElement>(null)
  const boxEl = useRef<HTMLDivElement>(null)
  const [areaSize, setAreaSize] = useState<Size>({ width: 0, height: 0 })
  const box = fitBox(areaSize, frame)
  const [view, setViewState] = useState<ZoomView>(NO_ZOOM)
  const viewRef = useRef(view)
  const setView = (v: ZoomView) => {
    viewRef.current = v
    setViewState(v)
  }
  const boxRef = useRef(box)
  const areaRef = useRef(areaSize)
  const frameRef = useRef(frame)
  useLayoutEffect(() => {
    boxRef.current = box
    areaRef.current = areaSize
    frameRef.current = frame
  })
  /** cur is the view placed in the area as it is now: at zoom 1, the box centred. */
  const cur = () => clampView(viewRef.current, boxRef.current, areaRef.current)

  useLayoutEffect(() => {
    const el = area.current
    if (!el) return
    const measure = () => setAreaSize({ width: el.clientWidth, height: el.clientHeight })
    measure()
    if (typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    return () => ro.disconnect()
  }, [])

  /** placed is the box and the area the view was last placed in. */
  const placed = useRef({ box, area: areaSize })
  // A new box or area (control taken or handed back, a phone turned) re-fits the picture once, before it is painted:
  // the whole frame fits the new area, a zoomed one keeps its zoom and the point under the centre; a card drops the zoom.
  useLayoutEffect(() => {
    const to = { box: boxRef.current, area: areaRef.current }
    const v = zoomable ? refitView(viewRef.current, placed.current, to) : baseView(to.box, to.area)
    placed.current = to
    viewRef.current = v
    setViewState(v)
  }, [box.width, box.height, areaSize.width, areaSize.height, zoomable])
  // The phone's keyboard up with a field: the picture zooms and pans once so the field reads above the keyboard (after
  // the re-fit above, on every new field and every new area while the keyboard rises). The person may pan away after.
  // A zoom the auto-pan chose itself is chosen again for the new area (the keyboard rises over several frames); one the
  // person made stays.
  const field = keyboard?.up ? keyboard.focus?.rect : undefined
  const autoZoom = useRef<number | null>(null)
  useLayoutEffect(() => {
    if (!field || !zoomable) {
      autoZoom.current = null
      return
    }
    const own = autoZoom.current !== null && Math.abs(viewRef.current.scale - autoZoom.current) < 1e-9
    const from = own ? baseView(boxRef.current, areaRef.current) : viewRef.current
    const v = fieldView(field, from, boxRef.current, areaRef.current, frameRef.current)
    autoZoom.current = from.scale > 1 ? null : v.scale
    viewRef.current = v
    setViewState(v)
  }, [field, zoomable, box.width, box.height, areaSize.width, areaSize.height])
  // The end of the controls drops the focus: no keys, no ring.
  useEffect(() => {
    if (!interactive && document.activeElement === boxEl.current) boxEl.current?.blur()
  }, [interactive])

  const { ripples, add: ripple } = useRipples()
  useEffect(() => {
    if (agentTap) ripple({ x: agentTap.x, y: agentTap.y }, 'agent')
  }, [agentTap, ripple])

  const gesture = useRef<Gesture>({ mode: 'idle' })
  const touches = useRef(new Map<number, Point>())
  const mouse = useRef<LiveButton | null>(null)
  /** the last place of a mouse that pans the zoomed frame in watch */
  const mousePan = useRef<Point | null>(null)
  const lastTap = useRef<{ at: number; p: Point } | null>(null)
  const tapTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  useEffect(() => () => clearTimeout(tapTimer.current), [])

  /** local is a pointer's place in the free area, in CSS px from its top left (the area is never transformed). */
  const local = (e: { clientX: number; clientY: number }): Point => {
    const r = area.current?.getBoundingClientRect()
    return r ? { x: e.clientX - r.left, y: e.clientY - r.top } : { x: 0, y: 0 }
  }
  const page = (p: Point) => toPage(p, boxRef.current, cur())

  // The wheel needs a listener that may prevent the page's own scroll and zoom: React's is passive.
  const interactiveRef = useRef(interactive)
  const zoomableRef = useRef(zoomable)
  useLayoutEffect(() => {
    interactiveRef.current = interactive
    zoomableRef.current = zoomable
  })
  useEffect(() => {
    const el = boxEl.current
    if (!el) return
    const onWheel = (e: WheelEvent) => {
      if (!zoomableRef.current) return
      const r = area.current?.getBoundingClientRect()
      const p = r ? { x: e.clientX - r.left, y: e.clientY - r.top } : { x: 0, y: 0 }
      if (e.ctrlKey) {
        // A trackpad's pinch (and ctrl + wheel) zooms the frame, not the page.
        e.preventDefault()
        setView(zoomAt(cur(), Math.exp(-e.deltaY * 0.01), p, boxRef.current, areaRef.current))
        return
      }
      const d = wheelPixels(e, frameRef.current.h)
      if (!interactiveRef.current) {
        // Watch: the wheel (a trackpad's two fingers) pans a zoomed frame; at no zoom it does nothing.
        if (viewRef.current.scale === 1) return
        e.preventDefault()
        setView(panBy(cur(), -d.x, -d.y, boxRef.current, areaRef.current))
        return
      }
      e.preventDefault()
      live.wheel(toPage(p, boxRef.current, cur()), d.x, d.y)
    }
    el.addEventListener('wheel', onWheel, { passive: false })
    return () => el.removeEventListener('wheel', onWheel)
  }, [live])

  const onPointerDown = (e: PointerEvent<HTMLDivElement>) => {
    if (!zoomable) return
    const p = local(e)
    if (e.pointerType !== 'touch') {
      if (!interactive) {
        // Watch: a mouse drag pans a zoomed frame, and nothing else.
        if (e.button === 0 && viewRef.current.scale > 1) {
          e.currentTarget.setPointerCapture?.(e.pointerId)
          mousePan.current = p
        }
        return
      }
      if (e.button !== 0 && e.button !== 2) return
      e.preventDefault()
      boxEl.current?.focus({ preventScroll: true })
      e.currentTarget.setPointerCapture?.(e.pointerId)
      mouse.current = e.button === 2 ? 'right' : 'left'
      live.send(pointerMsg('down', page(p), mouse.current))
      ripple(page(p), 'person')
      return
    }
    // A touch never takes the focus (no mouse events follow it): the frame's keys are a computer's, and the phone's
    // keyboard, raised by the tap itself, keeps its hidden field.
    e.preventDefault()
    touches.current.set(e.pointerId, p)
    e.currentTarget.setPointerCapture?.(e.pointerId)
    const n = touches.current.size
    if (n === 1) {
      gesture.current = { mode: 'pending', start: p }
    } else if (n === 2) {
      const g = gesture.current
      // A drag on the page ends where the first finger was; a waiting tap is no tap any more.
      if (g.mode === 'drag') live.send(pointerMsg('up', page(g.last)))
      clearTimeout(tapTimer.current)
      lastTap.current = null
      const [a, b] = [...touches.current.values()]
      gesture.current = { mode: 'two', dist0: dist(a, b), c0: mid(a, b), view0: cur(), last: mid(a, b) }
    }
  }

  const onPointerMove = (e: PointerEvent<HTMLDivElement>) => {
    if (!zoomable) return
    const p = local(e)
    if (e.pointerType !== 'touch') {
      if (!interactive) {
        const last = mousePan.current
        if (last) {
          setView(panBy(cur(), p.x - last.x, p.y - last.y, boxRef.current, areaRef.current))
          mousePan.current = p
        }
        return
      }
      // Hover moves go too (menus open on hover); a drag keeps its button.
      live.move(pointerMsg('move', page(p), mouse.current ?? 'left'))
      return
    }
    if (!touches.current.has(e.pointerId)) return
    touches.current.set(e.pointerId, p)
    const g = gesture.current
    switch (g.mode) {
      case 'pending':
        if (dist(p, g.start) <= TAP_SLOP) return
        if (viewRef.current.scale > 1) {
          gesture.current = { mode: 'pan', last: g.start }
        } else if (interactive) {
          live.send(pointerMsg('down', page(g.start)))
          gesture.current = { mode: 'drag', last: g.start }
        } else {
          // Watch at no zoom: one finger moves nothing.
          gesture.current = { mode: 'rest' }
          return
        }
        onPointerMove(e)
        return
      case 'drag':
        live.move(pointerMsg('move', page(p)))
        g.last = p
        return
      case 'pan':
        setView(panBy(cur(), p.x - g.last.x, p.y - g.last.y, boxRef.current, areaRef.current))
        g.last = p
        return
      case 'two': {
        if (touches.current.size < 2) return
        const [a, b] = [...touches.current.values()]
        const d = dist(a, b)
        const c = mid(a, b)
        if (!g.kind) {
          if (Math.abs(d - g.dist0) > TWO_SLOP) g.kind = 'zoom'
          else if (dist(c, g.c0) > TWO_SLOP) g.kind = g.view0.scale > 1 ? 'zoom' : 'scroll'
          else return
        }
        if (g.kind === 'zoom') {
          const z = zoomAt(g.view0, g.dist0 > 0 ? d / g.dist0 : 1, g.c0, boxRef.current, areaRef.current)
          setView(panBy(z, c.x - g.c0.x, c.y - g.c0.y, boxRef.current, areaRef.current))
        } else if (interactive) {
          // The page moves with the fingers: scrolling down drags the content up. (In watch it scrolls nothing.)
          const px = pagePixels({ x: g.last.x - c.x, y: g.last.y - c.y }, boxRef.current, frameRef.current, viewRef.current)
          live.wheel(page(c), px.x, px.y)
        }
        g.last = c
        return
      }
    }
  }

  const onPointerEnd = (e: PointerEvent<HTMLDivElement>, cancelled: boolean) => {
    const p = local(e)
    if (e.pointerType !== 'touch') {
      if (mouse.current && interactive) live.send(pointerMsg('up', page(p), mouse.current))
      mouse.current = null
      mousePan.current = null
      return
    }
    if (!touches.current.delete(e.pointerId)) return
    const g = gesture.current
    if (g.mode === 'two' || g.mode === 'rest') {
      gesture.current = touches.current.size === 0 ? { mode: 'idle' } : { mode: 'rest' }
      return
    }
    gesture.current = { mode: 'idle' }
    if (g.mode === 'drag') {
      if (interactive) live.send(pointerMsg('up', page(cancelled ? g.last : p)))
      return
    }
    if (!zoomable) return
    if (g.mode !== 'pending' || cancelled) return
    // A tap: a click, unless a second one makes it a double tap (the zoom).
    const now = Date.now()
    const prev = lastTap.current
    if (prev && now - prev.at <= DOUBLE_TAP_MS && dist(prev.p, p) <= DOUBLE_TAP_SLOP) {
      clearTimeout(tapTimer.current)
      lastTap.current = null
      setView(doubleTap(cur(), p, boxRef.current, areaRef.current))
      return
    }
    lastTap.current = { at: now, p }
    // In watch a tap is no click: it only counts towards a double tap.
    if (!interactive) return
    const at = page(p)
    // The keyboard flow sees the tap at once, inside the touch's own handler (iOS raises a keyboard only there).
    keyboard?.tap(at)
    tapTimer.current = setTimeout(() => {
      lastTap.current = null
      live.send(pointerMsg('down', at))
      live.send(pointerMsg('up', at))
      // The ring when the click goes: a double tap (the zoom) draws none.
      ripple(at, 'person')
    }, DOUBLE_TAP_MS)
  }

  const onKey = (phase: 'down' | 'up') => (e: KeyboardEvent<HTMLDivElement>) => {
    if (!interactive || e.nativeEvent.isComposing) return
    // The browser keeps its own shortcuts (⌘ on a Mac); a paste goes as text (onPaste), never as keys.
    if (e.metaKey || e.key === 'Meta' || ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'v')) return
    e.preventDefault()
    live.send(keyMsg(phase, e))
  }

  const onPaste = (e: ClipboardEvent<HTMLDivElement>) => {
    if (!interactive) return
    e.preventDefault()
    const text = e.clipboardData.getData('text/plain')
    if (textFits(text)) live.send({ t: 'text', text })
  }

  // The stick scrolls around the centre of the part of the page on screen, fixed for one drag (no pointer jumps).
  const anchor = useRef<Point>({ x: 0.5, y: 0.5 })
  const stick = interactive && !!keyboard && !keyboard.up
  // iOS Safari's «Печатать» under the page's field (above it near the area's bottom), kept inside the area.
  let chip: { left: number; top: number } | undefined
  if (interactive && keyboard?.chip && keyboard.focus) {
    const r = fieldOnScreen(keyboard.focus.rect, box, clampView(view, box, areaSize))
    const below = r.y + r.h + 8
    chip = {
      left: Math.min(Math.max(r.x + r.w / 2, 70), Math.max(70, areaSize.width - 70)),
      top: below + 44 <= areaSize.height ? Math.max(below, 0) : Math.max(0, Math.min(r.y, areaSize.height) - 8 - 44),
    }
  }

  // At zoom 1 the window is the box, centred; zoomed it is the whole area, and the picture sits at the view's place in it.
  const zoomed = view.scale > 1
  const transform = zoomed ? `translate(${view.tx}px, ${view.ty}px) scale(${view.scale})` : undefined
  return (
    <div ref={area} className="relative min-h-0 flex-1">
      <div className="absolute inset-0 flex items-center justify-center">
        <div
          ref={boxEl}
          role="application"
          aria-label={label}
          aria-disabled={!interactive || undefined}
          // Focusable only in control: in watch or under a card a click takes no focus (no ring, no keys).
          tabIndex={interactive ? 0 : undefined}
          data-zoom={view.scale}
          style={zoomed ? { width: '100%', height: '100%' } : { width: box.width, height: box.height }}
          className={cn(
            'relative shrink-0 touch-none overflow-hidden rounded-lg outline-1 -outline-offset-1 outline-black/10 outline-solid select-none dark:outline-white/15',
            // The focus ring only on a screen that takes input: none in watch, none under a card.
            interactive && 'cursor-default focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent',
            // Watch, zoomed: the mouse grabs the picture to pan it.
            !interactive && zoomable && zoomed && 'cursor-grab active:cursor-grabbing',
            // Over: the picture and its rim stay, dimmed, under the card (about 85 % in dark).
            dim && 'opacity-25 blur-[1px] dark:opacity-15',
          )}
          onPointerDown={onPointerDown}
          onPointerMove={onPointerMove}
          onPointerUp={(e) => onPointerEnd(e, false)}
          onPointerCancel={(e) => onPointerEnd(e, true)}
          onMouseDown={(e) => keyboard?.up && e.preventDefault()}
          onContextMenu={(e) => e.preventDefault()}
          onKeyDown={onKey('down')}
          onKeyUp={onKey('up')}
          onPaste={onPaste}
        >
          <canvas
            ref={canvas}
            aria-hidden
            style={{ width: box.width, height: box.height, transform }}
            className={cn('block max-w-none origin-top-left', dark && '[filter:invert(0.9)_hue-rotate(180deg)]', placeholder && 'invisible')}
          />
          {placeholder && (
            <div className="absolute inset-0 flex flex-col items-center justify-center gap-3 bg-fill text-label-2">
              {placeholder === 'connecting' && (
                <>
                  <Spinner />
                  <span className="type-subheadline">{t('live.connecting')}</span>
                </>
              )}
            </div>
          )}
        </div>
      </div>
      <Ripples ripples={ripples} box={box} view={clampView(view, box, areaSize)} />
      {top && <div className="pointer-events-none absolute inset-x-0 top-2 z-20 flex justify-center px-3">{top}</div>}
      {stick && (
        <ScrollStick
          area={areaSize}
          onStart={() => {
            anchor.current = page({ x: areaRef.current.width / 2, y: areaRef.current.height / 2 })
          }}
          onNotch={(dx, dy) => live.send(wheelMsg(anchor.current, dx, dy))}
          onKeyboard={keyboard.raise}
          onPaste={paste}
        />
      )}
      {chip && keyboard && (
        <button
          type="button"
          onClick={keyboard.raise}
          style={{ left: chip.left, top: chip.top }}
          className="absolute z-10 inline-flex h-11 -translate-x-1/2 items-center gap-2 rounded-full bg-accent px-4 type-headline text-white shadow-[0_8px_22px_rgba(0,0,0,0.35)]"
        >
          <Keyboard aria-hidden className="size-5" strokeWidth={2} />
          {t('live.kbd.chip')}
        </button>
      )}
      {children && <div className="absolute inset-0 grid place-items-center p-3">{children}</div>}
    </div>
  )
}
