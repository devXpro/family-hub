// The screen viewer of a module's live session (docs/CONTRACT.md "Live sessions"): the wire messages, the viewer's
// state machine over the close codes, the frame's box and the local zoom, and the mapping of a point on the screen to
// the page's normalised coordinates. Pure functions only; features/live draws them.

/** LIVE_SESSION is the form of a session id (contract.LiveSessionPattern): "l-" and 16 lowercase hex digits. */
export const LIVE_SESSION = /^l-[0-9a-f]{16}$/

export const isLiveSession = (id: unknown): id is string => typeof id === 'string' && LIVE_SESSION.test(id)

/** MODULE_ID is the form of a module id the viewer takes from its address (the manifest's id rule). */
export const MODULE_ID = /^[a-z][a-z0-9-]{1,30}$/

/** livePath is the hub's own route of a session's viewer, outside the shell (contract.LiveViewerPath). */
export function livePath(module: string, session: string): string {
  return `/live/${encodeURIComponent(module)}/${session}`
}

/** liveSocketURL is the viewer's WebSocket on the hub that serves the page (same origin: the session cookie goes along). */
export function liveSocketURL(loc: Pick<Location, 'protocol' | 'host'>, module: string, session: string): string {
  const scheme = loc.protocol === 'https:' ? 'wss:' : 'ws:'
  return `${scheme}//${loc.host}/api/account/modules/${encodeURIComponent(module)}/live/${session}`
}

// ---------------------------------------------------------------- the wire

/** The type byte of a binary message with one JPEG frame (contract.LiveFrame). */
export const LIVE_FRAME = 0x01
/** The longest text the module takes in one `text` message, in UTF-8 bytes (contract.LiveMaxTextInput). */
export const LIVE_MAX_TEXT_INPUT = 4 << 10
/** The longest text message either way, in UTF-8 bytes (contract.LiveMaxText): the hub closes the viewer past it. */
export const LIVE_MAX_TEXT = 8 << 10
/** The most characters (code points) of one `paste` the module inserts (contract.LivePasteMax). */
export const LIVE_PASTE_MAX = 20000
/** The frame size the box keeps before the module's `meta` says otherwise. */
export const DEFAULT_FRAME = { w: 1280, h: 800 } as const
/** Longest title, URL, words and reason kept from a message: anything past it is cut (the hub caps a text message at 8 KiB). */
const MAX_META_TEXT = 2048
/** A frame side past this is no frame size: the box keeps what it had. */
const MAX_SIDE = 16384

export interface LiveMeta {
  w: number
  h: number
  title: string
  url: string
}

/**
 * The module's states (docs/CONTRACT.md "Live"): `live` and `waiting` the person's control, `watching` view-only (the
 * assistant works, the person sees it), `done` and `ended` over. Any other state is dropped.
 */
export type LiveState = 'live' | 'waiting' | 'watching' | 'done' | 'ended'
const STATES: readonly unknown[] = ['live', 'waiting', 'watching', 'done', 'ended'] satisfies LiveState[]

/** What a text message of the module says; anything else is dropped. */
export type LiveIncoming =
  | { t: 'session'; title: string }
  | { t: 'meta'; meta: LiveMeta }
  | { t: 'state'; state: LiveState; reason: string }
  /** the page's focused field (null: none, the blur) */
  | { t: 'focus'; focus: LiveFocus | null }
  /** where the agent clicked, 0..1 over the frame (contract.LiveTap) */
  | { t: 'tap'; x: number; y: number }
  /** a result line of the person's paste or address (contract.LiveNotice), of a code the viewer knows */
  | { t: 'notice'; notice: LiveNotice }

/**
 * The notice codes the viewer knows (contract.LiveNotice…): the module's `address_refused`, `navigate_failed` (the page
 * did not open), `nothing_focused`,
 * `paste_partial` (n of m characters) and `paste_done` (shown as nothing), and the viewer's own `clipboard`: the
 * browser would not let the clipboard be read.
 */
export type LiveNoticeCode = 'address_refused' | 'navigate_failed' | 'nothing_focused' | 'paste_partial' | 'paste_done' | 'clipboard'
const NOTICES: readonly unknown[] = ['address_refused', 'navigate_failed', 'nothing_focused', 'paste_partial', 'paste_done'] satisfies LiveNoticeCode[]

export interface LiveNotice {
  code: LiveNoticeCode
  /** characters inserted (paste_partial, paste_done) */
  n: number
  /** characters pasted (paste_partial, paste_done) */
  of: number
}

/** The kinds of a focused field (contract.LiveFocus…): any other is `other`. */
export type LiveFocusKind = 'text' | 'email' | 'password' | 'number' | 'tel' | 'url' | 'search' | 'textarea' | 'other'
const KINDS: readonly unknown[] = ['text', 'email', 'password', 'number', 'tel', 'url', 'search', 'textarea', 'other'] satisfies LiveFocusKind[]
/** The `inputmode` values a browser knows. */
const MODES: readonly unknown[] = ['none', 'text', 'decimal', 'numeric', 'tel', 'search', 'email', 'url']
/** The `enterkeyhint` values a browser knows. */
const ENTERS: readonly unknown[] = ['enter', 'done', 'go', 'next', 'previous', 'search', 'send']

/**
 * LiveFocus is the module's `focus` (docs/CONTRACT.md "focus"): the page's focused field, editable, with its kind, its
 * `inputmode` and `enterkeyhint` (only values a browser knows), the one-time code flag, and its rectangle 0..1 over the
 * frame. Never a value: the module sends none.
 */
export interface LiveFocus {
  kind: LiveFocusKind
  mode?: string
  enter?: string
  otp: boolean
  rect: { x: number; y: number; w: number; h: number }
}

/**
 * cleanText drops control and format characters, bidi overrides and isolates included, as the hub's
 * contract.CleanTabText does: a line break and the zero-width joiners stay.
 */
export function cleanText(s: string): string {
  return s.replace(/[\p{Cc}\p{Cf}]/gu, (c) => (c === '\n' || c === '\u200c' || c === '\u200d' ? c : ''))
}

const text = (v: unknown) => (typeof v === 'string' ? cleanText(v.slice(0, MAX_META_TEXT)) : '')
const side = (v: unknown) => (typeof v === 'number' && Number.isInteger(v) && v > 0 && v <= MAX_SIDE ? v : 0)

/**
 * parseLiveText reads one text message: the hub's `session` (the session's title, the words the module stored at
 * live.create, sent first on connect; UI0 §7.7), or the module's `meta` (the frame's size, the page's title and
 * address) or `state`. Every text in them is the module's and untrusted: it is only ever drawn as text (SR2-module
 * I7). An unknown or broken message is null.
 */
export function parseLiveText(data: string): LiveIncoming | null {
  let m: unknown
  try {
    m = JSON.parse(data)
  } catch {
    return null
  }
  if (typeof m !== 'object' || m === null) return null
  const o = m as Record<string, unknown>
  if (o.t === 'session') return { t: 'session', title: text(o.title) }
  if (o.t === 'meta') {
    const w = side(o.w)
    const h = side(o.h)
    return { t: 'meta', meta: { w: w && h ? w : 0, h: w && h ? h : 0, title: text(o.title), url: text(o.url) } }
  }
  if (o.t === 'state' && STATES.includes(o.state)) {
    return { t: 'state', state: o.state as LiveState, reason: text(o.reason) }
  }
  if (o.t === 'focus') return { t: 'focus', focus: o.editable === true ? focusOf(o) : null }
  // Only the agent's clicks: the person's own are drawn here and never echoed.
  if (o.t === 'tap' && o.by === 'agent' && finite(o.x) && finite(o.y)) return { t: 'tap', x: unit(o.x), y: unit(o.y) }
  if (o.t === 'notice' && NOTICES.includes(o.code)) return { t: 'notice', notice: { code: o.code as LiveNoticeCode, n: count(o.n), of: count(o.of) } }
  return null
}

const finite = (v: unknown): v is number => typeof v === 'number' && Number.isFinite(v)
const count = (v: unknown) => (typeof v === 'number' && Number.isInteger(v) && v >= 0 && v <= 1e9 ? v : 0)
const unit = (v: unknown) => (typeof v === 'number' && Number.isFinite(v) ? clamp(v, 0, 1) : 0)

/** focusOf reads an editable field's report: only known tokens, the rectangle clamped into the frame. */
function focusOf(o: Record<string, unknown>): LiveFocus {
  const x = unit(o.x)
  const y = unit(o.y)
  return {
    kind: KINDS.includes(o.kind) ? (o.kind as LiveFocusKind) : 'other',
    mode: MODES.includes(o.mode) ? (o.mode as string) : undefined,
    enter: ENTERS.includes(o.enter) ? (o.enter as string) : undefined,
    otp: o.otp === true,
    rect: { x, y, w: Math.min(unit(o.w), 1 - x), h: Math.min(unit(o.h), 1 - y) },
  }
}

/** The traits of the viewer's hidden field: the attributes that pick the phone's keyboard for a page's field. */
export interface FieldTraits {
  /** `text`, or `password` (secure entry: no suggestions, no learning) or `search`; email, numbers, phone and URL go by inputMode */
  type: 'text' | 'password' | 'search'
  inputMode: 'none' | 'text' | 'decimal' | 'numeric' | 'tel' | 'search' | 'email' | 'url'
  autoComplete: string
  enterKeyHint?: 'enter' | 'done' | 'go' | 'next' | 'previous' | 'search' | 'send'
}

/**
 * focusTraits picks the hidden field's traits for a page's field (JOY part 2 §2): the e-mail keyboard for email, the
 * phone pad for tel, the number pad for numbers, the URL keyboard, «Поиск» for search, secure entry for a password, the
 * SMS code suggestion for a one-time code. The field's own `inputmode` and `enterkeyhint` win. The type stays `text`
 * (or password, or search) so the field can hold the sentinel and its caret: an email or number input cannot.
 * Without a field (⌨ by hand) it is plain text.
 */
export function focusTraits(f?: LiveFocus | null): FieldTraits {
  const kind = f?.kind ?? 'text'
  const byKind: Record<LiveFocusKind, FieldTraits['inputMode']> = {
    text: 'text',
    email: 'email',
    password: 'text',
    number: 'decimal',
    tel: 'tel',
    url: 'url',
    search: 'search',
    textarea: 'text',
    other: 'text',
  }
  const otp = !!f?.otp
  return {
    type: kind === 'password' ? 'password' : kind === 'search' ? 'search' : 'text',
    inputMode: (f?.mode as FieldTraits['inputMode'] | undefined) ?? (otp ? 'numeric' : byKind[kind]),
    // Nothing of the phone's own memory for a password; the SMS code for a one-time code; a hint for the rest.
    autoComplete: otp ? 'one-time-code' : kind === 'email' ? 'email' : kind === 'tel' ? 'tel' : kind === 'url' ? 'url' : 'off',
    enterKeyHint: (f?.enter as FieldTraits['enterKeyHint'] | undefined) ?? (kind === 'search' ? 'search' : kind === 'textarea' ? 'enter' : undefined),
  }
}

/**
 * The hidden field always holds this one character, the caret after it, so a Backspace on an "empty" field is still a
 * deletion the viewer sees (Android keyboards send no key for it).
 */
export const SENTINEL = ' '

/**
 * typedDiff is what the person did to the hidden field between two of its values, as the page should get it: `back`
 * Backspaces, then `text` typed. It works on whole characters (code points), so an emoji is one, and it catches an
 * IME's composition and a keyboard's replacement alike.
 */
export function typedDiff(prev: string, cur: string): { back: number; text: string } {
  const a = Array.from(prev)
  const b = Array.from(cur)
  let i = 0
  while (i < a.length && i < b.length && a[i] === b[i]) i++
  return { back: a.length - i, text: b.slice(i).join('') }
}

/** textPieces cuts a long text (a paste) into pieces that each fit one `text` message. */
export function textPieces(s: string): string[] {
  const out: string[] = []
  const cps = Array.from(s)
  // A code point is at most 4 bytes of UTF-8: 1024 of them always fit LIVE_MAX_TEXT_INPUT.
  for (let i = 0; i < cps.length; i += 1024) out.push(cps.slice(i, i + 1024).join(''))
  return out
}

// ---------------------------------------------------------------- the scroll stick

/** One notch of a real wheel on the wire (contract.LiveWheelNotch). */
export const WHEEL_NOTCH = 100
/** The knob's dead zone and its full travel from the centre, in CSS px. */
export const STICK_DEAD = 6
export const STICK_TRAVEL = 32
/** The jitter of a notch's interval: ±15 %. */
const STICK_JITTER = 0.15

/**
 * stickRate is the notches a second along one axis for the knob's offset `d` (CSS px) along it (JOY part 1, A):
 * none in the dead zone, then 2 + 22·u² with u = (|d| − 6) / 26 clamped to 0…1, so a nudge scrolls slowly and a full
 * pull 24 notches a second (under the hub's 60 messages a second).
 */
export function stickRate(d: number): number {
  const a = Math.abs(d)
  if (a <= STICK_DEAD) return 0
  const u = Math.min(1, (a - STICK_DEAD) / (STICK_TRAVEL - STICK_DEAD))
  return 2 + 22 * u * u
}

/** stickDelay is the wait before the next notch at `rate`, jittered ±15 % by `rand` (0…1), as a hand's wheel is never even. */
export function stickDelay(rate: number, rand: number): number {
  return (1000 / rate) * (1 + STICK_JITTER * (2 * rand - 1))
}

/** stickKnob limits the finger's offset from the stick's centre to the knob's travel. */
export function stickKnob(d: Point): Point {
  const len = Math.hypot(d.x, d.y)
  return len <= STICK_TRAVEL ? d : { x: (d.x * STICK_TRAVEL) / len, y: (d.y * STICK_TRAVEL) / len }
}

/** The corners the stick may sit in: bottom right (the thumb's, the default), bottom left, top right, top left. */
export type StickCorner = 'br' | 'bl' | 'tr' | 'tl'
export const STICK_CORNERS: readonly StickCorner[] = ['br', 'bl', 'tr', 'tl']

/** nearestCorner is the corner of an area of `size` that the point p (CSS px from its top left) is nearest to. */
export function nearestCorner(p: Point, size: Size): StickCorner {
  return `${p.y > size.height / 2 ? 'b' : 't'}${p.x > size.width / 2 ? 'r' : 'l'}` as StickCorner
}


/** frameBytes is the JPEG of a binary message of the module, or null for another type or an empty frame. */
export function frameBytes(buf: ArrayBuffer): Uint8Array | null {
  const b = new Uint8Array(buf)
  return b.length > 1 && b[0] === LIVE_FRAME ? b.subarray(1) : null
}

/** The largest frame side the viewer decodes, in pixels (the iPhone app's cap too). */
export const MAX_FRAME_SIDE = 4096

/**
 * jpegSize reads a JPEG's size from its first SOF marker without decoding it; null when the bytes are no JPEG or
 * reach the scan before a SOF.
 */
export function jpegSize(b: Uint8Array): { w: number; h: number } | null {
  if (b.length < 4 || b[0] !== 0xff || b[1] !== 0xd8) return null
  let i = 2
  while (i + 3 < b.length) {
    if (b[i] !== 0xff) return null
    let m = b[i + 1]
    // Fill bytes: any number of 0xFF before a marker.
    while (m === 0xff && i + 2 < b.length) {
      i += 1
      m = b[i + 1]
    }
    // Markers without a length: TEM, RST0–7, SOI.
    if (m === 0x01 || (m >= 0xd0 && m <= 0xd8)) {
      i += 2
      continue
    }
    // The scan, or the end, before any SOF: no size.
    if (m === 0xda || m === 0xd9) return null
    const len = (b[i + 2] << 8) | b[i + 3]
    if (len < 2) return null
    // SOF0–SOF15 but DHT (C4), JPG (C8) and DAC (CC): length, precision, height, width.
    if (m >= 0xc0 && m <= 0xcf && m !== 0xc4 && m !== 0xc8 && m !== 0xcc) {
      if (i + 8 >= b.length) return null
      return { h: (b[i + 5] << 8) | b[i + 6], w: (b[i + 7] << 8) | b[i + 8] }
    }
    i += 2 + len
  }
  return null
}

/** frameFits says whether a frame may be decoded: a JPEG whose SOF says 1…MAX_FRAME_SIDE pixels a side (SR3 L3). */
export function frameFits(b: Uint8Array): boolean {
  const s = jpegSize(b)
  return !!s && s.w > 0 && s.h > 0 && s.w <= MAX_FRAME_SIDE && s.h <= MAX_FRAME_SIDE
}

export type PointerPhase = 'down' | 'move' | 'up'
export type LiveButton = 'left' | 'right'
export type LiveMod = 'shift' | 'ctrl' | 'alt' | 'meta'

/**
 * The viewer's messages (contract.LivePointer, LiveWheel, LiveKey, LiveText, LiveDone, LiveTake, LiveHello, and the
 * optional LivePaste, LiveNavigate and LiveReload).
 */
export type LiveOutgoing =
  | { t: 'pointer'; phase: PointerPhase; x: number; y: number; button: LiveButton }
  | { t: 'wheel'; x: number; y: number; dx: number; dy: number }
  | { t: 'key'; phase: 'down' | 'up'; key: string; code: string; mods: LiveMod[] }
  | { t: 'text'; text: string }
  | { t: 'done' }
  /** «Взять управление»: the person wants control of a screen in watch */
  | { t: 'take' }
  | { t: 'hello'; w: number; h: number; scale: number }
  /** «Вставить»: the phone's clipboard into the page's focused field, at once */
  | { t: 'paste'; text: string; part: number; parts: number }
  /** the address bar's «Перейти» */
  | { t: 'navigate'; url: string }
  /** ↻ «Обновить страницу» */
  | { t: 'reload' }

/** CONTROL_ONLY are the viewer's messages that go only while the person controls the screen (none in watch). */
export const CONTROL_ONLY: ReadonlySet<LiveOutgoing['t']> = new Set(['pointer', 'wheel', 'key', 'text', 'paste', 'navigate', 'reload'])

/** round4 keeps a normalised coordinate short on the wire. */
const round4 = (v: number) => Math.round(v * 10_000) / 10_000

export type LivePointerMsg = Extract<LiveOutgoing, { t: 'pointer' }>

export function pointerMsg(phase: PointerPhase, p: Point, button: LiveButton = 'left'): LivePointerMsg {
  return { t: 'pointer', phase, x: round4(p.x), y: round4(p.y), button }
}

export function wheelMsg(p: Point, dx: number, dy: number): LiveOutgoing {
  return { t: 'wheel', x: round4(p.x), y: round4(p.y), dx: Math.round(dx), dy: Math.round(dy) }
}

/** modsOf lists the modifiers a keyboard or pointer event holds, in the contract's words. */
export function modsOf(e: Pick<KeyboardEvent, 'shiftKey' | 'ctrlKey' | 'altKey' | 'metaKey'>): LiveMod[] {
  const out: LiveMod[] = []
  if (e.shiftKey) out.push('shift')
  if (e.ctrlKey) out.push('ctrl')
  if (e.altKey) out.push('alt')
  if (e.metaKey) out.push('meta')
  return out
}

export function keyMsg(phase: 'down' | 'up', e: Pick<KeyboardEvent, 'key' | 'code' | 'shiftKey' | 'ctrlKey' | 'altKey' | 'metaKey'>): Extract<LiveOutgoing, { t: 'key' }> {
  return { t: 'key', phase, key: e.key, code: e.code, mods: modsOf(e) }
}

/** utf8Length is the size of s on the wire. */
export const utf8Length = (s: string) => new TextEncoder().encode(s).length

/** textFits says whether s may go as one `text` message: not empty, and at most LIVE_MAX_TEXT_INPUT bytes. */
export const textFits = (s: string) => s.length > 0 && utf8Length(s) <= LIVE_MAX_TEXT_INPUT

/** The most UTF-8 bytes of the text of one part of a paste (contract.LivePastePartBytes). */
export const LIVE_PASTE_PART_BYTES = 6000
/** Room in a message for its `t`, `part` and `parts` around the text. */
const PASTE_FRAME_BYTES = 64

/**
 * pasteMessages is the clipboard's text as `paste` messages (docs/CONTRACT.md "paste"): at most LIVE_PASTE_MAX
 * characters (code points), split on character boundaries into parts of at most LIVE_PASTE_PART_BYTES bytes of UTF-8
 * whose messages, as JSON writes them, keep within LIVE_MAX_TEXT, numbered `part` 1…`parts` in order. `of` is the
 * clipboard's whole length; `cut` says it was longer than LIVE_PASTE_MAX. Empty text is no message.
 */
export function pasteMessages(s: string): { messages: Extract<LiveOutgoing, { t: 'paste' }>[]; of: number; cut: boolean } {
  const all = Array.from(s)
  const chars = all.slice(0, LIVE_PASTE_MAX)
  const texts: string[] = []
  let cur = ''
  let raw = 0
  let encoded = 0
  for (const c of chars) {
    const r = utf8Length(c)
    const e = utf8Length(JSON.stringify(c)) - 2
    if (cur && (raw + r > LIVE_PASTE_PART_BYTES || encoded + e > LIVE_MAX_TEXT - PASTE_FRAME_BYTES)) {
      texts.push(cur)
      cur = ''
      raw = 0
      encoded = 0
    }
    cur += c
    raw += r
    encoded += e
  }
  if (cur) texts.push(cur)
  return { messages: texts.map((text, i) => ({ t: 'paste', text, part: i + 1, parts: texts.length })), of: all.length, cut: all.length > chars.length }
}

// ---------------------------------------------------------------- the state machine

/**
 * The viewer's phases (FORKS.md Part L). `connecting` until the module says it is live or a frame comes; `live` while
 * the person works (with text in the field the page draws it as «typing»); `watching` while the assistant works and the
 * person only sees it (no input goes); the rest are over, each with its own card:
 * - `replaced` (4002): the screen opened on another device; «Открыть здесь» takes it back;
 * - `done`: the person pressed «Готово», or the module says it has what it needed;
 * - `ended` (4000, the module's `ended`, or 4004: an unknown session is one that has already closed, never someone
 *   else's), `expired` (4001), `noaccess` (4003, a malformed address);
 * - `idle` (4008): closed by the hub's limits, «Открыть снова»;
 * - `unavailable` (4009, or the connection lost again and again): «Попробовать снова».
 */
export type LivePhase = 'connecting' | 'live' | 'watching' | 'replaced' | 'done' | 'ended' | 'expired' | 'noaccess' | 'idle' | 'unavailable'

export interface LiveModel {
  phase: LivePhase
  /** the module's last `meta`; none before the first */
  meta?: LiveMeta
  /**
   * the words of the card under the bar: the session's title from the hub's first `session` message, as the module
   * wrote it with its own attribution («Ваш ассистент говорит: «…»»); empty until then. The first one stays.
   */
  words: string
  /** a frame has been drawn in this connection: only that makes the screen live (the module's `live` state does not) */
  framed: boolean
  /** the size in pixels of the last frame drawn, whatever connection drew it: the box keeps its ratio */
  frame?: { w: number; h: number }
  /** connections lost in a row (no close code of the hub's), reset by any message */
  drops: number
  /** 4008 with the reason "idle" (two minutes without a frame or input), not another broken limit */
  idle: boolean
  /**
   * why the screen ended, when the viewer knows it: the module's `ended` reason (endReason), or `gone` for the hub's
   * 4004; never the module's string
   */
  endReason?: LiveEndReason
  /** the module's last state is `watching`: a frame shows the screen view-only, not the person's */
  watch: boolean
  /** the screen has been in watch: «Готово» hands it back to the assistant and the module sends `watching` again */
  fromWatch: boolean
  /** what the viewer asked and waits for: `take` the module's `live`, `done` its `watching` */
  pending?: 'take' | 'done'
  /** the module's `live` came with the reason `handoff`: the assistant asks the person in (the hub's own line) */
  handoff: boolean
  /** the page's focused field (the module's last `focus`), only while the person controls the screen */
  focus?: LiveFocus
  /**
   * the module's last `live`, `waiting` or `watching` came with a restart reason (restartReason): the program behind
   * the screen restarted and the screen goes on (the hub's own line). The next state without one, `take` or «Готово»
   * clears it; a reconnect keeps it.
   */
  restart?: LiveRestart
  /** the last result line (the module's `notice`, or the viewer's own), numbered so a repeat shows again */
  notice?: LiveNotice & { seq: number }
  /** the agent's last click (the module's `tap`), numbered so each one ripples */
  agentTap?: Point & { seq: number }
}

/**
 * Why a screen ended, as far as the viewer knows: `idle`, the module's `ended` reason (docs/CONTRACT.md "Messages"):
 * it closed the person's own screen because nobody used it; `gone`, the hub's 4004: the session had already closed
 * when the viewer came (or meanwhile). Each has the viewer's own text.
 */
export type LiveEndReason = 'idle' | 'gone'

/** endReason maps the module's reason token to one the viewer knows; anything else is none. */
export const endReason = (reason: string): LiveEndReason | undefined => (reason === 'idle' ? 'idle' : undefined)

/**
 * The restart reasons of `live`, `waiting` and `watching` the viewers know: the program behind the screen restarted
 * because a page used too much memory (`memory`) or it crashed (`crash`), and the screen goes on.
 */
export type LiveRestart = 'memory' | 'crash'

/** restartReason maps the module's reason token to a restart the viewer knows; anything else is none. */
export const restartReason = (reason: string): LiveRestart | undefined => (reason === 'memory' || reason === 'crash' ? reason : undefined)

export const initialLive: LiveModel = { phase: 'connecting', words: '', framed: false, drops: 0, idle: false, watch: false, fromWatch: false, handoff: false }

/** How many lost connections in a row the viewer quietly reconnects before it says the module does not answer. */
export const MAX_DROPS = 3

export type LiveEvent =
  /** the hub's `session` message: the session's title */
  | { type: 'session'; title: string }
  | { type: 'meta'; meta: LiveMeta }
  | { type: 'state'; state: LiveState; reason: string }
  /** a frame was drawn, of w × h pixels */
  | { type: 'frame'; w: number; h: number }
  /** the person pressed «Готово»: `done` went to the module */
  | { type: 'done' }
  /** the person pressed «Взять управление»: `take` went to the module */
  | { type: 'take' }
  /** the module's `focus`: the page's focused field, or none */
  | { type: 'focus'; focus: LiveFocus | null }
  /** a result line: the module's `notice`, or the viewer's own */
  | { type: 'notice'; notice: LiveNotice }
  /** the module's `tap`: the agent clicked at x, y */
  | { type: 'tap'; x: number; y: number }
  | { type: 'close'; code: number; reason: string }
  /** a new connection: «Открыть здесь», «Открыть снова», «Попробовать снова», or a quiet reconnect */
  | { type: 'connect' }
  /** the page's address is no session (malformed): nothing connects */
  | { type: 'invalid' }

/** isOver: the phase shows a card instead of the controls. */
export const isOver = (p: LivePhase) => p !== 'connecting' && p !== 'live' && p !== 'watching'

/** canReconnect: a card whose action opens the screen again. */
export const canReconnect = (p: LivePhase) => p === 'replaced' || p === 'idle' || p === 'unavailable'

/** closePhase is the phase a close of the viewer's WebSocket leads to; null for a lost connection worth a reconnect. */
export function closePhase(code: number): LivePhase | null {
  switch (code) {
    case 4000:
      return 'ended'
    case 4001:
      return 'expired'
    case 4002:
      return 'replaced'
    case 4003:
      return 'noaccess'
    case 4004:
      return 'ended'
    case 4008:
      return 'idle'
    case 4009:
      return 'unavailable'
    default:
      // 1001 (the hub stops), 1006 (no close frame: the network, or a refused handshake), anything else.
      return null
  }
}

/** liveReducer moves the viewer between its phases. A card stays until the person asks to connect again. */
export function liveReducer(m: LiveModel, e: LiveEvent): LiveModel {
  switch (e.type) {
    case 'invalid':
      return { ...m, phase: 'noaccess' }
    case 'connect':
      // A new connection keeps the last meta and words: the bar does not flash back to «Подключение…» on a reconnect.
      // One the person asked for on a card starts the count of lost connections again.
      if (m.phase === 'noaccess' || m.phase === 'done' || m.phase === 'ended' || m.phase === 'expired') return m
      return { ...m, phase: 'connecting', framed: false, idle: false, drops: canReconnect(m.phase) ? 0 : m.drops }
  }
  if (isOver(m.phase)) return m
  switch (e.type) {
    case 'session':
      // Only the first: a later one (a reconnect's, or anything else) never changes the words the person read.
      return m.words || !e.title ? { ...m, drops: 0 } : { ...m, words: e.title, drops: 0 }
    case 'meta':
      return { ...m, meta: e.meta, drops: 0 }
    case 'notice':
      // `paste_done` is shown as nothing: the text on the page says it.
      return e.notice.code === 'paste_done' ? m : { ...m, notice: { ...e.notice, seq: (m.notice?.seq ?? 0) + 1 } }
    case 'tap':
      return { ...m, agentTap: { x: e.x, y: e.y, seq: (m.agentTap?.seq ?? 0) + 1 } }
    case 'focus':
      // A field counts only while the person controls the screen: never in watch (the module sends none there).
      return { ...m, focus: e.focus && m.phase === 'live' && !m.watch && !m.pending ? e.focus : undefined, drops: 0 }
    case 'frame':
      return { ...m, phase: m.watch ? 'watching' : 'live', framed: true, frame: m.frame?.w === e.w && m.frame.h === e.h ? m.frame : { w: e.w, h: e.h }, drops: 0 }
    case 'state': {
      if (e.state === 'done') return { ...m, phase: 'done', restart: undefined, focus: undefined, drops: 0 }
      if (e.state === 'ended') return { ...m, phase: 'ended', endReason: endReason(e.reason), restart: undefined, focus: undefined, drops: 0 }
      // A known restart reason shows the hub's line; the next state without one takes it away.
      const restart = restartReason(e.reason)
      // `watching`: view-only, once a frame is drawn; the hand-off line goes.
      if (e.state === 'watching') return { ...m, phase: m.framed ? 'watching' : 'connecting', watch: true, fromWatch: true, pending: undefined, handoff: false, restart, focus: undefined, drops: 0 }
      // `live` or `waiting`: the screen is live only once a frame is drawn (L01 until then, «Готово» off); after one,
      // the last picture stays. Only the known reason `handoff` shows the hub's line; a reconnect's `live` keeps it.
      return {
        ...m,
        phase: m.framed ? 'live' : 'connecting',
        watch: false,
        pending: m.pending === 'take' ? undefined : m.pending,
        handoff: m.handoff || (e.state === 'live' && e.reason === 'handoff'),
        restart,
        drops: 0,
      }
    }
    case 'take':
      return m.phase === 'watching' && !m.pending ? { ...m, pending: 'take', restart: undefined } : m
    case 'done':
      if (m.phase !== 'live' || m.pending) return m
      // A screen that started in watch goes back to it when the module says `watching`; a hand-off one is over.
      return m.fromWatch ? { ...m, pending: 'done', restart: undefined, focus: undefined } : { ...m, phase: 'done', restart: undefined, focus: undefined }
    case 'close': {
      // An unknown session is one that has already closed (just before the viewer came, or meanwhile), with or without
      // a picture shown: never someone else's screen.
      if (e.code === 4004) return { ...m, phase: 'ended', endReason: 'gone', focus: undefined }
      const phase = closePhase(e.code)
      if (phase) return { ...m, phase, idle: phase === 'idle' && e.reason === 'idle', focus: undefined }
      const drops = m.drops + 1
      return drops >= MAX_DROPS ? { ...m, phase: 'unavailable', drops, focus: undefined } : { ...m, phase: 'connecting', framed: false, drops, focus: undefined }
    }
  }
}

/** viewOf is what the page draws: `typing` is `live` with the phone's keyboard up (L03). */
export function viewOf(phase: LivePhase, typing: boolean): LivePhase | 'typing' {
  return phase === 'live' && typing ? 'typing' : phase
}

/** reconnectDelay is the wait before the quiet reconnect after `drops` lost connections: 1 s, 2 s, 4 s. */
export const reconnectDelay = (drops: number) => 1000 * 2 ** Math.max(0, drops - 1)

// ---------------------------------------------------------------- the address

/**
 * splitURL splits the page's address for the bar: the host in the label colour, the rest (path, query, fragment) in
 * the secondary one, with no scheme (as the mock-ups). Something that is no URL with a host is all secondary text.
 * Text only: nothing here is ever a link.
 */
export function splitURL(raw: string): { host: string; rest: string } {
  let u: URL
  try {
    u = new URL(raw)
  } catch {
    return { host: '', rest: raw }
  }
  if (!u.host) return { host: '', rest: raw }
  const rest = (u.pathname === '/' && !u.search && !u.hash ? '' : u.pathname) + u.search + u.hash
  return { host: u.host, rest }
}

/**
 * addressOf is the address bar's short form of the page's address: the host alone, with whether it is https (the
 * lock). Something that is no http(s) URL with a host is shown as it is, with no lock. Text only.
 */
export function addressOf(raw: string): { host: string; secure: boolean } {
  let u: URL
  try {
    u = new URL(raw)
  } catch {
    return { host: raw, secure: false }
  }
  if (!u.host || (u.protocol !== 'https:' && u.protocol !== 'http:')) return { host: raw, secure: false }
  return { host: u.hostname, secure: u.protocol === 'https:' }
}

// ---------------------------------------------------------------- geometry and zoom

export interface Point {
  x: number
  y: number
}

export interface Size {
  width: number
  height: number
}

/** fitBox is the frame's box: a picture of w × h scaled to fit the free area, never past its own pixel size × 2. */
export function fitBox(area: Size, frame: { w: number; h: number }): Size {
  if (area.width <= 0 || area.height <= 0 || frame.w <= 0 || frame.h <= 0) return { width: 0, height: 0 }
  const s = Math.min(area.width / frame.w, area.height / frame.h, 2)
  return { width: Math.floor(frame.w * s), height: Math.floor(frame.h * s) }
}

/**
 * The local zoom of the frame: the picture (the box, `scale` times: 1…MAX_ZOOM) with its top left at (tx, ty) CSS px
 * of the window it shows in. At zoom 1 the window is the box itself; zoomed, it is the whole free area (`area`, the
 * box's own size when none is given), so a zoomed page may use the full height of a phone. Along a side where the
 * picture is smaller than the window it is centred; where it is larger it always covers the window. The page in the
 * module's browser never changes size: a new viewport mid-session would change its fingerprint (FORKS.md Part L).
 */
export interface ZoomView {
  scale: number
  tx: number
  ty: number
}

export const NO_ZOOM: ZoomView = { scale: 1, tx: 0, ty: 0 }
export const MAX_ZOOM = 4
/** The zoom a double tap goes to from the whole frame on its side or on a computer (upright: doubleTapZoom). */
export const DOUBLE_TAP_ZOOM = 2.5

const clamp = (v: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, v))

/** fitSide places a picture side `size` long in a window side `room` long: centred when it fits, else covering it. */
const fitSide = (t: number, size: number, room: number) => (size <= room ? (room - size) / 2 : clamp(t, room - size, 0))

/**
 * clampView keeps the zoom within 1…MAX_ZOOM and the picture placed in the free area: centred along a side it does not
 * fill, covering the area along a side it does (no empty edge shows). At zoom 1 that is the box, centred.
 */
export function clampView(v: ZoomView, box: Size, area: Size = box): ZoomView {
  const scale = clamp(v.scale, 1, MAX_ZOOM)
  return { scale, tx: fitSide(v.tx, box.width * scale, area.width), ty: fitSide(v.ty, box.height * scale, area.height) }
}

/** baseView is the whole frame: zoom 1, the box centred in the free area. */
export const baseView = (box: Size, area: Size = box): ZoomView => clampView(NO_ZOOM, box, area)

/** zoomAt scales the view by factor around p (CSS px of the free area): the page's point under p stays under it. */
export function zoomAt(v: ZoomView, factor: number, p: Point, box: Size, area: Size = box): ZoomView {
  const scale = clamp(v.scale * factor, 1, MAX_ZOOM)
  const k = scale / v.scale
  return clampView({ scale, tx: p.x - (p.x - v.tx) * k, ty: p.y - (p.y - v.ty) * k }, box, area)
}

/** panBy moves a zoomed view by (dx, dy) CSS px. */
export function panBy(v: ZoomView, dx: number, dy: number, box: Size, area: Size = box): ZoomView {
  return clampView({ ...v, tx: v.tx + dx, ty: v.ty + dy }, box, area)
}

/**
 * doubleTapZoom is the zoom of a double tap from the whole frame. Upright (a free area taller than wide, the box at
 * most two thirds of its height), the picture fills the area's height: DOUBLE_TAP_ZOOM would leave empty bands above
 * and below it. On its side, on a computer, or with a page that nearly fills the height already, DOUBLE_TAP_ZOOM.
 */
const doubleTapZoom = (box: Size, area: Size) => (area.height > area.width && box.height > 0 && box.height * 1.5 <= area.height ? area.height / box.height : DOUBLE_TAP_ZOOM)

/** doubleTap zooms in on p from the whole frame (doubleTapZoom), and back to the whole frame from any zoom. */
export function doubleTap(v: ZoomView, p: Point, box: Size, area: Size = box): ZoomView {
  return v.scale > 1 ? baseView(box, area) : zoomAt(baseView(box, area), doubleTapZoom(box, area), p, box, area)
}

/**
 * refitView places a view again in a new free area and the box fitted to it (control taken or handed back, a phone
 * turned): the whole frame is the whole frame of the new area; a zoomed one keeps its zoom, and the page's point under
 * the old area's centre goes under the new one's, then the view is clamped to the new area.
 */
export function refitView(v: ZoomView, from: { box: Size; area: Size }, to: { box: Size; area: Size }): ZoomView {
  if (v.scale <= 1 || from.box.width <= 0 || from.box.height <= 0) return baseView(to.box, to.area)
  const c = toPage({ x: from.area.width / 2, y: from.area.height / 2 }, from.box, v)
  return clampView({ scale: v.scale, tx: to.area.width / 2 - c.x * to.box.width * v.scale, ty: to.area.height / 2 - c.y * to.box.height * v.scale }, to.box, to.area)
}

/**
 * toPage maps a point of the free area (CSS px from its top left, as the screen shows it; the box's own when there is
 * no area) to the page's coordinates, normalised 0..1 over the frame, through the view. Points off the picture clamp
 * to its edge.
 */
export function toPage(p: Point, box: Size, v: ZoomView = NO_ZOOM): Point {
  if (box.width <= 0 || box.height <= 0) return { x: 0, y: 0 }
  return { x: clamp((p.x - v.tx) / v.scale / box.width, 0, 1), y: clamp((p.y - v.ty) / v.scale / box.height, 0, 1) }
}

/** pagePixels converts a movement on the screen (CSS px) into the page's pixels, through the box's size and the zoom. */
export function pagePixels(d: Point, box: Size, frame: { w: number; h: number }, v: ZoomView = NO_ZOOM): Point {
  if (box.width <= 0 || box.height <= 0) return { x: 0, y: 0 }
  return { x: (d.x * frame.w) / box.width / v.scale, y: (d.y * frame.h) / box.height / v.scale }
}

/**
 * fieldOnScreen is a page's rectangle (0..1 over the frame) where the screen shows it: CSS px of the free area, through
 * the view (the picture's top left at tx, ty, scaled).
 */
export function fieldOnScreen(r: { x: number; y: number; w: number; h: number }, box: Size, v: ZoomView): { x: number; y: number; w: number; h: number } {
  const k = v.scale
  return { x: v.tx + r.x * box.width * k, y: v.ty + r.y * box.height * k, w: r.w * box.width * k, h: r.h * box.height * k }
}

/**
 * The scale the keyboard's auto-pan aims for from the whole frame, in CSS px per page pixel: where a page's text reads
 * on a phone (×2.6 on a 366 px wide box of a 1280 px page, as the mock-ups show it).
 */
export const FIELD_SCALE = 0.74

/**
 * fieldView is the view that keeps a page's field readable above the phone's keyboard (JOY part 2 §5): at the person's
 * own zoom if they zoomed, else at FIELD_SCALE (within MAX_ZOOM, and the field at most 90 % of the area's width), with
 * the field's centre across the middle and at 40 % of the area's height, then clamped.
 */
export function fieldView(r: { x: number; y: number; w: number; h: number }, v: ZoomView, box: Size, area: Size, frame: { w: number; h: number }): ZoomView {
  if (box.width <= 0 || box.height <= 0) return v
  const fit = r.w > 0 ? (area.width * 0.9) / (r.w * box.width) : MAX_ZOOM
  const scale = v.scale > 1 ? v.scale : clamp(Math.min((FIELD_SCALE * frame.w) / box.width, fit), 1, MAX_ZOOM)
  const cx = (r.x + r.w / 2) * box.width * scale
  const cy = (r.y + r.h / 2) * box.height * scale
  return clampView({ scale, tx: area.width / 2 - cx, ty: area.height * 0.4 - cy }, box, area)
}

/** wheelPixels is a wheel event's movement in pixels, whatever unit it came in (lines and pages are rare). */
export function wheelPixels(e: Pick<WheelEvent, 'deltaX' | 'deltaY' | 'deltaMode'>, pageHeight = 800): Point {
  const k = e.deltaMode === 1 ? 40 : e.deltaMode === 2 ? pageHeight : 1
  return { x: e.deltaX * k, y: e.deltaY * k }
}
