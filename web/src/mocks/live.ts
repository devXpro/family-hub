// The module's side of a live session for the mock build (docs/CONTRACT.md "Live sessions"): MSW answers the viewer's
// WebSocket with the module's `meta` and `state` and a still frame, and records what the viewer sends. The page's
// `?live=` picks how the first connection goes, so the browser tests and the screenshots reach every state:
// `connecting` (nothing comes), `noframe` (meta and state, no frame), `replaced` (4002), `ended` (4000), `expired` (4001), `idle` (4008 "idle"),
// `gone` (4004: a session that has already closed), `down` (4009); anything else is a working screen. A later connection («Открыть здесь», «Открыть
// снова») works. «Готово» is answered as the module does: `state` done, then a normal close.
// The watch mode (W0): `watch` opens the screen view-only (`watching`, an empty title); «Взять управление» (`take`) gets
// `live` a moment later, and «Готово» gets `watching` again, so it plays watch → take → done → watch. `handoff` is a
// watch screen the assistant hands to the person after a moment (`live` with the reason `handoff`). `restart` is a
// working screen whose program restarts after a moment (`live` with the reason `memory`).

import { ws } from 'msw'
import type { TabActionResult, TabDocument } from '@/lib/tabs'
import frameUrl from './live-frame.jpg?url'

/** The session the mock module made for Alice. */
export const LIVE_SESSION_ID = 'l-0123456789abcdef'

const META = { t: 'meta', w: 1280, h: 800, title: 'Sklep Przykład — logowanie', url: 'https://shop.example.net/login?next=/cart' }
/** The session's title as the module stored it at live.create, its own attribution first (UI0 §7.7). */
const TITLE: Record<string, string> = {
  ru: 'Ваш ассистент говорит: «Решите капчу на shop.example.net и нажмите „Готово“»',
  en: 'Your assistant says: “Solve the captcha on shop.example.net and tap Done”',
}

declare global {
  interface Window {
    /** What the viewer sent the mock module, for the browser tests. */
    __fhLive?: { sent: unknown[]; connections: number }
  }
}

let frame: Promise<ArrayBuffer> | undefined
/** frameMessage is the still frame as the module sends it: the type byte 0x01, then the JPEG. */
function frameMessage(): Promise<ArrayBuffer> {
  frame ??= fetch(frameUrl)
    .then((r) => r.arrayBuffer())
    .then((jpeg) => {
      const out = new Uint8Array(jpeg.byteLength + 1)
      out[0] = 0x01
      out.set(new Uint8Array(jpeg), 1)
      return out.buffer
    })
  return frame
}

const lang = () => (document.documentElement.lang || 'en').split('-')[0]

const link = ws.link(`${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/api/account/modules/:id/live/:session`)

export const liveHandlers = [
  link.addEventListener('connection', ({ client, params }) => {
    const state = (window.__fhLive ??= { sent: [], connections: 0 })
    state.connections += 1
    const first = state.connections === 1
    const mode = first ? (new URLSearchParams(location.search).get('live') ?? 'live') : 'live'
    if (params.session !== LIVE_SESSION_ID || params.id !== 'browser') {
      client.close(4004, 'unknown')
      return
    }
    const closeWith: Record<string, [number, string]> = { idle: [4008, 'idle'], gone: [4004, 'unknown'], down: [4009, 'unavailable'] }
    if (closeWith[mode]) {
      setTimeout(() => client.close(...closeWith[mode]), 150)
      return
    }
    // The hub's own first message: the session's title, also while the module has not answered yet; a watch session
    // has none. (`noframe`: the module greets but sends no frame; the screen stays in L01.)
    const watch = mode === 'watch' || mode === 'handoff'
    client.send(JSON.stringify({ t: 'session', title: watch ? '' : (TITLE[lang()] ?? TITLE.en) }))
    if (mode === 'connecting') return
    let timer: ReturnType<typeof setInterval> | undefined
    let closed = false
    const sendFrame = async () => {
      const f = await frameMessage()
      if (!closed) client.send(f)
    }
    setTimeout(() => {
      client.send(JSON.stringify(META))
      client.send(JSON.stringify({ t: 'state', state: watch ? 'watching' : 'live', reason: '' }))
      if (mode === 'noframe') return
      void sendFrame()
      timer = setInterval(() => void sendFrame(), 1000)
    }, 120)
    const ends: Record<string, [number, string]> = { replaced: [4002, 'replaced'], ended: [4000, 'ended'], expired: [4001, 'expired'] }
    if (mode === 'handoff') setTimeout(() => !closed && client.send(JSON.stringify({ t: 'state', state: 'live', reason: 'handoff' })), 1200)
    if (mode === 'restart') setTimeout(() => !closed && client.send(JSON.stringify({ t: 'state', state: 'live', reason: 'memory' })), 1200)
    if (ends[mode]) {
      setTimeout(() => {
        clearInterval(timer)
        closed = true
        client.close(...ends[mode])
      }, 600)
    }
    client.addEventListener('message', (e) => {
      if (typeof e.data !== 'string') return
      let msg: { t?: string }
      try {
        msg = JSON.parse(e.data) as { t?: string }
      } catch {
        return
      }
      state.sent.push(msg)
      // A screen that started in watch: control a moment after `take`, and back to watch after «Готово».
      if (watch && (msg.t === 'take' || msg.t === 'done')) {
        const next = msg.t === 'take' ? 'live' : 'watching'
        setTimeout(() => !closed && client.send(JSON.stringify({ t: 'state', state: next, reason: '' })), 300)
        return
      }
      if (msg.t === 'done') {
        clearInterval(timer)
        closed = true
        client.send(JSON.stringify({ t: 'state', state: 'done', reason: '' }))
        setTimeout(() => client.close(1000, 'bye'), 100)
      }
    })
    client.addEventListener('close', () => {
      closed = true
      clearInterval(timer)
    })
  }),
]

/** liveDocument is the mock module's tab: the screen of the session, as a document action and as a row's action. */
export function liveDocument(lang: string): TabDocument {
  const ru = lang.startsWith('ru')
  return {
    version: 1,
    title: ru ? 'Браузер' : 'Browser',
    actions: [{ id: 'screen', title: ru ? 'Открыть экран браузера' : 'Open the browser screen', live: LIVE_SESSION_ID }],
    sections: [
      {
        id: 'session',
        title: ru ? 'Сессия' : 'Session',
        rows: [{ id: 'run', title: 'shop.example.net', subtitle: ru ? 'с 12:10' : 'since 12:10', actions: [{ id: 'open', title: ru ? 'Открыть экран браузера' : 'Open the browser screen' }] }],
      },
    ],
  }
}

/** liveAction answers the row's action with the session it opens (TabActionResult.live). */
export function liveAction(action: string): TabActionResult | null {
  return action === 'open' ? { live: LIVE_SESSION_ID, toast: 'Update the app to open the screen.' } : null
}
