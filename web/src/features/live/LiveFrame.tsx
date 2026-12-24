import { cn, Spinner } from '@devxpro/mcp-gatekeeper-ui'
import { useEffect, useLayoutEffect, useRef, useState, type ClipboardEvent, type KeyboardEvent, type PointerEvent, type ReactNode, type RefObject } from 'react'
import { useTranslation } from 'react-i18next'
import {
  clampView,
  doubleTap,
  fitBox,
  keyMsg,
  NO_ZOOM,
  pagePixels,
  panBy,
  pointerMsg,
  textFits,
  toPage,
  wheelPixels,
  zoomAt,
  type LiveButton,
  type Point,
  type Size,
  type ZoomView,
} from '@/lib/live'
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
 * area, with the person's input mapped to the page's coordinates through the local zoom.
 * - A mouse clicks, drags, hovers and scrolls the page; ctrl + wheel (a trackpad's pinch) zooms the frame.
 * - A touch taps (a click), drags on the page, pinches and double-taps to zoom the frame, pans it when zoomed, and
 *   scrolls the page with two fingers at no zoom.
 * - Keys go to the page while the frame has the focus; a paste types the pasted text.
 * The page in the module's browser never changes size (FORKS.md Part L).
 */
export function LiveFrame({
  canvas,
  frame,
  interactive,
  dim,
  placeholder,
  label,
  live,
  children,
}: {
  canvas: RefObject<HTMLCanvasElement | null>
  /** the page's size in pixels: the box keeps its ratio */
  frame: { w: number; h: number }
  interactive: boolean
  /** over: the picture stays, dimmed, under the state's card */
  dim: boolean
  /**
   * `connecting`: no frame yet in this connection, the box filled with a spinner and «Подключение…» inside (L01);
   * `empty`: over before any picture, the box filled and dimmed under the card (it keeps its place)
   */
  placeholder?: 'connecting' | 'empty'
  label: string
  live: Pick<LiveSession, 'send' | 'move' | 'wheel'>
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
  const frameRef = useRef(frame)
  useLayoutEffect(() => {
    boxRef.current = box
    frameRef.current = frame
  })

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

  // A new box keeps the zoom inside it; the end of the controls drops it, and the focus (no keys, no ring).
  useEffect(() => {
    if (!interactive && document.activeElement === boxEl.current) boxEl.current?.blur()
    const v = interactive ? clampView(viewRef.current, boxRef.current) : NO_ZOOM
    viewRef.current = v
    setViewState(v)
  }, [box.width, box.height, interactive])

  const gesture = useRef<Gesture>({ mode: 'idle' })
  const touches = useRef(new Map<number, Point>())
  const mouse = useRef<LiveButton | null>(null)
  const lastTap = useRef<{ at: number; p: Point } | null>(null)
  const tapTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  useEffect(() => () => clearTimeout(tapTimer.current), [])

  /** local is a pointer's place in the box, in CSS px from its top left (the box itself is never transformed). */
  const local = (e: { clientX: number; clientY: number }): Point => {
    const r = boxEl.current?.getBoundingClientRect()
    return r ? { x: e.clientX - r.left, y: e.clientY - r.top } : { x: 0, y: 0 }
  }
  const page = (p: Point) => toPage(p, boxRef.current, viewRef.current)

  // The wheel needs a listener that may prevent the page's own scroll and zoom: React's is passive.
  const interactiveRef = useRef(interactive)
  useLayoutEffect(() => {
    interactiveRef.current = interactive
  })
  useEffect(() => {
    const el = boxEl.current
    if (!el) return
    const onWheel = (e: WheelEvent) => {
      if (!interactiveRef.current) return
      e.preventDefault()
      const r = el.getBoundingClientRect()
      const p = { x: e.clientX - r.left, y: e.clientY - r.top }
      if (e.ctrlKey) {
        // A trackpad's pinch (and ctrl + wheel) zooms the frame, not the page.
        setView(zoomAt(viewRef.current, Math.exp(-e.deltaY * 0.01), p, boxRef.current))
        return
      }
      const d = wheelPixels(e, frameRef.current.h)
      live.wheel(toPage(p, boxRef.current, viewRef.current), d.x, d.y)
    }
    el.addEventListener('wheel', onWheel, { passive: false })
    return () => el.removeEventListener('wheel', onWheel)
  }, [live])

  const onPointerDown = (e: PointerEvent<HTMLDivElement>) => {
    if (!interactive) return
    const p = local(e)
    if (e.pointerType !== 'touch') {
      if (e.button !== 0 && e.button !== 2) return
      e.preventDefault()
      boxEl.current?.focus({ preventScroll: true })
      e.currentTarget.setPointerCapture?.(e.pointerId)
      mouse.current = e.button === 2 ? 'right' : 'left'
      live.send(pointerMsg('down', page(p), mouse.current))
      return
    }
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
      gesture.current = { mode: 'two', dist0: dist(a, b), c0: mid(a, b), view0: viewRef.current, last: mid(a, b) }
    }
  }

  const onPointerMove = (e: PointerEvent<HTMLDivElement>) => {
    if (!interactive) return
    const p = local(e)
    if (e.pointerType !== 'touch') {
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
        } else {
          live.send(pointerMsg('down', page(g.start)))
          gesture.current = { mode: 'drag', last: g.start }
        }
        onPointerMove(e)
        return
      case 'drag':
        live.move(pointerMsg('move', page(p)))
        g.last = p
        return
      case 'pan':
        setView(panBy(viewRef.current, p.x - g.last.x, p.y - g.last.y, boxRef.current))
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
          const z = zoomAt(g.view0, g.dist0 > 0 ? d / g.dist0 : 1, g.c0, boxRef.current)
          setView(panBy(z, c.x - g.c0.x, c.y - g.c0.y, boxRef.current))
        } else {
          // The page moves with the fingers: scrolling down drags the content up.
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
      return
    }
    if (!touches.current.delete(e.pointerId)) return
    const g = gesture.current
    if (g.mode === 'two' || g.mode === 'rest') {
      gesture.current = touches.current.size === 0 ? { mode: 'idle' } : { mode: 'rest' }
      return
    }
    gesture.current = { mode: 'idle' }
    if (!interactive) return
    if (g.mode === 'drag') {
      live.send(pointerMsg('up', page(cancelled ? g.last : p)))
      return
    }
    if (g.mode !== 'pending' || cancelled) return
    // A tap: a click, unless a second one makes it a double tap (the zoom).
    const now = Date.now()
    const prev = lastTap.current
    if (prev && now - prev.at <= DOUBLE_TAP_MS && dist(prev.p, p) <= DOUBLE_TAP_SLOP) {
      clearTimeout(tapTimer.current)
      lastTap.current = null
      setView(doubleTap(viewRef.current, p, boxRef.current))
      return
    }
    lastTap.current = { at: now, p }
    const at = page(p)
    tapTimer.current = setTimeout(() => {
      lastTap.current = null
      live.send(pointerMsg('down', at))
      live.send(pointerMsg('up', at))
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

  const transform = view.scale === 1 ? undefined : `translate(${view.tx}px, ${view.ty}px) scale(${view.scale})`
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
          style={{ width: box.width, height: box.height }}
          className={cn(
            'relative shrink-0 touch-none overflow-hidden rounded-lg outline-1 -outline-offset-1 outline-black/10 outline-solid select-none dark:outline-white/15',
            // The focus ring only on a screen that takes input: none in watch, none under a card.
            interactive && 'cursor-default focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent',
            // Over: the picture and its rim stay, dimmed, under the card (about 85 % in dark).
            dim && 'opacity-25 blur-[1px] dark:opacity-15',
          )}
          onPointerDown={onPointerDown}
          onPointerMove={onPointerMove}
          onPointerUp={(e) => onPointerEnd(e, false)}
          onPointerCancel={(e) => onPointerEnd(e, true)}
          onContextMenu={(e) => e.preventDefault()}
          onKeyDown={onKey('down')}
          onKeyUp={onKey('up')}
          onPaste={onPaste}
        >
          <canvas
            ref={canvas}
            aria-hidden
            style={transform ? { transform } : undefined}
            className={cn('block size-full origin-top-left', placeholder && 'invisible')}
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
      {children && <div className="absolute inset-0 grid place-items-center p-3">{children}</div>}
    </div>
  )
}
