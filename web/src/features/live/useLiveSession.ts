import { useCallback, useEffect, useReducer, useRef, useState, type RefObject } from 'react'
import {
  frameBytes,
  frameFits,
  initialLive,
  isOver,
  liveReducer,
  liveSocketURL,
  MAX_DROPS,
  parseLiveText,
  reconnectDelay,
  closePhase,
  CONTROL_ONLY,
  type LiveModel,
  type LiveNotice,
  type LiveOutgoing,
  type LivePointerMsg,
  type Point,
} from '@/lib/live'

/** Moves and wheel turns go at most this often (the hub drops input past 60 messages a second, and closes on a flood). */
const COALESCE_MS = 33
/** After «Готово» (or once the module says it is over) the viewer leaves the socket this long for the module to close it. */
const LINGER_MS = 1500

export interface LiveSession {
  model: LiveModel
  /** sends one message now; a waiting move or wheel goes first, so the order holds */
  send: (msg: LiveOutgoing) => void
  /** a pointer move, coalesced: only the last one of a short window goes */
  move: (msg: LivePointerMsg) => void
  /** a wheel turn, summed over a short window at the last point */
  wheel: (p: Point, dx: number, dy: number) => void
  /** «Готово»: tells the module the person is finished */
  done: () => void
  /** «Взять управление»: asks the module for control of a screen in watch */
  take: () => void
  /** a new connection after a card («Открыть здесь», «Открыть снова», «Попробовать снова») */
  reconnect: () => void
  /** shows a result line of the viewer's own (a cut paste, a clipboard the browser would not read) */
  notify: (notice: LiveNotice) => void
}

/**
 * useLiveSession keeps the viewer's WebSocket to the hub (docs/CONTRACT.md "Live sessions"): it reads the module's
 * meta and state, draws each JPEG frame on `canvas` through createImageBitmap from the message's bytes (the CSP has no
 * `blob:` URLs), and sends the person's input. Only the newest frame waits while one decodes, so memory stays bounded
 * however fast frames come. A connection lost without a close code of the hub's is opened again quietly, a few times.
 *
 * `enabled` is false until the person's session is known; `valid` false for an address that names no session.
 * `onDrop` runs when a connection is lost, so the page can check the sign-in (a refused handshake looks the same).
 */
export function useLiveSession({
  module,
  session,
  valid,
  enabled,
  canvas,
  onDrop,
}: {
  module: string
  session: string
  valid: boolean
  enabled: boolean
  canvas: RefObject<HTMLCanvasElement | null>
  onDrop?: () => void
}): LiveSession {
  const [model, dispatch] = useReducer(liveReducer, initialLive)
  // Each connection has its number; a card's action or a quiet reconnect makes the next one.
  const [seq, setSeq] = useState(0)
  const ws = useRef<WebSocket | null>(null)
  const drops = useRef(0)
  const pending = useRef<{ move?: LiveOutgoing; wheel?: { p: Point; dx: number; dy: number }; timer?: ReturnType<typeof setTimeout> }>({})
  const onDropRef = useRef(onDrop)
  useEffect(() => {
    onDropRef.current = onDrop
  })

  useEffect(() => {
    if (!valid) dispatch({ type: 'invalid' })
  }, [valid])

  // The person's input goes only to a screen in control: none while watching, not even a move that waited (W0).
  const phase = useRef(model.phase)
  useEffect(() => {
    phase.current = model.phase
  })

  const raw = useCallback((msg: LiveOutgoing) => {
    if (CONTROL_ONLY.has(msg.t) && phase.current !== 'live') return
    const s = ws.current
    if (s && s.readyState === WebSocket.OPEN) s.send(JSON.stringify(msg))
  }, [])

  const flush = useCallback(() => {
    const p = pending.current
    if (p.timer) clearTimeout(p.timer)
    p.timer = undefined
    if (p.move) raw(p.move)
    if (p.wheel) raw({ t: 'wheel', x: p.wheel.p.x, y: p.wheel.p.y, dx: Math.round(p.wheel.dx), dy: Math.round(p.wheel.dy) })
    p.move = undefined
    p.wheel = undefined
  }, [raw])

  const later = useCallback(() => {
    const p = pending.current
    if (!p.timer) p.timer = setTimeout(flush, COALESCE_MS)
  }, [flush])

  const send = useCallback(
    (msg: LiveOutgoing) => {
      flush()
      raw(msg)
    },
    [flush, raw],
  )

  const move = useCallback(
    (msg: LivePointerMsg) => {
      // A wheel turn waiting at another point goes first.
      if (pending.current.wheel) flush()
      pending.current.move = msg
      later()
    },
    [flush, later],
  )

  const wheel = useCallback(
    (p: Point, dx: number, dy: number) => {
      const w = pending.current.wheel
      if (pending.current.move) flush()
      pending.current.wheel = { p, dx: (w?.dx ?? 0) + dx, dy: (w?.dy ?? 0) + dy }
      later()
    },
    [flush, later],
  )

  useEffect(() => {
    if (!enabled || !valid) return
    let disposed = false
    // Only the newest frame waits while one decodes.
    let busy = false
    let next: Uint8Array | null = null
    let framed = false
    let size = { w: 0, h: 0 }
    // The hub's `session` message counts only as the first text message of a connection.
    let first = true
    let socket: WebSocket | null = null
    let retry: ReturnType<typeof setTimeout> | undefined

    const draw = async (bytes: Uint8Array) => {
      if (busy) {
        next = bytes
        return
      }
      busy = true
      try {
        if (typeof createImageBitmap !== 'function') return
        const bmp = await createImageBitmap(new Blob([bytes as BlobPart], { type: 'image/jpeg' }))
        const c = canvas.current
        if (!disposed && c) {
          if (c.width !== bmp.width) c.width = bmp.width
          if (c.height !== bmp.height) c.height = bmp.height
          c.getContext('2d')?.drawImage(bmp, 0, 0)
          // The first frame of a connection makes the screen live; a new size reshapes the box.
          if (!framed || bmp.width !== size.w || bmp.height !== size.h) {
            framed = true
            size = { w: bmp.width, h: bmp.height }
            dispatch({ type: 'frame', w: bmp.width, h: bmp.height })
          }
        }
        bmp.close()
      } catch {
        // A frame that does not decode is skipped; the next one comes.
      } finally {
        busy = false
        if (next && !disposed) {
          const n = next
          next = null
          void draw(n)
        }
      }
    }

    // A tick later, so React's double mount in development opens one socket, not two that replace each other.
    const start = setTimeout(() => {
      if (disposed) return
      dispatch({ type: 'connect' })
      socket = new WebSocket(liveSocketURL(window.location, module, session))
      socket.binaryType = 'arraybuffer'
      ws.current = socket
      socket.onopen = () => {
        socket?.send(JSON.stringify({ t: 'hello', w: Math.round(window.innerWidth), h: Math.round(window.innerHeight), scale: Math.round((window.devicePixelRatio || 1) * 100) / 100 }))
      }
      socket.onmessage = (e: MessageEvent) => {
        if (disposed) return
        drops.current = 0
        if (typeof e.data === 'string') {
          const m = parseLiveText(e.data)
          const wasFirst = first
          first = false
          if (m?.t === 'session') {
            if (wasFirst) dispatch({ type: 'session', title: m.title })
          } else if (m?.t === 'meta') dispatch({ type: 'meta', meta: m.meta })
          else if (m?.t === 'state') dispatch({ type: 'state', state: m.state, reason: m.reason })
          else if (m?.t === 'focus') dispatch({ type: 'focus', focus: m.focus })
          else if (m?.t === 'tap') dispatch({ type: 'tap', x: m.x, y: m.y })
          else if (m?.t === 'notice') dispatch({ type: 'notice', notice: m.notice })
          return
        }
        if (e.data instanceof ArrayBuffer) {
          const bytes = frameBytes(e.data)
          // A frame too big to decode safely (or with no size) is dropped before it reaches the decoder.
          if (bytes && frameFits(bytes)) void draw(bytes)
        }
      }
      socket.onclose = (e: CloseEvent) => {
        if (disposed) return
        if (ws.current === socket) ws.current = null
        dispatch({ type: 'close', code: e.code, reason: e.reason })
        if (closePhase(e.code) !== null) return
        drops.current += 1
        onDropRef.current?.()
        if (drops.current < MAX_DROPS) retry = setTimeout(() => setSeq((s) => s + 1), reconnectDelay(drops.current))
      }
    }, 0)

    return () => {
      disposed = true
      clearTimeout(start)
      clearTimeout(retry)
      const p = pending.current
      if (p.timer) clearTimeout(p.timer)
      pending.current = {}
      if (socket) {
        socket.onopen = socket.onmessage = socket.onclose = null
        if (socket.readyState === WebSocket.CONNECTING || socket.readyState === WebSocket.OPEN) socket.close(1000)
      }
      if (ws.current === socket) ws.current = null
    }
  }, [enabled, valid, module, session, seq, canvas])

  // Once over, the viewer gives the module a moment to close, then leaves itself (frames stop on a card).
  const over = isOver(model.phase)
  useEffect(() => {
    if (!over) return
    const s = ws.current
    if (!s) return
    const t = setTimeout(() => {
      s.onclose = null
      if (s.readyState === WebSocket.OPEN || s.readyState === WebSocket.CONNECTING) s.close(1000)
      if (ws.current === s) ws.current = null
    }, LINGER_MS)
    return () => clearTimeout(t)
  }, [over])

  const done = useCallback(() => {
    if (model.phase !== 'live' || model.pending) return
    send({ t: 'done' })
    dispatch({ type: 'done' })
  }, [model.phase, model.pending, send])

  const take = useCallback(() => {
    if (model.phase !== 'watching' || model.pending) return
    send({ t: 'take' })
    dispatch({ type: 'take' })
  }, [model.phase, model.pending, send])

  const reconnect = useCallback(() => {
    drops.current = 0
    setSeq((s) => s + 1)
  }, [])

  const notify = useCallback((notice: LiveNotice) => dispatch({ type: 'notice', notice }), [])

  return { model, send, move, wheel, done, take, reconnect, notify }
}
