import { describe, expect, it } from 'vitest'
import {
  addressOf,
  CONTROL_ONLY,
  LIVE_MAX_TEXT,
  LIVE_PASTE_MAX,
  pasteMessages,
  LIVE_PASTE_PART_BYTES,
  fieldOnScreen,
  fieldView,
  FIELD_SCALE,
  focusTraits,
  nearestCorner,
  SENTINEL,
  stickDelay,
  stickKnob,
  stickRate,
  textPieces,
  typedDiff,
  type LiveFocus,
  baseView,
  clampView,
  closePhase,
  doubleTap,
  DOUBLE_TAP_ZOOM,
  fitBox,
  cleanText,
  frameBytes,
  frameFits,
  jpegSize,
  MODULE_ID,
  initialLive,
  isOver,
  isLiveSession,
  keyMsg,
  liveReducer,
  livePath,
  liveSocketURL,
  MAX_DROPS,
  MAX_ZOOM,
  NO_ZOOM,
  pagePixels,
  panBy,
  parseLiveText,
  pointerMsg,
  reconnectDelay,
  refitView,
  splitURL,
  textFits,
  toPage,
  viewOf,
  wheelPixels,
  zoomAt,
  type LiveEvent,
  type LiveModel,
} from './live'

const run = (events: LiveEvent[], from: LiveModel = initialLive) => events.reduce(liveReducer, from)
const meta = { w: 1280, h: 800, title: 'Sklep', url: 'https://shop.example.net/login' }

describe('the address of a session', () => {
  it('takes only the hub’s own session ids', () => {
    expect(isLiveSession('l-0123456789abcdef')).toBe(true)
    for (const bad of ['l-0123456789ABCDEF', 'l-0123456789abcde', 'l-0123456789abcdef0', '../l-0123456789abcdef', '', null, 7]) {
      expect(isLiveSession(bad)).toBe(false)
    }
  })

  it('builds the viewer’s route and its WebSocket on the same origin', () => {
    expect(livePath('browser', 'l-0123456789abcdef')).toBe('/live/browser/l-0123456789abcdef')
    expect(livePath('a/b', 'l-0123456789abcdef')).toBe('/live/a%2Fb/l-0123456789abcdef')
    expect(liveSocketURL({ protocol: 'https:', host: 'hub.example.net' }, 'browser', 'l-0123456789abcdef')).toBe(
      'wss://hub.example.net/api/account/modules/browser/live/l-0123456789abcdef',
    )
    expect(liveSocketURL({ protocol: 'http:', host: 'localhost:8080' }, 'browser', 'l-0123456789abcdef')).toBe(
      'ws://localhost:8080/api/account/modules/browser/live/l-0123456789abcdef',
    )
  })
})

describe('the module’s messages', () => {
  it('reads meta and state, and nothing else', () => {
    expect(parseLiveText(JSON.stringify({ t: 'meta', ...meta }))).toEqual({ t: 'meta', meta })
    expect(parseLiveText('{"t":"session","title":"Your assistant says: “Solve it”"}')).toEqual({ t: 'session', title: 'Your assistant says: “Solve it”' })
    expect(parseLiveText('{"t":"session","title":7}')).toEqual({ t: 'session', title: '' })
    expect(parseLiveText('{"t":"state","state":"live","reason":"Solve the captcha"}')).toEqual({ t: 'state', state: 'live', reason: 'Solve the captcha' })
    expect(parseLiveText('{"t":"state","state":"waiting"}')).toEqual({ t: 'state', state: 'waiting', reason: '' })
    for (const junk of ['', 'nope', '[]', 'null', '"meta"', '{"t":"state","state":"paused"}', '{"t":"pointer","x":1}', '{"state":"live"}']) {
      expect(parseLiveText(junk)).toBeNull()
    }
  })

  it('keeps a meta’s texts as strings and drops a size that is no size', () => {
    expect(parseLiveText('{"t":"meta","w":-1,"h":800,"title":5,"url":{"x":1}}')).toEqual({ t: 'meta', meta: { w: 0, h: 0, title: '', url: '' } })
    expect(parseLiveText('{"t":"meta","w":1280.5,"h":800}')).toEqual({ t: 'meta', meta: { w: 0, h: 0, title: '', url: '' } })
    expect(parseLiveText('{"t":"meta","w":99999,"h":800}')).toEqual({ t: 'meta', meta: { w: 0, h: 0, title: '', url: '' } })
    const long = 'x'.repeat(5000)
    const m = parseLiveText(JSON.stringify({ t: 'meta', w: 1, h: 1, title: long, url: long }))
    expect(m?.t === 'meta' && m.meta.title.length).toBe(2048)
  })

  it('strips control and format characters from every text, bidi overrides included, as CleanTabText (SR3 I3)', () => {
    expect(cleanText('a\u202Eb\u2066c\u200Fd\u0007e\u00ADf\uFEFFg')).toBe('abcdefg')
    // A line break and the zero-width joiners stay.
    expect(cleanText('a\nb\u200Dc\u200Cd')).toBe('a\nb\u200Dc\u200Cd')
    const m = parseLiveText(JSON.stringify({ t: 'meta', w: 1, h: 1, title: 'Bank \u202Etxt.exe', url: 'https://shop.example.net/\u2067x' }))
    expect(m).toEqual({ t: 'meta', meta: { w: 1, h: 1, title: 'Bank txt.exe', url: 'https://shop.example.net/x' } })
    expect(parseLiveText(JSON.stringify({ t: 'session', title: 'Your assistant says: \u202E„x“' }))).toEqual({ t: 'session', title: 'Your assistant says: „x“' })
    expect(parseLiveText(JSON.stringify({ t: 'state', state: 'live', reason: 'a\u0000b' }))).toEqual({ t: 'state', state: 'live', reason: 'ab' })
  })

  it('reads a JPEG’s size from its SOF without decoding, past other segments and fill bytes', () => {
    const head = (marker: number, w: number, h: number) => [0xff, marker, 0x00, 0x11, 0x08, h >> 8, h & 255, w >> 8, w & 255, 3, 1, 0x22, 0, 2, 0x11, 1, 3, 0x11, 1]
    const app0 = [0xff, 0xe0, 0x00, 0x10, ...Array<number>(14).fill(0)]
    const dht = [0xff, 0xc4, 0x00, 0x04, 0, 0]
    expect(jpegSize(new Uint8Array([0xff, 0xd8, ...head(0xc0, 1280, 800)]))).toEqual({ w: 1280, h: 800 })
    expect(jpegSize(new Uint8Array([0xff, 0xd8, ...app0, ...dht, 0xff, ...head(0xc2, 8192, 300)]))).toEqual({ w: 8192, h: 300 })
    expect(jpegSize(new Uint8Array([0xff, 0xd8, 0xff, 0xda, 0, 2]))).toBeNull()
    expect(jpegSize(new Uint8Array([0x89, 0x50, 0x4e, 0x47]))).toBeNull()
    expect(jpegSize(new Uint8Array([0xff, 0xd8, 0xff, 0xc0, 0x00]))).toBeNull()
    expect(frameFits(new Uint8Array([0xff, 0xd8, ...head(0xc0, 4096, 4096)]))).toBe(true)
    expect(frameFits(new Uint8Array([0xff, 0xd8, ...head(0xc0, 4097, 10)]))).toBe(false)
    expect(frameFits(new Uint8Array([0xff, 0xd8, ...head(0xc0, 0, 10)]))).toBe(false)
    expect(frameFits(new Uint8Array([0xff, 0xd8, 0xff, 0xda, 0, 2]))).toBe(false)
  })

  it('takes module ids of the manifest’s form only', () => {
    for (const ok of ['browser', 'my-module2', 'ab']) expect(MODULE_ID.test(ok)).toBe(true)
    for (const bad of ['a', 'Browser', '2fa', 'evil module', 'x'.repeat(32), 'вам-пишет-банк', '../admin']) expect(MODULE_ID.test(bad)).toBe(false)
  })

  it('takes a frame only with its type byte and some JPEG after it', () => {
    expect(frameBytes(new Uint8Array([1, 0xff, 0xd8]).buffer)).toEqual(new Uint8Array([0xff, 0xd8]))
    expect(frameBytes(new Uint8Array([2, 0xff, 0xd8]).buffer)).toBeNull()
    expect(frameBytes(new Uint8Array([1]).buffer)).toBeNull()
    expect(frameBytes(new ArrayBuffer(0))).toBeNull()
  })
})

describe('the viewer’s messages', () => {
  it('sends pointers in normalised coordinates, rounded', () => {
    expect(pointerMsg('down', { x: 0.123456789, y: 1 / 3 })).toEqual({ t: 'pointer', phase: 'down', x: 0.1235, y: 0.3333, button: 'left' })
    expect(pointerMsg('up', { x: 1, y: 0 }, 'right')).toEqual({ t: 'pointer', phase: 'up', x: 1, y: 0, button: 'right' })
  })

  it('sends keys with the modifiers held, in the contract’s words', () => {
    expect(keyMsg('down', { key: 'A', code: 'KeyA', shiftKey: true, ctrlKey: true, altKey: false, metaKey: false })).toEqual({
      t: 'key',
      phase: 'down',
      key: 'A',
      code: 'KeyA',
      mods: ['shift', 'ctrl'],
    })
    expect(keyMsg('up', { key: 'Enter', code: 'Enter', shiftKey: false, ctrlKey: false, altKey: true, metaKey: true }).mods).toEqual(['alt', 'meta'])
  })

  it('lets text go up to 4 KiB of UTF-8, and nothing empty', () => {
    expect(textFits('')).toBe(false)
    expect(textFits('a'.repeat(4096))).toBe(true)
    expect(textFits('a'.repeat(4097))).toBe(false)
    // Two bytes a letter: 2048 fit, 2049 do not.
    expect(textFits('ж'.repeat(2048))).toBe(true)
    expect(textFits('ж'.repeat(2049))).toBe(false)
  })
})

describe('the state machine', () => {
  it('connects, and goes live only with the first frame, whatever the module’s state says', () => {
    expect(initialLive.phase).toBe('connecting')
    expect(run([{ type: 'connect' }, { type: 'meta', meta }]).phase).toBe('connecting')
    const greeted = run([{ type: 'connect' }, { type: 'session', title: 'Solve it' }, { type: 'meta', meta }, { type: 'state', state: 'live', reason: '' }])
    expect(greeted).toMatchObject({ phase: 'connecting', meta, words: 'Solve it' })
    expect(greeted.frame).toBeUndefined()
    expect(liveReducer(greeted, { type: 'frame', w: 1024, h: 768 })).toMatchObject({ phase: 'live', framed: true, frame: { w: 1024, h: 768 } })
  })

  it('takes the box’s size from the frames: a new size replaces it, a reconnect keeps it', () => {
    let m = run([{ type: 'frame', w: 1280, h: 800 }, { type: 'frame', w: 800, h: 1280 }])
    expect(m.frame).toEqual({ w: 800, h: 1280 })
    m = run([{ type: 'close', code: 1006, reason: '' }, { type: 'connect' }], m)
    expect(m).toMatchObject({ phase: 'connecting', framed: false, frame: { w: 800, h: 1280 } })
  })

  it('waits while the module waits before any frame, and keeps the picture after one', () => {
    expect(run([{ type: 'connect' }, { type: 'state', state: 'waiting', reason: '' }]).phase).toBe('connecting')
    expect(run([{ type: 'connect' }, { type: 'frame', w: 1280, h: 800 }, { type: 'state', state: 'waiting', reason: '' }]).phase).toBe('live')
  })

  it('keeps the first session words: a later session message or a state’s reason never changes them', () => {
    expect(run([{ type: 'session', title: 'Solve it' }, { type: 'session', title: 'Other' }, { type: 'state', state: 'live', reason: 'x' }]).words).toBe('Solve it')
    expect(run([{ type: 'session', title: '' }, { type: 'session', title: 'Later' }]).words).toBe('Later')
    expect(run([{ type: 'state', state: 'live', reason: 'Solve it' }]).words).toBe('')
  })

  it('is done when the person presses «Готово» or the module says so, and ended when the module ends', () => {
    const live = run([{ type: 'frame', w: 1280, h: 800 }])
    expect(liveReducer(live, { type: 'done' }).phase).toBe('done')
    expect(liveReducer(initialLive, { type: 'done' }).phase).toBe('connecting')
    expect(liveReducer(live, { type: 'state', state: 'done', reason: '' }).phase).toBe('done')
    expect(liveReducer(live, { type: 'state', state: 'ended', reason: '' }).phase).toBe('ended')
  })

  it('keeps only the ended reasons it knows (idle), never the module’s string, and the close after it changes nothing', () => {
    const live = run([{ type: 'frame', w: 1280, h: 800 }])
    expect(initialLive.endReason).toBeUndefined()
    const idle = liveReducer(live, { type: 'state', state: 'ended', reason: 'idle' })
    expect(idle).toMatchObject({ phase: 'ended', endReason: 'idle' })
    expect(liveReducer(idle, { type: 'close', code: 4000, reason: 'over' })).toMatchObject({ phase: 'ended', endReason: 'idle' })
    // `gone` is the hub's 4004, never a reason of the module's.
    for (const reason of ['', 'Idle', 'idle ', 'The assistant left', 'flood', 'gone']) {
      const m = liveReducer(live, { type: 'state', state: 'ended', reason })
      expect([reason, m.phase, m.endReason]).toEqual([reason, 'ended', undefined])
    }
    // A reason on another state, or a 4000 alone, is no ended reason.
    expect(liveReducer(live, { type: 'state', state: 'done', reason: 'idle' }).endReason).toBeUndefined()
    expect(liveReducer(live, { type: 'state', state: 'live', reason: 'idle' }).endReason).toBeUndefined()
    expect(liveReducer(live, { type: 'close', code: 4000, reason: 'idle' }).endReason).toBeUndefined()
  })

  it('maps every close code of the hub to its card', () => {
    const cases: [number, string | null][] = [
      [4000, 'ended'],
      [4001, 'expired'],
      [4002, 'replaced'],
      [4003, 'noaccess'],
      [4004, 'ended'],
      [4008, 'idle'],
      [4009, 'unavailable'],
      [1000, null],
      [1001, null],
      [1006, null],
      [4999, null],
    ]
    for (const [code, phase] of cases) expect([code, closePhase(code)]).toEqual([code, phase])
    // 4004 is a session that has already closed, before any picture (a fresh viewer) and after one: never no access.
    expect(run([{ type: 'close', code: 4004, reason: '' }])).toMatchObject({ phase: 'ended', endReason: 'gone' })
    expect(run([{ type: 'connect' }, { type: 'close', code: 4004, reason: 'unknown' }])).toMatchObject({ phase: 'ended', endReason: 'gone' })
    expect(run([{ type: 'frame', w: 1280, h: 800 }, { type: 'close', code: 4004, reason: '' }])).toMatchObject({ phase: 'ended', endReason: 'gone' })
    // Only 4004 is gone; 4003 is still no access.
    const refused = run([{ type: 'close', code: 4003, reason: '' }])
    expect([refused.phase, refused.endReason]).toEqual(['noaccess', undefined])
    expect(run([{ type: 'close', code: 4000, reason: '' }]).endReason).toBeUndefined()
    expect(run([{ type: 'frame', w: 1280, h: 800 }, { type: 'close', code: 4008, reason: 'idle' }])).toMatchObject({ phase: 'idle', idle: true })
    expect(run([{ type: 'frame', w: 1280, h: 800 }, { type: 'close', code: 4008, reason: 'flood' }])).toMatchObject({ phase: 'idle', idle: false })
  })

  it('keeps a card whatever comes after it: «Готово» then the module’s close stays done', () => {
    const done = run([{ type: 'frame', w: 1280, h: 800 }, { type: 'done' }])
    for (const e of [{ type: 'close', code: 4000, reason: '' }, { type: 'frame', w: 1280, h: 800 }, { type: 'meta', meta }, { type: 'state', state: 'live', reason: 'x' }] as LiveEvent[]) {
      expect(liveReducer(done, e).phase).toBe('done')
    }
  })

  it('reconnects quietly after a lost connection, and says the module does not answer after a few', () => {
    let m = run([{ type: 'connect' }, { type: 'meta', meta }, { type: 'frame', w: 1280, h: 800 }])
    for (let i = 1; i < MAX_DROPS; i++) {
      m = liveReducer(m, { type: 'close', code: 1006, reason: '' })
      expect(m).toMatchObject({ phase: 'connecting', drops: i, framed: false, meta })
      m = liveReducer(m, { type: 'connect' })
    }
    m = liveReducer(m, { type: 'close', code: 1006, reason: '' })
    expect(m.phase).toBe('unavailable')
    // A message resets the count.
    expect(run([{ type: 'close', code: 1006, reason: '' }, { type: 'connect' }, { type: 'meta', meta }]).drops).toBe(0)
  })

  it('connects again from a card that offers it, with a fresh count; never from the end of the session', () => {
    const unavailable: LiveModel = { ...initialLive, phase: 'unavailable', drops: MAX_DROPS }
    expect(liveReducer(unavailable, { type: 'connect' })).toMatchObject({ phase: 'connecting', drops: 0 })
    expect(liveReducer({ ...initialLive, phase: 'replaced' }, { type: 'connect' }).phase).toBe('connecting')
    expect(liveReducer({ ...initialLive, phase: 'idle', idle: true }, { type: 'connect' })).toMatchObject({ phase: 'connecting', idle: false })
    for (const phase of ['done', 'ended', 'expired', 'noaccess'] as const) expect(liveReducer({ ...initialLive, phase }, { type: 'connect' }).phase).toBe(phase)
  })

  it('shows no access for an address that names no session', () => {
    expect(liveReducer(initialLive, { type: 'invalid' }).phase).toBe('noaccess')
  })

  it('draws typing while the phone’s keyboard is up on a live screen', () => {
    expect(viewOf('live', true)).toBe('typing')
    expect(viewOf('live', false)).toBe('live')
    expect(viewOf('replaced', true)).toBe('replaced')
  })

  it('watches when the module says `watching`: view-only once a frame is drawn, across frames and reconnects', () => {
    expect(parseLiveText('{"t":"state","state":"watching"}')).toEqual({ t: 'state', state: 'watching', reason: '' })
    expect(isOver('watching')).toBe(false)
    const greeted = run([{ type: 'connect' }, { type: 'session', title: '' }, { type: 'meta', meta }, { type: 'state', state: 'watching', reason: '' }])
    expect(greeted).toMatchObject({ phase: 'connecting', watch: true })
    let m = run([{ type: 'frame', w: 1280, h: 800 }, { type: 'frame', w: 800, h: 1280 }], greeted)
    expect(m).toMatchObject({ phase: 'watching', framed: true, frame: { w: 800, h: 1280 } })
    // A frame before the state: control, as today, until `watching` comes.
    expect(run([{ type: 'frame', w: 1280, h: 800 }, { type: 'state', state: 'watching', reason: '' }]).phase).toBe('watching')
    m = run([{ type: 'close', code: 1006, reason: '' }, { type: 'connect' }, { type: 'frame', w: 1280, h: 800 }], m)
    expect(m.phase).toBe('watching')
    // «Готово» does nothing while watching; the person's text is never typing.
    expect(liveReducer(m, { type: 'done' }).phase).toBe('watching')
    expect(viewOf('watching', true)).toBe('watching')
  })

  it('takes control: `take` waits for the module’s `live`, and only then the screen is the person’s', () => {
    const watching = run([{ type: 'state', state: 'watching', reason: '' }, { type: 'frame', w: 1280, h: 800 }])
    const asked = liveReducer(watching, { type: 'take' })
    expect(asked).toMatchObject({ phase: 'watching', pending: 'take' })
    expect(liveReducer(asked, { type: 'take' })).toBe(asked)
    const control = liveReducer(asked, { type: 'state', state: 'live', reason: '' })
    expect(control).toMatchObject({ phase: 'live', watch: false, handoff: false })
    expect(control.pending).toBeUndefined()
    // `take` means nothing on a screen in control or on a card.
    expect(liveReducer(control, { type: 'take' })).toBe(control)
    expect(liveReducer({ ...initialLive, phase: 'ended' }, { type: 'take' }).pending).toBeUndefined()
  })

  it('goes back to watch after «Готово» on a screen that started in watch; a hand-off screen still ends done', () => {
    const control = run([{ type: 'state', state: 'watching', reason: '' }, { type: 'frame', w: 1280, h: 800 }, { type: 'take' }, { type: 'state', state: 'live', reason: '' }])
    const back = liveReducer(control, { type: 'done' })
    expect(back).toMatchObject({ phase: 'live', pending: 'done' })
    expect(liveReducer(back, { type: 'done' })).toBe(back)
    const watching = liveReducer(back, { type: 'state', state: 'watching', reason: '' })
    expect(watching).toMatchObject({ phase: 'watching', watch: true })
    expect(watching.pending).toBeUndefined()
    // The module may still close it as done.
    expect(liveReducer(back, { type: 'state', state: 'done', reason: '' }).phase).toBe('done')
    expect(run([{ type: 'state', state: 'live', reason: '' }, { type: 'frame', w: 1280, h: 800 }, { type: 'done' }]).phase).toBe('done')
  })

  it('shows the hub’s hand-off line for `live` with reason handoff, until the screen goes back to watch', () => {
    const watching = run([{ type: 'state', state: 'watching', reason: '' }, { type: 'frame', w: 1280, h: 800 }])
    const handed = liveReducer(watching, { type: 'state', state: 'live', reason: 'handoff' })
    expect(handed).toMatchObject({ phase: 'live', watch: false, handoff: true })
    // A reconnect's `live` keeps the line; the way back to watch drops it.
    expect(liveReducer(handed, { type: 'state', state: 'live', reason: '' }).handoff).toBe(true)
    expect(run([{ type: 'done' }, { type: 'state', state: 'watching', reason: '' }], handed).handoff).toBe(false)
    expect(initialLive.handoff).toBe(false)
  })

  it('maps only the tokens it knows: other states are dropped, other reasons show no line', () => {
    for (const junk of ['{"t":"state","state":"Watching"}', '{"t":"state","state":"watch"}', '{"t":"state","state":"take"}']) expect(parseLiveText(junk)).toBeNull()
    const watching = run([{ type: 'state', state: 'watching', reason: '' }, { type: 'frame', w: 1280, h: 800 }])
    for (const reason of ['Handoff', 'handoff ', 'Please solve the captcha', 'idle']) {
      const m = liveReducer(watching, { type: 'state', state: 'live', reason })
      expect([reason, m.phase, m.handoff]).toEqual([reason, 'live', false])
    }
    expect(liveReducer(watching, { type: 'state', state: 'watching', reason: 'handoff' }).handoff).toBe(false)
    // No restart line for a reason it does not know, on any state.
    for (const reason of ['Memory', 'memory ', 'crashed', 'oom', 'The page used too much memory', 'handoff', 'idle']) {
      for (const state of ['live', 'waiting', 'watching'] as const) {
        expect([reason, state, liveReducer(watching, { type: 'state', state, reason }).restart]).toEqual([reason, state, undefined])
      }
    }
  })

  it('shows the hub’s restart line for `memory` or `crash` on live, waiting or watching, until the next state, take or «Готово»', () => {
    expect(initialLive.restart).toBeUndefined()
    const live = run([{ type: 'frame', w: 1280, h: 800 }])
    for (const state of ['live', 'waiting', 'watching'] as const) {
      for (const reason of ['memory', 'crash'] as const) {
        expect([state, reason, liveReducer(live, { type: 'state', state, reason }).restart]).toEqual([state, reason, reason])
      }
    }
    // The state does what it does without the reason; a restart is no hand-off.
    const restarted = liveReducer(live, { type: 'state', state: 'live', reason: 'memory' })
    expect(restarted).toMatchObject({ phase: 'live', watch: false, handoff: false, restart: 'memory' })
    expect(liveReducer(live, { type: 'state', state: 'watching', reason: 'crash' })).toMatchObject({ phase: 'watching', watch: true, restart: 'crash' })
    // A reconnect keeps it; the next state without a restart reason clears it, a hand-off's too.
    const back = run([{ type: 'close', code: 1006, reason: '' }, { type: 'connect' }, { type: 'session', title: '' }, { type: 'meta', meta }, { type: 'frame', w: 1280, h: 800 }], restarted)
    expect(back).toMatchObject({ phase: 'live', restart: 'memory' })
    expect(liveReducer(back, { type: 'state', state: 'live', reason: '' }).restart).toBeUndefined()
    expect(liveReducer(back, { type: 'state', state: 'waiting', reason: '' }).restart).toBeUndefined()
    expect(liveReducer(back, { type: 'state', state: 'live', reason: 'handoff' })).toMatchObject({ handoff: true, restart: undefined })
    expect(liveReducer(back, { type: 'state', state: 'done', reason: 'memory' }).restart).toBeUndefined()
    // A later restart replaces the first.
    expect(liveReducer(back, { type: 'state', state: 'live', reason: 'crash' }).restart).toBe('crash')
    // The person's «Готово» clears it, on a hand-off screen and on one that goes back to watch.
    expect(liveReducer(restarted, { type: 'done' })).toMatchObject({ phase: 'done', restart: undefined })
    const watching = run([{ type: 'state', state: 'watching', reason: '' }, { type: 'frame', w: 1280, h: 800 }, { type: 'state', state: 'watching', reason: 'crash' }])
    expect(watching.restart).toBe('crash')
    const control = run([{ type: 'take' }, { type: 'state', state: 'live', reason: '' }, { type: 'state', state: 'live', reason: 'memory' }], watching)
    expect(control).toMatchObject({ phase: 'live', restart: 'memory' })
    expect(liveReducer(control, { type: 'done' })).toMatchObject({ pending: 'done', restart: undefined })
    // And so does `take`; one that means nothing keeps it.
    expect(liveReducer(watching, { type: 'take' })).toMatchObject({ pending: 'take', restart: undefined })
    expect(liveReducer(restarted, { type: 'take' }).restart).toBe('memory')
  })

  it('waits 1, 2, 4 s before the quiet reconnects', () => {
    expect([1, 2, 3].map(reconnectDelay)).toEqual([1000, 2000, 4000])
  })
})

describe('the address in the bar', () => {
  it('drops the scheme, keeps the host apart from the rest', () => {
    expect(splitURL('https://shop.example.net/login?next=/cart')).toEqual({ host: 'shop.example.net', rest: '/login?next=/cart' })
    expect(splitURL('https://shop.example.net/')).toEqual({ host: 'shop.example.net', rest: '' })
    expect(splitURL('https://shop.example.net:8443/a#b')).toEqual({ host: 'shop.example.net:8443', rest: '/a#b' })
    expect(splitURL('http://192.0.2.80:8000/live')).toEqual({ host: '192.0.2.80:8000', rest: '/live' })
  })

  it('shows a host in ASCII, and leaves what is no URL as text', () => {
    expect(splitURL('https://bücher.example.net/x').host).toBe('xn--bcher-kva.example.net')
    expect(splitURL('about:blank')).toEqual({ host: '', rest: 'about:blank' })
    expect(splitURL('<b>not a url</b>')).toEqual({ host: '', rest: '<b>not a url</b>' })
  })
})

describe('the frame’s box and the zoom', () => {
  it('fits the page into the free area, keeping its ratio, never past twice its size', () => {
    expect(fitBox({ width: 1140, height: 580 }, { w: 1280, h: 800 })).toEqual({ width: 928, height: 580 })
    expect(fitBox({ width: 366, height: 1000 }, { w: 1280, h: 800 })).toEqual({ width: 366, height: 228 })
    expect(fitBox({ width: 5000, height: 5000 }, { w: 100, h: 50 })).toEqual({ width: 200, height: 100 })
    expect(fitBox({ width: 0, height: 500 }, { w: 1280, h: 800 })).toEqual({ width: 0, height: 0 })
  })

  const box = { width: 400, height: 250 }

  it('maps a point of the box to the page without a zoom', () => {
    expect(toPage({ x: 200, y: 125 }, box)).toEqual({ x: 0.5, y: 0.5 })
    expect(toPage({ x: 0, y: 0 }, box)).toEqual({ x: 0, y: 0 })
    expect(toPage({ x: 400, y: 250 }, box)).toEqual({ x: 1, y: 1 })
    // Off the picture: clamped to its edge.
    expect(toPage({ x: -10, y: 300 }, box)).toEqual({ x: 0, y: 1 })
  })

  it('maps through the zoom: the page point under a finger is where the picture shows it', () => {
    const v = zoomAt(NO_ZOOM, 2, { x: 100, y: 50 }, box)
    expect(v).toEqual({ scale: 2, tx: -100, ty: -50 })
    // The zoom's centre stays put on the page.
    expect(toPage({ x: 100, y: 50 }, box, v)).toEqual(toPage({ x: 100, y: 50 }, box))
    // A point of the page drawn at screen s = t + scale · u maps back to u.
    const u = { x: 300, y: 200 }
    const s = { x: v.tx + v.scale * u.x, y: v.ty + v.scale * u.y }
    expect(toPage(s, box, v)).toEqual({ x: u.x / box.width, y: u.y / box.height })
  })

  it('zooms between 1 and the maximum, the picture always covering the box', () => {
    expect(zoomAt(NO_ZOOM, 0.5, { x: 10, y: 10 }, box)).toEqual(NO_ZOOM)
    expect(zoomAt(NO_ZOOM, 100, { x: 0, y: 0 }, box).scale).toBe(MAX_ZOOM)
    const v = zoomAt(NO_ZOOM, 2, { x: 400, y: 250 }, box)
    expect(v).toEqual({ scale: 2, tx: -400, ty: -250 })
    expect(clampView({ scale: 2, tx: 50, ty: -9999 }, box)).toEqual({ scale: 2, tx: 0, ty: -250 })
    expect(clampView({ scale: 0.5, tx: 5, ty: 5 }, box)).toEqual(NO_ZOOM)
  })

  it('pans a zoomed frame within its edges', () => {
    const v = { scale: 2, tx: -100, ty: -100 }
    expect(panBy(v, 30, -20, box)).toEqual({ scale: 2, tx: -70, ty: -120 })
    expect(panBy(v, 500, 500, box)).toEqual({ scale: 2, tx: 0, ty: 0 })
    expect(panBy(NO_ZOOM, 50, 50, box)).toEqual(NO_ZOOM)
  })

  it('double-taps in on the point, and out from any zoom', () => {
    const v = doubleTap(NO_ZOOM, { x: 200, y: 125 }, box)
    expect(v.scale).toBe(DOUBLE_TAP_ZOOM)
    expect(toPage({ x: 200, y: 125 }, box, v)).toEqual({ x: 0.5, y: 0.5 })
    expect(doubleTap(v, { x: 10, y: 10 }, box)).toEqual(NO_ZOOM)
  })

  // A phone in portrait: the free area is 366 × 600, the 1280 × 800 page fits as a 366 × 228 box (fitBox).
  const area = { width: 366, height: 600 }
  const strip = { width: 366, height: 228 }

  it('centres the whole frame in the free area, and lets a zoomed one fill all of it', () => {
    expect(baseView(strip, area)).toEqual({ scale: 1, tx: 0, ty: 186 })
    // 2×: taller than the box but not the area, centred up and down, panned across.
    expect(zoomAt(baseView(strip, area), 2, { x: 183, y: 300 }, strip, area)).toEqual({ scale: 2, tx: -183, ty: 72 })
    // 4×: 1464 × 912, the full height of the area, its edges never inside it.
    const v = zoomAt(baseView(strip, area), 4, { x: 183, y: 300 }, strip, area)
    expect(v).toEqual({ scale: 4, tx: -549, ty: -156 })
    expect(clampView({ scale: 4, tx: 50, ty: 50 }, strip, area)).toEqual({ scale: 4, tx: 0, ty: 0 })
    expect(clampView({ scale: 4, tx: -9999, ty: -9999 }, strip, area)).toEqual({ scale: 4, tx: 366 - 1464, ty: 600 - 912 })
    expect(panBy(v, 0, 9999, strip, area).ty).toBe(0)
    // Back to the whole frame, centred again.
    expect(doubleTap(v, { x: 10, y: 10 }, strip, area)).toEqual(baseView(strip, area))
  })

  it('maps a point of the free area to the page exactly through any zoom and pan', () => {
    // Zoom 1: the box's centre is the page's centre; the letterbox above it clamps to the top edge.
    expect(toPage({ x: 183, y: 300 }, strip, baseView(strip, area))).toEqual({ x: 0.5, y: 0.5 })
    expect(toPage({ x: 183, y: 10 }, strip, baseView(strip, area)).y).toBe(0)
    const v = panBy(zoomAt(baseView(strip, area), 3, { x: 100, y: 250 }, strip, area), -40, 25, strip, area)
    // A point of the page drawn at s = t + scale · u maps back to u, wherever the area shows it.
    for (const u of [{ x: 10, y: 20 }, { x: 183, y: 114 }, { x: 300, y: 200 }]) {
      const s = { x: v.tx + v.scale * u.x, y: v.ty + v.scale * u.y }
      const got = toPage(s, strip, v)
      expect(got.x).toBeCloseTo(u.x / strip.width, 10)
      expect(got.y).toBeCloseTo(u.y / strip.height, 10)
    }
    // The point under the fingers stays put while zooming.
    const before = toPage({ x: 120, y: 330 }, strip, v)
    const after = toPage({ x: 120, y: 330 }, strip, zoomAt(v, 1.2, { x: 120, y: 330 }, strip, area))
    expect(after.x).toBeCloseTo(before.x, 10)
    expect(after.y).toBeCloseTo(before.y, 10)
  })

  it('double-taps upright until the picture fills the area’s height; on its side and on a computer 2.5×', () => {
    // Upright: 2.5× would make the 366 × 228 box 570 px tall in the 600 px area, with bands above and below.
    const v = doubleTap(baseView(strip, area), { x: 120, y: 250 }, strip, area)
    expect(v.scale).toBeCloseTo(600 / 228, 10)
    expect(v.ty).toBeCloseTo(0, 10)
    expect(strip.height * v.scale).toBeCloseTo(area.height, 10)
    // Across, the page's point under the finger stays under it; up and down the picture spans the area.
    const p = toPage({ x: 120, y: 250 }, strip, v)
    expect(p.x).toBeCloseTo(toPage({ x: 120, y: 250 }, strip, baseView(strip, area)).x, 10)
    expect(p.y).toBeCloseTo(250 / 600, 10)
    expect(doubleTap(v, { x: 10, y: 10 }, strip, area)).toEqual(baseView(strip, area))
    // On its side the box fills the height already: 2.5× as before. A computer's wide area too.
    const side = { width: 820, height: 268 }
    const sideBox = fitBox(side, { w: 1280, h: 800 })
    expect(doubleTap(baseView(sideBox, side), { x: 410, y: 134 }, sideBox, side).scale).toBe(DOUBLE_TAP_ZOOM)
    const desk = { width: 1140, height: 705 }
    const deskBox = fitBox(desk, { w: 1280, h: 800 })
    expect(doubleTap(baseView(deskBox, desk), { x: 570, y: 352 }, deskBox, desk).scale).toBe(DOUBLE_TAP_ZOOM)
    // Upright, but a page as tall as the area: no near-1× zoom, 2.5× as before.
    const tall = fitBox(area, { w: 390, h: 844 })
    expect(doubleTap(baseView(tall, area), { x: 183, y: 300 }, tall, area).scale).toBe(DOUBLE_TAP_ZOOM)
  })

  it('re-fits a view to a new area: the whole frame fits it again, a zoomed one keeps its zoom and its centre', () => {
    // Upright, control taken: the area loses 80 px (the line and the field), the width-bound box stays.
    const ctl = { width: 366, height: 520 }
    expect(refitView(baseView(strip, area), { box: strip, area }, { box: strip, area: ctl })).toEqual(baseView(strip, ctl))
    const v = zoomAt(baseView(strip, area), 3, { x: 150, y: 280 }, strip, area)
    const centre = toPage({ x: 183, y: 300 }, strip, v)
    const w = refitView(v, { box: strip, area }, { box: strip, area: ctl })
    expect(w.scale).toBe(3)
    const now = toPage({ x: 183, y: 260 }, strip, w)
    expect(now.x).toBeCloseTo(centre.x, 10)
    expect(now.y).toBeCloseTo(centre.y, 10)
    // And back («Готово»): the same place again.
    const back = refitView(w, { box: strip, area: ctl }, { box: strip, area })
    expect(back.scale).toBe(3)
    expect(back.tx).toBeCloseTo(v.tx, 10)
    expect(back.ty).toBeCloseTo(v.ty, 10)
    // On its side the box shrinks with the area: the zoom stays, so does the point under the centre.
    const watchSide = { width: 820, height: 330 }
    const ctlSide = { width: 820, height: 250 }
    const [b0, b1] = [fitBox(watchSide, { w: 1280, h: 800 }), fitBox(ctlSide, { w: 1280, h: 800 })]
    expect(b1.height).toBeLessThan(b0.height)
    const s = zoomAt(baseView(b0, watchSide), 2.5, { x: 380, y: 150 }, b0, watchSide)
    const s1 = refitView(s, { box: b0, area: watchSide }, { box: b1, area: ctlSide })
    expect(s1.scale).toBe(2.5)
    expect(toPage({ x: 410, y: 125 }, b1, s1).x).toBeCloseTo(toPage({ x: 410, y: 165 }, b0, s).x, 10)
    expect(toPage({ x: 410, y: 125 }, b1, s1).y).toBeCloseTo(toPage({ x: 410, y: 165 }, b0, s).y, 10)
    // Near an edge the new area clamps it: the picture still covers it, its bottom on the area's; in an area taller
    // than the picture it is centred.
    expect(refitView({ scale: 3, tx: 0, ty: 600 - 684 }, { box: strip, area }, { box: strip, area: { width: 366, height: 680 } })).toEqual({ scale: 3, tx: 0, ty: 680 - 684 })
    expect(refitView({ scale: 3, tx: 0, ty: 0 }, { box: strip, area }, { box: strip, area: { width: 366, height: 700 } })).toEqual({ scale: 3, tx: 0, ty: 8 })
  })

  it('turns a movement on the screen into the page’s pixels', () => {
    expect(pagePixels({ x: 40, y: 25 }, box, { w: 1280, h: 800 })).toEqual({ x: 128, y: 80 })
    expect(pagePixels({ x: 40, y: 25 }, box, { w: 1280, h: 800 }, { scale: 2, tx: 0, ty: 0 })).toEqual({ x: 64, y: 40 })
  })

  it('reads a wheel in pixels whatever its unit', () => {
    expect(wheelPixels({ deltaX: 0, deltaY: 120, deltaMode: 0 })).toEqual({ x: 0, y: 120 })
    expect(wheelPixels({ deltaX: 1, deltaY: 3, deltaMode: 1 })).toEqual({ x: 40, y: 120 })
    expect(wheelPixels({ deltaX: 0, deltaY: 1, deltaMode: 2 }, 800)).toEqual({ x: 0, y: 800 })
  })
})

// ---------------------------------------------------------------- the phone's keyboard and the scroll stick (JK)

describe('the module’s focus report', () => {
  const live = run([{ type: 'connect' }, { type: 'state', state: 'live', reason: '' }, { type: 'frame', w: 1280, h: 800 }])

  it('reads an editable field: known tokens only, the rectangle clamped into the frame, never a value', () => {
    expect(parseLiveText('{"t":"focus","editable":true,"kind":"email","mode":"email","enter":"next","otp":false,"x":0.19,"y":0.27,"w":0.28,"h":0.05}')).toEqual({
      t: 'focus',
      focus: { kind: 'email', mode: 'email', enter: 'next', otp: false, rect: { x: 0.19, y: 0.27, w: 0.28, h: 0.05 } },
    })
    // An unknown kind is `other`; an unknown inputmode or enterkeyhint is none; a value the module should never send is dropped.
    const odd = parseLiveText('{"t":"focus","editable":true,"kind":"date","mode":"latin","enter":"submit","otp":"yes","x":0.75,"y":-1,"w":0.5,"h":2,"value":"secret"}')
    expect(odd).toEqual({ t: 'focus', focus: { kind: 'other', mode: undefined, enter: undefined, otp: false, rect: { x: 0.75, y: 0, w: 0.25, h: 1 } } })
    expect(JSON.stringify(odd)).not.toContain('secret')
    expect(parseLiveText('{"t":"focus","editable":false}')).toEqual({ t: 'focus', focus: null })
    expect(parseLiveText('{"t":"focus"}')).toEqual({ t: 'focus', focus: null })
  })

  it('keeps a field only while the person controls the screen: never in watch, gone on a state that leaves control', () => {
    const f: LiveFocus = { kind: 'text', otp: false, rect: { x: 0.1, y: 0.1, w: 0.2, h: 0.05 } }
    const focused = liveReducer(live, { type: 'focus', focus: f })
    expect(focused.focus).toBe(f)
    expect(liveReducer(focused, { type: 'focus', focus: null }).focus).toBeUndefined()
    expect(liveReducer(focused, { type: 'state', state: 'watching', reason: '' }).focus).toBeUndefined()
    expect(liveReducer(focused, { type: 'done' }).focus).toBeUndefined()
    expect(liveReducer(focused, { type: 'close', code: 1006, reason: '' }).focus).toBeUndefined()
    const watching = run([{ type: 'state', state: 'watching', reason: '' }], live)
    expect(liveReducer(watching, { type: 'focus', focus: f }).focus).toBeUndefined()
  })
})

describe('the hidden field’s traits', () => {
  const f = (kind: LiveFocus['kind'], extra: Partial<LiveFocus> = {}): LiveFocus => ({ kind, otp: false, rect: { x: 0, y: 0, w: 0.1, h: 0.1 }, ...extra })

  it('picks the keyboard of the page’s field', () => {
    expect(focusTraits(f('email'))).toEqual({ type: 'text', inputMode: 'email', autoComplete: 'email', enterKeyHint: undefined })
    expect(focusTraits(f('tel'))).toMatchObject({ type: 'text', inputMode: 'tel', autoComplete: 'tel' })
    expect(focusTraits(f('number'))).toMatchObject({ type: 'text', inputMode: 'decimal', autoComplete: 'off' })
    expect(focusTraits(f('url'))).toMatchObject({ inputMode: 'url', autoComplete: 'url' })
    expect(focusTraits(f('search'))).toMatchObject({ type: 'search', inputMode: 'search', enterKeyHint: 'search' })
    expect(focusTraits(f('textarea'))).toMatchObject({ type: 'text', enterKeyHint: 'enter' })
    // A password: secure entry and nothing of the phone's memory.
    expect(focusTraits(f('password'))).toEqual({ type: 'password', inputMode: 'text', autoComplete: 'off', enterKeyHint: undefined })
    // A one-time code: the number pad and the SMS code's suggestion.
    expect(focusTraits(f('text', { otp: true }))).toMatchObject({ type: 'text', inputMode: 'numeric', autoComplete: 'one-time-code' })
    // The field's own inputmode and enterkeyhint win.
    expect(focusTraits(f('text', { mode: 'numeric', enter: 'go' }))).toMatchObject({ inputMode: 'numeric', enterKeyHint: 'go' })
    // ⌨ by hand, with no field: plain text.
    expect(focusTraits(undefined)).toEqual({ type: 'text', inputMode: 'text', autoComplete: 'off', enterKeyHint: undefined })
  })
})

describe('the live typing', () => {
  it('turns each change of the hidden field into Backspaces and text, character by character', () => {
    expect(typedDiff(SENTINEL, SENTINEL + 'a')).toEqual({ back: 0, text: 'a' })
    // A Backspace on the "empty" field deletes the sentinel.
    expect(typedDiff(SENTINEL, '')).toEqual({ back: 1, text: '' })
    // An IME's word in progress, then a keyboard's replacement of it.
    expect(typedDiff(SENTINEL + 'пр', SENTINEL + 'при')).toEqual({ back: 0, text: 'и' })
    expect(typedDiff(SENTINEL + 'teh', SENTINEL + 'the ')).toEqual({ back: 2, text: 'he ' })
    // An emoji is one character, not two code units.
    expect(typedDiff(SENTINEL + '👍', SENTINEL)).toEqual({ back: 1, text: '' })
    expect(typedDiff(SENTINEL, SENTINEL + 'paste me')).toEqual({ back: 0, text: 'paste me' })
  })

  it('cuts a long paste into pieces that each fit one text message', () => {
    expect(textPieces('abc')).toEqual(['abc'])
    const long = '😀'.repeat(2500)
    const pieces = textPieces(long)
    expect(pieces.join('')).toBe(long)
    for (const p of pieces) expect(new TextEncoder().encode(p).length).toBeLessThanOrEqual(4096)
  })
})

describe('the scroll stick', () => {
  it('scrolls nothing in the dead zone, then 2 + 22·u² notches a second along each axis, 24 at the full pull', () => {
    expect(stickRate(0)).toBe(0)
    expect(stickRate(6)).toBe(0)
    expect(stickRate(-6)).toBe(0)
    expect(stickRate(6.01)).toBeCloseTo(2, 2)
    expect(stickRate(19)).toBeCloseTo(2 + 22 * 0.25, 6)
    expect(stickRate(-32)).toBe(24)
    expect(stickRate(80)).toBe(24)
  })

  it('jitters each notch’s interval by ±15 %, never faster than the hub’s 60 messages a second', () => {
    expect(stickDelay(10, 0.5)).toBe(100)
    expect(stickDelay(10, 0)).toBeCloseTo(85, 6)
    expect(stickDelay(10, 1)).toBeCloseTo(115, 6)
    expect(stickDelay(24, 0)).toBeGreaterThan(1000 / 30)
  })

  it('keeps the knob within its travel and snaps a moved stick to the nearest corner', () => {
    expect(stickKnob({ x: 3, y: 4 })).toEqual({ x: 3, y: 4 })
    const k = stickKnob({ x: 0, y: 100 })
    expect(k).toEqual({ x: 0, y: 32 })
    const size = { width: 366, height: 600 }
    expect(nearestCorner({ x: 300, y: 500 }, size)).toBe('br')
    expect(nearestCorner({ x: 20, y: 500 }, size)).toBe('bl')
    expect(nearestCorner({ x: 300, y: 20 }, size)).toBe('tr')
    expect(nearestCorner({ x: 20, y: 20 }, size)).toBe('tl')
  })
})

describe('the auto-pan above the keyboard', () => {
  const frame = { w: 1280, h: 800 }
  const box = { width: 366, height: 228 }
  const area = { width: 366, height: 300 }
  const rect = { x: 0.19, y: 0.27, w: 0.28, h: 0.05 }

  it('zooms the whole frame to where text reads and puts the field at 40 % of the area’s height, centred across', () => {
    const v = fieldView(rect, baseView(box, area), box, area, frame)
    // ×2.6 on a phone upright, as the mock-ups.
    expect(v.scale).toBeCloseTo((FIELD_SCALE * 1280) / 366, 6)
    expect(v.scale).toBeCloseTo(2.6, 1)
    const r = fieldOnScreen(rect, box, v)
    expect(r.x + r.w / 2).toBeCloseTo(area.width / 2, 6)
    expect(r.y + r.h / 2).toBeCloseTo(area.height * 0.4, 6)
  })

  it('keeps the person’s own zoom, stays within the picture, the zoom’s cap and the area’s width', () => {
    expect(fieldView(rect, { scale: 3.5, tx: 0, ty: 0 }, box, area, frame).scale).toBe(3.5)
    // A field in the page's top left corner: the picture's corner stays at the area's.
    expect(fieldView({ x: 0, y: 0, w: 0.1, h: 0.03 }, baseView(box, area), box, area, frame)).toMatchObject({ tx: 0, ty: 0 })
    // A wide field zooms only until it fills 90 % of the width.
    expect(fieldView({ x: 0.1, y: 0.5, w: 0.8, h: 0.05 }, baseView(box, area), box, area, frame).scale).toBeCloseTo(0.9 / 0.8, 6)
    // A phone on its side with the keyboard up: a tiny box, the zoom's cap.
    const small = { width: 134, height: 84 }
    expect(fieldView(rect, baseView(small, { width: 820, height: 84 }), small, { width: 820, height: 84 }, frame).scale).toBe(4)
    // A tablet's wide box needs little zoom.
    const wide = { width: 800, height: 500 }
    expect(fieldView(rect, baseView(wide, { width: 800, height: 700 }), wide, { width: 800, height: 700 }, frame).scale).toBeCloseTo((FIELD_SCALE * 1280) / 800, 6)
  })
})

describe('paste, address, reload, the agent’s tap and notices (LIVE-SPEC)', () => {
  it('reads the agent’s tap, clamped into the frame, and nothing that is not the agent’s', () => {
    expect(parseLiveText('{"t":"tap","x":0.42,"y":0.31,"by":"agent"}')).toEqual({ t: 'tap', x: 0.42, y: 0.31 })
    expect(parseLiveText('{"t":"tap","x":1.7,"y":-2,"by":"agent"}')).toEqual({ t: 'tap', x: 1, y: 0 })
    expect(parseLiveText('{"t":"tap","x":0.4,"y":0.3}')).toBeNull()
    expect(parseLiveText('{"t":"tap","x":0.4,"y":0.3,"by":"person"}')).toBeNull()
    expect(parseLiveText('{"t":"tap","x":"0.4","y":0.3,"by":"agent"}')).toBeNull()
  })

  it('reads the notices it knows, with their counts, and drops any other code', () => {
    expect(parseLiveText('{"t":"notice","code":"paste_partial","n":150,"of":3000}')).toEqual({ t: 'notice', notice: { code: 'paste_partial', n: 150, of: 3000 } })
    expect(parseLiveText('{"t":"notice","code":"address_refused"}')).toEqual({ t: 'notice', notice: { code: 'address_refused', n: 0, of: 0 } })
    expect(parseLiveText('{"t":"notice","code":"nothing_focused","n":-1,"of":1.5}')).toEqual({ t: 'notice', notice: { code: 'nothing_focused', n: 0, of: 0 } })
    expect(parseLiveText('{"t":"notice","code":"paste_done","n":7,"of":7}')).toEqual({ t: 'notice', notice: { code: 'paste_done', n: 7, of: 7 } })
    expect(parseLiveText('{"t":"notice","code":"navigate_failed"}')).toEqual({ t: 'notice', notice: { code: 'navigate_failed', n: 0, of: 0 } })
    expect(parseLiveText('{"t":"notice","code":"clipboard"}')).toBeNull()
    expect(parseLiveText('{"t":"notice","code":"Your bank wants <b>you</b>"}')).toBeNull()
  })

  it('sends a short clipboard as part 1 of 1, and a long one in ordered parts that each fit a message', () => {
    expect(pasteMessages('Всем привет!')).toEqual({ messages: [{ t: 'paste', text: 'Всем привет!', part: 1, parts: 1 }], of: 12, cut: false })
    expect(pasteMessages('')).toEqual({ messages: [], of: 0, cut: false })
    const bytes = (m: object) => new TextEncoder().encode(JSON.stringify(m)).length
    // A whole 20 000-character Cyrillic paste (40 000 bytes): parts of at most 6000 bytes, in order, all of it.
    const long = 'ж'.repeat(20000)
    const { messages, of, cut } = pasteMessages(long)
    expect(of).toBe(20000)
    expect(cut).toBe(false)
    expect(messages.length).toBe(7)
    messages.forEach((m, i) => {
      expect(m.part).toBe(i + 1)
      expect(m.parts).toBe(7)
      expect(new TextEncoder().encode(m.text).length).toBeLessThanOrEqual(LIVE_PASTE_PART_BYTES)
      expect(bytes(m)).toBeLessThan(LIVE_MAX_TEXT)
    })
    expect(messages.map((m) => m.text).join('')).toBe(long)
    // An emoji (two UTF-16 units) is never split; text JSON escapes goes in smaller parts that still fit.
    const emoji = pasteMessages('😀'.repeat(5000)).messages
    for (const m of emoji) expect(Array.from(m.text).every((c) => c === '😀')).toBe(true)
    for (const m of pasteMessages('"\u0001'.repeat(4000)).messages) expect(bytes(m)).toBeLessThanOrEqual(LIVE_MAX_TEXT)
    // Past LIVE_PASTE_MAX characters only the first go, and it says so.
    const over = pasteMessages('a'.repeat(LIVE_PASTE_MAX + 5))
    expect(over.cut).toBe(true)
    expect(over.of).toBe(LIVE_PASTE_MAX + 5)
    expect(over.messages.map((m) => m.text).join('').length).toBe(LIVE_PASTE_MAX)
  })

  it('shows the address bar’s domain, with the lock only for https', () => {
    expect(addressOf('https://shop.example.net/login?next=/cart')).toEqual({ host: 'shop.example.net', secure: true })
    expect(addressOf('http://4pda.to:8080/forum')).toEqual({ host: '4pda.to', secure: false })
    expect(addressOf('about:blank')).toEqual({ host: 'about:blank', secure: false })
    expect(addressOf('not a url')).toEqual({ host: 'not a url', secure: false })
  })

  it('numbers each notice and each agent tap, stays silent for paste_done, and sends the new input only in control', () => {
    let m = liveReducer({ ...initialLive, phase: 'live', framed: true }, { type: 'notice', notice: { code: 'address_refused', n: 0, of: 0 } })
    expect(m.notice).toEqual({ code: 'address_refused', n: 0, of: 0, seq: 1 })
    m = liveReducer(m, { type: 'notice', notice: { code: 'address_refused', n: 0, of: 0 } })
    expect(m.notice?.seq).toBe(2)
    expect(liveReducer(m, { type: 'notice', notice: { code: 'paste_done', n: 3, of: 3 } })).toBe(m)
    m = liveReducer(m, { type: 'tap', x: 0.5, y: 0.25 })
    m = liveReducer(m, { type: 'tap', x: 0.5, y: 0.25 })
    expect(m.agentTap).toEqual({ x: 0.5, y: 0.25, seq: 2 })
    const over = { ...initialLive, phase: 'ended' as const }
    expect(liveReducer(over, { type: 'tap', x: 0.5, y: 0.5 })).toBe(over)
    for (const t of ['paste', 'navigate', 'reload', 'pointer', 'wheel', 'key', 'text'] as const) expect(CONTROL_ONLY.has(t)).toBe(true)
    for (const t of ['done', 'take', 'hello'] as const) expect(CONTROL_ONLY.has(t)).toBe(false)
  })
})
