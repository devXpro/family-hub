import { configure, i18n, type Me } from '@devxpro/mcp-gatekeeper-ui'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { HouseHeart } from 'lucide-react'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import { baseView, fieldOnScreen, fieldView } from '@/lib/live'
import { qk } from '@/lib/queries'
import type { FHAccount } from '@/lib/types'
import { LivePage } from './LivePage'

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })
beforeAll(async () => {
  await i18n.changeLanguage('en')
})

const SESSION = 'l-0123456789abcdef'
const META = { t: 'meta', w: 1280, h: 800, title: 'Sklep Przykład — logowanie', url: 'https://shop.example.net/login?next=/cart' }

/** FakeSocket stands in for the browser's WebSocket: the test plays the hub. */
class FakeSocket {
  static CONNECTING = 0
  static OPEN = 1
  static CLOSING = 2
  static CLOSED = 3
  static all: FakeSocket[] = []
  readyState = 0
  binaryType = 'blob'
  sent: Record<string, unknown>[] = []
  closedWith?: number
  onopen: ((e: Event) => void) | null = null
  onmessage: ((e: { data: unknown }) => void) | null = null
  onclose: ((e: { code: number; reason: string }) => void) | null = null
  url: string
  constructor(url: string) {
    this.url = url
    FakeSocket.all.push(this)
  }
  send(data: string) {
    this.sent.push(JSON.parse(data) as Record<string, unknown>)
  }
  close(code = 1000) {
    this.closedWith = code
    this.readyState = 3
  }
  // The hub's side.
  open() {
    act(() => {
      this.readyState = 1
      this.onopen?.(new Event('open'))
    })
  }
  text(msg: unknown) {
    act(() => this.onmessage?.({ data: JSON.stringify(msg) }))
  }
  binary(bytes: number[]) {
    act(() => this.onmessage?.({ data: new Uint8Array(bytes).buffer }))
  }
  shut(code: number, reason = '') {
    act(() => {
      this.readyState = 3
      this.onclose?.({ code, reason })
    })
  }
  /** what the viewer sent, without its hello */
  get input() {
    return this.sent.filter((m) => m.t !== 'hello')
  }
}

/** jpeg is the head of a JPEG of w × h pixels: SOI, then a baseline SOF0 with three components. */
const jpeg = (w: number, h: number) => [0xff, 0xd8, 0xff, 0xc0, 0x00, 0x11, 0x08, h >> 8, h & 255, w >> 8, w & 255, 0x03, 1, 0x22, 0, 2, 0x11, 1, 3, 0x11, 1]
/** frame is a frame message of the module: the type byte, the JPEG's head, and a tag byte to tell frames apart. */
const frame = (w = 1280, h = 800, tag = 0) => [1, ...jpeg(w, h), tag]

const last = () => FakeSocket.all[FakeSocket.all.length - 1]

/** socket waits for the viewer's next connection (it opens a tick after the page mounts). */
async function socket(n = FakeSocket.all.length + 1) {
  await waitFor(() => expect(FakeSocket.all.length).toBe(n))
  return last()
}

/** mount renders the viewer at `at` with the person signed in (or not). */
function mount({ at = `/live/browser/${SESSION}`, signedIn = true } = {}) {
  vi.spyOn(globalThis, 'fetch').mockImplementation(async () => new Response('{}', { status: 200, headers: { 'content-type': 'application/json' } }))
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  if (signedIn) {
    qc.setQueryData<Me>(qk.me, { person: { id: 'per_1', name: 'Alice', role: 'owner', superadmin: false }, account: { id: 'acc_1', name: 'Example family' } })
  } else {
    vi.mocked(globalThis.fetch).mockImplementation(async () => new Response(JSON.stringify({ error: 'no_session', message: 'sign in' }), { status: 401, headers: { 'content-type': 'application/json' } }))
  }
  qc.setQueryData<FHAccount>(qk.account, {
    id: 'acc_1',
    name: 'Example family',
    members: [],
    invites: [],
    modules: [
      {
        id: 'browser',
        name: 'Browser',
        description: '',
        enabled: true,
        configured: true,
        healthy: true,
        mcp_url: 'https://hub.example.com/mcp/browser',
        tab: { title: { en: 'Browser', ru: 'Браузер' }, icon: 'globe', pinned: true },
      },
    ],
  } as FHAccount)
  render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={[at]}>
        <Routes>
          <Route path="live/:module/:session" element={<LivePage />} />
          <Route path="tab/:id" element={<p>Tab page</p>} />
          <Route path="login" element={<p>Sign-in page</p>} />
        </Routes>
        <Where />
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

/** live renders the viewer and opens the hub's side once it connects. */
async function live() {
  mount()
  const s = await socket()
  s.open()
  return s
}

function Where() {
  const l = useLocation()
  return <output aria-label="path">{l.pathname + l.search}</output>
}

const WORDS = 'Your assistant says: “Solve the captcha and tap Done”'

/** goLive is the hub's session message, the module's greeting (meta, the live state), then its first frame. */
async function goLive(s: FakeSocket) {
  s.text({ t: 'session', title: WORDS })
  s.text(META)
  s.text({ t: 'state', state: 'live' })
  s.binary(frame())
  await waitFor(() => expect(state()).toBe('live'))
}

const state = () => document.querySelector('[data-live-state]')?.getAttribute('data-live-state')
const frameBox = () => screen.getByRole('application', { name: 'Browser screen' })

beforeEach(() => {
  FakeSocket.all = []
  vi.stubGlobal('WebSocket', FakeSocket)
  // jsdom decodes and draws nothing: every frame is a 1280 × 800 picture.
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue({ drawImage: vi.fn() } as unknown as CanvasRenderingContext2D)
  vi.stubGlobal('createImageBitmap', vi.fn(async () => ({ width: 1280, height: 800, close: vi.fn() })))
})
afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe('the screen viewer', () => {
  it('connects to the session’s WebSocket, says hello, and shows the module’s name before its meta', async () => {
    const s = await live()
    expect(s.url).toBe(`ws://localhost:3000/api/account/modules/browser/live/${SESSION}`)
    expect(s.binaryType).toBe('arraybuffer')
    expect(s.sent[0]).toMatchObject({ t: 'hello' })
    expect(state()).toBe('connecting')
    expect(screen.getByText('Browser')).toBeInTheDocument()
    expect(screen.getAllByText('Connecting…').length).toBeGreaterThan(0)
    expect(screen.getByRole('button', { name: 'Done' })).toBeDisabled()
  })

  it('draws the session’s words, the page’s title and its address strictly as text, the words without a prefix', async () => {
    const s = await live()
    s.text({ t: 'session', title: '<script>alert(1)</script> „Done“' })
    s.text({ ...META, title: '<img src=x onerror=alert(1)>', url: 'https://shop.example.net/<b>x</b>' })
    s.text({ t: 'state', state: 'live', reason: 'not drawn' })
    s.binary(frame())
    await waitFor(() => expect(state()).toBe('live'))
    expect(screen.getByText('<img src=x onerror=alert(1)>')).toBeInTheDocument()
    // The address bar shows the domain; the full address (as the URL writes it) only when the person edits it.
    expect(screen.getByText('shop.example.net')).toBeInTheDocument()
    expect(screen.queryByText('/%3Cb%3Ex%3C/b%3E')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: /^Page address/ }))
    expect(screen.getByRole('textbox', { name: 'Page address' })).toHaveValue('https://shop.example.net/<b>x</b>')
    fireEvent.keyDown(screen.getByRole('textbox', { name: 'Page address' }), { key: 'Escape' })
    expect(screen.getByText('<script>alert(1)</script> „Done“').tagName).toBe('P')
    expect(screen.queryByText('not drawn')).toBeNull()
    expect(document.querySelector('img[src=x], script, b')).toBeNull()
    expect(screen.getAllByText('Connected').length).toBeGreaterThan(0)
    expect(screen.getByRole('button', { name: 'Done' })).toBeEnabled()
  })

  it('stays in L01 until the first frame: the module’s name, «Connecting…», «Done» off; the frame’s own size then', async () => {
    const s = await live()
    s.text({ t: 'session', title: WORDS })
    s.text({ ...META, w: 3000, h: 3000 })
    s.text({ t: 'state', state: 'live' })
    expect(state()).toBe('connecting')
    expect(screen.getByText('Browser')).toBeInTheDocument()
    expect(screen.queryByText(META.title)).toBeNull()
    expect(screen.queryByText('Connected')).toBeNull()
    expect(screen.getByRole('button', { name: 'Done' })).toBeDisabled()
    expect(screen.getAllByText('Connecting…').length).toBeGreaterThan(1)
    s.binary(frame())
    await waitFor(() => expect(state()).toBe('live'))
    expect(screen.getByText(META.title)).toBeInTheDocument()
    expect(screen.getByText('shop.example.net')).toBeInTheDocument()
    expect(screen.queryByText(/https:/)).toBeNull()
    expect(screen.getByRole('button', { name: 'Done' })).toBeEnabled()
  })

  it('takes the words only from the hub’s first message: a later session message changes nothing', async () => {
    const s = await live()
    s.text({ t: 'session', title: 'First words' })
    s.text({ t: 'session', title: 'Second words' })
    expect(screen.getByText('First words')).toBeInTheDocument()
    expect(screen.queryByText('Second words')).toBeNull()
  })

  it('takes no words from a session message that is not the connection’s first', async () => {
    const s = await live()
    s.text(META)
    s.text({ t: 'session', title: 'Late words' })
    expect(screen.queryByText('Late words')).toBeNull()
  })

  it('draws the words while the module has not answered yet', async () => {
    const s = await live()
    s.text({ t: 'session', title: WORDS })
    expect(state()).toBe('connecting')
    // The module's attribution is the secondary lead; the words follow in the primary colour (R7 m1).
    const lead = screen.getByText('Your assistant says:')
    expect(lead).toHaveClass('text-label-2')
    expect(lead.parentElement).toHaveTextContent(WORDS)
    expect(lead.parentElement).toHaveClass('text-label')
  })

  it('keeps the words card’s place when there are no words, so the frame box does not move', async () => {
    await live()
    const card = document.querySelector('main > div')
    expect(card).toHaveClass('invisible')
    expect(card).toHaveAttribute('aria-hidden', 'true')
  })

  it('has no text bar (T1): no field, no hint, the frame runs to the page’s bottom; a computer has no stick or ⌨', async () => {
    const s = await live()
    await goLive(s)
    expect(document.querySelector('footer')).toBeNull()
    expect(screen.queryByRole('textbox', { hidden: true })).toBeNull()
    expect(screen.queryByRole('group', { name: 'Page scroll' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Keyboard' })).toBeNull()
    expect(document.querySelector('[data-live-state]')).toHaveClass('pb-[env(safe-area-inset-bottom)]')
    // A computer's focus report changes nothing: its keys go through the frame as ever.
    s.text({ t: 'focus', editable: true, kind: 'text', x: 0.1, y: 0.1, w: 0.2, h: 0.05 })
    expect(state()).toBe('live')
  })

  it('sends done with «Done», shows the done card and leads back to the module', async () => {
    const user = userEvent.setup()
    const s = await live()
    await goLive(s)
    await user.click(screen.getByRole('button', { name: 'Done' }))
    expect(s.input).toEqual([{ t: 'done' }])
    expect(state()).toBe('done')
    expect(screen.getByRole('heading', { name: 'Done' })).toBeInTheDocument()
    expect(screen.getByText('Your assistant carries on.')).toBeInTheDocument()
    // The module closes afterwards: the card stays.
    s.shut(4000)
    expect(state()).toBe('done')
    await user.click(screen.getByRole('link', { name: 'Back to Browser' }))
    expect(screen.getByLabelText('path')).toHaveTextContent('/tab/browser')
  })

  it.each([
    [4000, '', 'ended', 'Screen closed', 'Your assistant managed by itself.', 'Back to Browser'],
    [4001, '', 'expired', 'Time’s up', 'If you still need it, ask your assistant again.', 'Back to Browser'],
    [4003, '', 'noaccess', 'No access', 'You don’t have access to this screen.', 'Back to Browser'],
    // An unknown session after a picture: it ended meanwhile.
    [4004, '', 'ended', 'Screen closed', 'This screen has already closed. Open it again if you still need it.', 'Back to Browser'],
    [4008, 'idle', 'idle', 'Screen closed', 'Two minutes without any action. Open it again if you still need it.', 'Open again'],
    [4009, '', 'unavailable', 'Browser isn’t answering', 'Try again in a minute. If that doesn’t help, tell your administrator.', 'Try again'],
  ])('shows the card of close code %i %s', async (code, reason, phase, title, text, action) => {
    const s = await live()
    await goLive(s)
    s.shut(code, reason)
    expect(state()).toBe(phase)
    expect(screen.getByRole('heading', { name: title })).toBeInTheDocument()
    expect(screen.getByText(text)).toBeInTheDocument()
    // One tinted action (D-B4).
    const action_ = screen.getByRole(action.startsWith('Back') ? 'link' : 'button', { name: action })
    expect(action_.className).toContain('bg-accent-tint')
    // The frame box keeps its place under the card.
    expect(screen.getByRole('application', { hidden: true })).toBeInTheDocument()
    // The controls hide but keep their place.
    expect(screen.getByRole('button', { name: 'Done', hidden: true }).parentElement).toHaveClass('invisible')
  })

  it('says the screen closed for nobody using it when the module ends it with reason idle (FIXES-j1 2)', async () => {
    const s = await live()
    await goLive(s)
    s.text({ t: 'state', state: 'ended', reason: 'idle' })
    s.shut(4000, 'over')
    expect(state()).toBe('ended')
    expect(screen.getByRole('heading', { name: 'Screen closed' })).toBeInTheDocument()
    expect(screen.getByText('Nothing happened for a while. Open the screen again if you still need it.')).toBeInTheDocument()
    expect(screen.queryByText('Your assistant managed by itself.')).toBeNull()
    expect(screen.getByRole('link', { name: 'Back to Browser' })).toBeInTheDocument()
    // The grey pause glyph of the hub's own idle card (R7), not the ended card's stop; its one action stays «Back».
    const glyph = screen.getByRole('heading', { name: 'Screen closed' }).closest('[role=status]')?.querySelector('svg')
    expect(glyph?.getAttribute('class')).toContain('circle-pause')
    expect(glyph?.getAttribute('class')).toContain('text-label-2')
    expect(screen.queryByRole('button', { name: 'Open again' })).toBeNull()
  })

  it('keeps «managed by itself» for an ended reason it does not know, and never shows the module’s string', async () => {
    const s = await live()
    await goLive(s)
    s.text({ t: 'state', state: 'ended', reason: 'The module says hi' })
    expect(screen.getByText('Your assistant managed by itself.')).toBeInTheDocument()
    expect(screen.queryByText(/The module says hi/)).toBeNull()
    const glyph = screen.getByRole('heading', { name: 'Screen closed' }).closest('[role=status]')?.querySelector('svg')
    expect(glyph?.getAttribute('class')).toContain('circle-stop')
  })

  it('shows the idle text in Russian exactly as decided', async () => {
    await i18n.changeLanguage('ru')
    try {
      const s = await live()
      await goLive(s)
      s.text({ t: 'state', state: 'ended', reason: 'idle' })
      expect(screen.getByRole('heading', { name: 'Экран закрыт' })).toBeInTheDocument()
      expect(screen.getByText('Долго не было действий. Если ещё нужно, откройте экран снова.')).toBeInTheDocument()
    } finally {
      await i18n.changeLanguage('en')
    }
  })

  it('says an unknown session before any picture has already closed, never that it is someone else’s', async () => {
    const s = await live()
    s.shut(4004, 'unknown')
    expect(state()).toBe('ended')
    expect(screen.getByRole('heading', { name: 'Screen closed' })).toBeInTheDocument()
    expect(screen.getByText('This screen has already closed. Open it again if you still need it.')).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'No access' })).toBeNull()
    expect(screen.queryByText(/another person/)).toBeNull()
    // The ended card's stop glyph and its one action.
    const glyph = screen.getByRole('heading', { name: 'Screen closed' }).closest('[role=status]')?.querySelector('svg')
    expect(glyph?.getAttribute('class')).toContain('circle-stop')
    expect(screen.getByRole('link', { name: 'Back to Browser' })).toBeInTheDocument()
  })

  it('closes a 4008 that is not idle as «Screen closed», without the two minutes', async () => {
    const s = await live()
    await goLive(s)
    s.shut(4008, 'flood')
    expect(screen.getByRole('heading', { name: 'Screen closed' })).toBeInTheDocument()
    expect(screen.queryByText(/Two minutes/)).toBeNull()
    expect(screen.getByRole('button', { name: 'Open again' })).toBeInTheDocument()
  })

  it('takes the screen back from another device with «Open here»: a new connection', async () => {
    const user = userEvent.setup()
    const s = await live()
    await goLive(s)
    s.shut(4002, 'replaced')
    expect(state()).toBe('replaced')
    expect(screen.getByRole('heading', { name: 'Opened on another device' })).toBeInTheDocument()
    // L04's one action is filled.
    expect(screen.getByRole('button', { name: 'Open here' }).className).toContain('bg-accent-fill')
    await user.click(screen.getByRole('button', { name: 'Open here' }))
    const again = await socket(2)
    expect(state()).toBe('connecting')
    again.open()
    await goLive(again)
    expect(state()).toBe('live')
  })

  it('reconnects quietly after a lost connection, and offers «Try again» after three', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      const s = await live()
      await goLive(s)
      s.shut(1006)
      expect(state()).toBe('connecting')
      await act(async () => {
        await vi.advanceTimersByTimeAsync(1100)
      })
      const second = await socket(2)
      second.shut(1006)
      await act(async () => {
        await vi.advanceTimersByTimeAsync(2100)
      })
      const third = await socket(3)
      third.shut(1006)
      expect(state()).toBe('unavailable')
      await act(async () => {
        await vi.advanceTimersByTimeAsync(10_000)
      })
      expect(FakeSocket.all).toHaveLength(3)
    } finally {
      vi.useRealTimers()
    }
  })

  it('opens nothing for an address that names no session', async () => {
    mount({ at: '/live/browser/l-NOT-A-SESSION' })
    expect(await screen.findByRole('heading', { name: 'No access' })).toBeInTheDocument()
    await new Promise((r) => setTimeout(r, 20))
    expect(FakeSocket.all).toHaveLength(0)
  })

  it.each([
    ['a module id of another form', `/live/${encodeURIComponent('Вам пишет банк')}/${SESSION}`, 'Вам пишет банк'],
    ['a module that is not the account’s', `/live/evil-module/${SESSION}`, 'evil-module'],
  ])('neither connects to nor names %s: «No access» under a generic name (SR3 L2)', async (_what, at, shown) => {
    mount({ at })
    expect(await screen.findByRole('heading', { name: 'No access' })).toBeInTheDocument()
    // Nowhere in the viewer (the router's own path output aside).
    expect(document.querySelector('[data-live-state]')?.textContent).not.toContain(shown)
    expect(screen.getByText('Screen')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Back to Services' })).toHaveAttribute('href', '/connect')
    await new Promise((r) => setTimeout(r, 20))
    expect(FakeSocket.all).toHaveLength(0)
  })

  it('sends a person who is not signed in to the sign-in page, and back here after it', async () => {
    mount({ signedIn: false })
    await waitFor(() => expect(screen.getByLabelText('path')).toHaveTextContent(`/login?next=${encodeURIComponent(`/live/browser/${SESSION}`)}`))
    expect(FakeSocket.all).toHaveLength(0)
  })
})

describe('the input on the frame', () => {
  beforeEach(() => {
    // The free area is the page's own size, so the box is 1280 × 800 at the screen's top left.
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1280)
    vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(800)
  })

  it('maps a click to the page’s coordinates, with the button', async () => {
    const s = await live()
    await goLive(s)
    const box = frameBox()
    fireEvent.pointerDown(box, { pointerType: 'mouse', button: 0, clientX: 640, clientY: 200, pointerId: 1 })
    fireEvent.pointerUp(box, { pointerType: 'mouse', button: 0, clientX: 640, clientY: 200, pointerId: 1 })
    fireEvent.pointerDown(box, { pointerType: 'mouse', button: 2, clientX: 320, clientY: 600, pointerId: 1 })
    fireEvent.pointerUp(box, { pointerType: 'mouse', button: 2, clientX: 320, clientY: 600, pointerId: 1 })
    expect(s.input).toEqual([
      { t: 'pointer', phase: 'down', x: 0.5, y: 0.25, button: 'left' },
      { t: 'pointer', phase: 'up', x: 0.5, y: 0.25, button: 'left' },
      { t: 'pointer', phase: 'down', x: 0.25, y: 0.75, button: 'right' },
      { t: 'pointer', phase: 'up', x: 0.25, y: 0.75, button: 'right' },
    ])
  })

  it('coalesces moves: only the last of a short window goes, before the next press', async () => {
    const s = await live()
    await goLive(s)
    const box = frameBox()
    for (let x = 0; x <= 100; x += 10) fireEvent.pointerMove(box, { pointerType: 'mouse', clientX: x, clientY: 0, pointerId: 1 })
    fireEvent.pointerDown(box, { pointerType: 'mouse', button: 0, clientX: 128, clientY: 0, pointerId: 1 })
    expect(s.input).toEqual([
      { t: 'pointer', phase: 'move', x: 0.0781, y: 0, button: 'left' },
      { t: 'pointer', phase: 'down', x: 0.1, y: 0, button: 'left' },
    ])
  })

  it('sends wheel turns summed, and keys with their modifiers while the frame has the focus', async () => {
    const s = await live()
    await goLive(s)
    const box = frameBox()
    act(() => {
      box.dispatchEvent(new WheelEvent('wheel', { deltaY: 60, clientX: 640, clientY: 400, bubbles: true, cancelable: true }))
      box.dispatchEvent(new WheelEvent('wheel', { deltaY: 60, clientX: 640, clientY: 400, bubbles: true, cancelable: true }))
    })
    await waitFor(() => expect(s.input).toEqual([{ t: 'wheel', x: 0.5, y: 0.5, dx: 0, dy: 120 }]))
    fireEvent.keyDown(box, { key: 'A', code: 'KeyA', shiftKey: true })
    fireEvent.keyUp(box, { key: 'A', code: 'KeyA', shiftKey: true })
    // The browser's own shortcuts stay its own; a paste goes as text.
    fireEvent.keyDown(box, { key: 'l', code: 'KeyL', metaKey: true })
    fireEvent.keyDown(box, { key: 'v', code: 'KeyV', ctrlKey: true })
    fireEvent.paste(box, { clipboardData: { getData: () => 'pasted' } })
    expect(s.input.slice(1)).toEqual([
      { t: 'key', phase: 'down', key: 'A', code: 'KeyA', mods: ['shift'] },
      { t: 'key', phase: 'up', key: 'A', code: 'KeyA', mods: ['shift'] },
      { t: 'text', text: 'pasted' },
    ])
  })

  it('turns a tap into a click, a double tap into the zoom, and a pinch into the zoom, sending nothing for them', async () => {
    const s = await live()
    await goLive(s)
    const box = frameBox()
    const touch = (type: 'pointerDown' | 'pointerMove' | 'pointerUp', id: number, x: number, y: number) => fireEvent[type](box, { pointerType: 'touch', pointerId: id, clientX: x, clientY: y })
    touch('pointerDown', 1, 640, 400)
    touch('pointerUp', 1, 640, 400)
    expect(s.input).toEqual([])
    await waitFor(() =>
      expect(s.input).toEqual([
        { t: 'pointer', phase: 'down', x: 0.5, y: 0.5, button: 'left' },
        { t: 'pointer', phase: 'up', x: 0.5, y: 0.5, button: 'left' },
      ]),
    )
    s.sent.length = 1
    // A double tap zooms in on the point.
    touch('pointerDown', 2, 320, 200)
    touch('pointerUp', 2, 320, 200)
    touch('pointerDown', 3, 322, 201)
    touch('pointerUp', 3, 322, 201)
    expect(box).toHaveAttribute('data-zoom', '2.5')
    // A tap at the same place of the screen is now a point of the zoomed page: the zoom's centre stays put.
    await new Promise((r) => setTimeout(r, 350))
    touch('pointerDown', 4, 322, 201)
    touch('pointerUp', 4, 322, 201)
    await waitFor(() => expect(s.input).toHaveLength(2))
    expect(s.input[0]).toMatchObject({ phase: 'down' })
    expect(s.input[0].x).toBeCloseTo(322 / 1280, 3)
    expect(s.input[0].y).toBeCloseTo(201 / 800, 3)
    // Another double tap zooms out; a pinch zooms in again.
    await new Promise((r) => setTimeout(r, 350))
    s.sent.length = 1
    touch('pointerDown', 5, 100, 100)
    touch('pointerUp', 5, 100, 100)
    touch('pointerDown', 6, 100, 100)
    touch('pointerUp', 6, 100, 100)
    expect(box).toHaveAttribute('data-zoom', '1')
    touch('pointerDown', 7, 600, 400)
    touch('pointerDown', 8, 700, 400)
    touch('pointerMove', 7, 550, 400)
    touch('pointerMove', 8, 750, 400)
    touch('pointerUp', 7, 550, 400)
    touch('pointerUp', 8, 750, 400)
    expect(Number(box.getAttribute('data-zoom'))).toBe(2)
    await new Promise((r) => setTimeout(r, 350))
    expect(s.input).toEqual([])
  })

  it('drags on the page with one finger (a slider), and scrolls it with two', async () => {
    const s = await live()
    await goLive(s)
    const box = frameBox()
    const touch = (type: 'pointerDown' | 'pointerMove' | 'pointerUp', id: number, x: number, y: number) => fireEvent[type](box, { pointerType: 'touch', pointerId: id, clientX: x, clientY: y })
    touch('pointerDown', 1, 128, 400)
    touch('pointerMove', 1, 256, 400)
    touch('pointerUp', 1, 256, 400)
    await waitFor(() =>
      expect(s.input).toEqual([
        { t: 'pointer', phase: 'down', x: 0.1, y: 0.5, button: 'left' },
        { t: 'pointer', phase: 'move', x: 0.2, y: 0.5, button: 'left' },
        { t: 'pointer', phase: 'up', x: 0.2, y: 0.5, button: 'left' },
      ]),
    )
    s.sent.length = 1
    touch('pointerDown', 2, 600, 400)
    touch('pointerDown', 3, 700, 400)
    touch('pointerMove', 2, 600, 380)
    touch('pointerMove', 3, 700, 380)
    touch('pointerMove', 2, 600, 300)
    touch('pointerMove', 3, 700, 300)
    touch('pointerUp', 2, 600, 300)
    touch('pointerUp', 3, 700, 300)
    // The fingers went up 100 px: the page scrolls down by as much (the box is the page’s own size).
    await waitFor(() => expect(s.input).toHaveLength(1))
    expect(s.input[0]).toMatchObject({ t: 'wheel', dx: 0, dy: 100 })
    expect(box).toHaveAttribute('data-zoom', '1')
  })

  it('double-taps a phone upright until the picture fills the area’s height, mapping each tap exactly (366 × 600 around a 366 × 228 box)', async () => {
    // The free area is 366 × 600; the box fits the page into it (fitBox), centred 186 px down.
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(366)
    vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(600)
    const s = await live()
    await goLive(s)
    const box = frameBox()
    expect(box.style.height).toBe('228px')
    const touch = (type: 'pointerDown' | 'pointerUp', id: number, x: number, y: number) => fireEvent[type](box, { pointerType: 'touch', pointerId: id, clientX: x, clientY: y })
    // A tap at the box's centre (in the area's coordinates) is the page's centre.
    touch('pointerDown', 1, 183, 300)
    touch('pointerUp', 1, 183, 300)
    await waitFor(() => expect(s.input).toHaveLength(2))
    expect(s.input[1]).toMatchObject({ phase: 'up', x: 0.5, y: 0.5 })
    s.sent.length = 1
    await new Promise((r) => setTimeout(r, 350))
    touch('pointerDown', 2, 183, 300)
    touch('pointerUp', 2, 183, 300)
    touch('pointerDown', 3, 183, 300)
    touch('pointerUp', 3, 183, 300)
    // Upright the zoom fills the height: the window is the whole area, and the picture is 963 × 600 from its very top
    // (2.5× left 15 px bands above and below).
    expect(Number(box.getAttribute('data-zoom'))).toBeCloseTo(600 / 228, 6)
    expect(box.style.height).toBe('100%')
    await new Promise((r) => setTimeout(r, 350))
    // The area's last and first rows, outside the old box's height and the old bands, are the page's bottom and top.
    touch('pointerDown', 4, 183, 580)
    touch('pointerUp', 4, 183, 580)
    await waitFor(() => expect(s.input).toHaveLength(2))
    expect(s.input[1].x).toBeCloseTo(0.5, 3)
    expect(s.input[1].y).toBeCloseTo(580 / 600, 3)
    await new Promise((r) => setTimeout(r, 350))
    s.sent.length = 1
    touch('pointerDown', 5, 183, 10)
    touch('pointerUp', 5, 183, 10)
    await waitFor(() => expect(s.input).toHaveLength(2))
    expect(s.input[1].y).toBeCloseTo(10 / 600, 3)
  })

  it('takes no input on a card', async () => {
    const s = await live()
    await goLive(s)
    s.shut(4001)
    const box = screen.getByRole('application', { hidden: true })
    fireEvent.pointerDown(box, { pointerType: 'mouse', button: 0, clientX: 10, clientY: 10, pointerId: 1 })
    fireEvent.keyDown(box, { key: 'a', code: 'KeyA' })
    expect(s.input).toEqual([])
  })
})

describe('the watch mode', () => {
  beforeEach(() => {
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1280)
    vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(800)
  })

  /** goWatch is a watch session's greeting: an empty title, the meta, `watching`, then a frame. */
  async function goWatch(s: FakeSocket) {
    s.text({ t: 'session', title: '' })
    s.text(META)
    s.text({ t: 'state', state: 'watching' })
    s.binary(frame())
    await waitFor(() => expect(state()).toBe('watching'))
  }

  const STRIP = 'Your assistant is working — you’re watching'
  const HANDOFF = 'Your assistant asks you to step in'
  const TAKEN = 'You’re in control: your assistant waits until you tap Done.'
  /** glyph is the class of the lucide icon that leads a hub line. */
  const glyph = (text: string) => screen.getByText(text).closest('div')?.querySelector('svg')?.getAttribute('class') ?? ''

  it('shows the strip with «Take control», sends no input, and draws no focus ring on the frame', async () => {
    const s = await live()
    await goWatch(s)
    expect(screen.getByText(STRIP)).toBeVisible()
    expect(screen.getByRole('button', { name: 'Take control' })).toBeEnabled()
    // «Done» is of the control screen only.
    expect(screen.getByRole('button', { name: 'Done', hidden: true }).parentElement).toHaveClass('invisible')
    const box = screen.getByRole('application', { hidden: true })
    // Not focusable at all: a click takes no focus, so no ring and no keys.
    expect(box).not.toHaveAttribute('tabindex')
    expect(box.className).not.toContain('focus-visible:outline-accent')
    // The picture is live, not dimmed under a card.
    expect(box.className).not.toContain('opacity-25')
    fireEvent.pointerDown(box, { pointerType: 'mouse', button: 0, clientX: 10, clientY: 10, pointerId: 1 })
    fireEvent.pointerMove(box, { pointerType: 'mouse', clientX: 20, clientY: 20, pointerId: 1 })
    fireEvent.pointerUp(box, { pointerType: 'mouse', button: 0, clientX: 20, clientY: 20, pointerId: 1 })
    fireEvent.keyDown(box, { key: 'a', code: 'KeyA' })
    fireEvent.paste(box, { clipboardData: { getData: () => 'pasted' } })
    act(() => {
      box.dispatchEvent(new WheelEvent('wheel', { deltaY: 60, clientX: 640, clientY: 400, bubbles: true, cancelable: true }))
    })
    await new Promise((r) => setTimeout(r, 60))
    expect(s.input).toEqual([])
  })

  it('takes control with «Take control» once the module says live, and goes back to watch with «Done»', async () => {
    const user = userEvent.setup()
    const s = await live()
    await goWatch(s)
    await user.click(screen.getByRole('button', { name: 'Take control' }))
    expect(s.input).toEqual([{ t: 'take' }])
    // Still watching until the module hands the page over; a second press sends nothing.
    expect(state()).toBe('watching')
    expect(screen.getByRole('button', { name: 'Take control' })).toBeDisabled()
    s.text({ t: 'state', state: 'live' })
    expect(state()).toBe('live')
    // Only the mode's own line, at its own height: the strip and the hand-off line are gone, none kept to hold a slot.
    expect(screen.queryByText(STRIP)).toBeNull()
    expect(screen.queryByText(HANDOFF)).toBeNull()
    expect(document.querySelector('main [inert]')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Take control' })).toBeNull()
    // The words card would be empty: the hub's own line says who has the page, with the info glyph.
    expect(screen.getByText(TAKEN)).toBeVisible()
    expect(glyph(TAKEN)).toContain('lucide-info')
    expect(screen.getByRole('button', { name: 'Done' }).parentElement?.className).not.toMatch(/\b(hidden|invisible)\b/)
    // The focus ring stays in control.
    expect(frameBox()).toHaveAttribute('tabindex', '0')
    expect(frameBox().className).toContain('focus-visible:outline-accent')
    fireEvent.keyDown(frameBox(), { key: 'a', code: 'KeyA' })
    await user.click(screen.getByRole('button', { name: 'Done' }))
    expect(s.input).toEqual([{ t: 'take' }, { t: 'key', phase: 'down', key: 'a', code: 'KeyA', mods: [] }, { t: 'done' }])
    // No done card: the screen waits for the module to give the page back to the assistant.
    expect(state()).toBe('live')
    expect(screen.queryByRole('heading', { name: 'Done' })).toBeNull()
    s.text({ t: 'state', state: 'watching' })
    expect(state()).toBe('watching')
    expect(screen.getByText(STRIP)).toBeVisible()
    expect(screen.queryByText(TAKEN)).toBeNull()
    expect(screen.getByRole('button', { name: 'Take control' })).toBeEnabled()
    expect(screen.getByRole('button', { name: 'Done', hidden: true }).parentElement).toHaveClass('invisible')
    await new Promise((r) => setTimeout(r, 1700))
    expect(s.closedWith).toBeUndefined()
  })

  it('switches to control with the hub’s line on the module’s hand-off, never with the module’s own reason', async () => {
    const s = await live()
    await goWatch(s)
    s.text({ t: 'state', state: 'live', reason: 'handoff' })
    expect(state()).toBe('live')
    expect(screen.getByText(HANDOFF)).toBeVisible()
    // The assistant asked: its speech glyph, and no second line.
    expect(glyph(HANDOFF)).toContain('lucide-message-square-text')
    expect(screen.queryByText(TAKEN)).toBeNull()
    expect(screen.queryByText(STRIP)).toBeNull()
    expect(screen.getByRole('button', { name: 'Done' })).toBeEnabled()
    s.text({ t: 'state', state: 'watching' })
    expect(screen.queryByText(HANDOFF)).toBeNull()
    s.text({ t: 'state', state: 'live', reason: 'Solve the captcha now' })
    expect(state()).toBe('live')
    expect(screen.queryByText(HANDOFF)).toBeNull()
    expect(screen.queryByText(/Solve the captcha now/)).toBeNull()
  })

  it('re-fits the picture on take, «Done» and a hand-off, keeping a zoom and the point under the centre; taps land right', async () => {
    // A phone upright: in watch the free area is 366 × 640; in control the line and the field leave 366 × 520.
    let height = 640
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(366)
    vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockImplementation(() => height)
    const observers: (() => void)[] = []
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(cb: () => void) {
          observers.push(cb)
        }
        observe = () => undefined
        disconnect = () => undefined
      },
    )
    /** resize is the layout after a change of mode: the area's new height, as the ResizeObserver reports it. */
    const resize = (h: number) => {
      height = h
      act(() => observers.forEach((cb) => cb()))
    }
    const user = userEvent.setup()
    const s = await live()
    await goWatch(s)
    const touch = (type: 'pointerDown' | 'pointerUp', id: number, x: number, y: number) => fireEvent[type](frameBox(), { pointerType: 'touch', pointerId: id, clientX: x, clientY: y })
    const take = async () => {
      await user.click(screen.getByRole('button', { name: 'Take control' }))
      s.text({ t: 'state', state: 'live' })
      resize(520)
    }
    const done = async () => {
      await user.click(screen.getByRole('button', { name: 'Done' }))
      s.text({ t: 'state', state: 'watching' })
      resize(640)
    }
    /** tap taps a place of the control area and returns the page's point the click went to. */
    const tap = async (x: number, y: number) => {
      await new Promise((r) => setTimeout(r, 350))
      s.sent.length = 1
      touch('pointerDown', 1, x, y)
      touch('pointerUp', 1, x, y)
      await waitFor(() => expect(s.input).toHaveLength(2))
      return { x: s.input[1].x, y: s.input[1].y }
    }

    // Not zoomed: the whole frame fits the new area, centred 146 px down, and its centre is the page's.
    await take()
    expect(frameBox().style.height).toBe('228px')
    expect(await tap(183, 260)).toEqual({ x: 0.5, y: 0.5 })
    await done()
    // Zoomed in watch: a double tap at the centre fills the height, the page's centre under the area's centre.
    touch('pointerDown', 2, 183, 320)
    touch('pointerUp', 2, 183, 320)
    touch('pointerDown', 3, 183, 320)
    touch('pointerUp', 3, 183, 320)
    const zoom = frameBox().getAttribute('data-zoom')
    expect(Number(zoom)).toBeCloseTo(640 / 228, 6)
    // Taken: the same zoom; the picture, taller than the new area, keeps the page's centre under the area's centre (its
    // top 60 px above the area), and a tap near the bottom is the point the picture shows there.
    await take()
    expect(frameBox()).toHaveAttribute('data-zoom', zoom)
    expect(await tap(183, 260)).toEqual({ x: 0.5, y: 0.5 })
    expect((await tap(183, 500)).y).toBeCloseTo((500 + 60) / 640, 3)
    // «Done» and a hand-off re-fit the same way.
    await done()
    expect(frameBox()).toHaveAttribute('data-zoom', zoom)
    s.text({ t: 'state', state: 'live', reason: 'handoff' })
    resize(520)
    expect(frameBox()).toHaveAttribute('data-zoom', zoom)
    expect(await tap(183, 260)).toEqual({ x: 0.5, y: 0.5 })
  })

  it('zooms and pans locally while watching, and sends the page nothing: no click, no scroll, no keys', async () => {
    const s = await live()
    await goWatch(s)
    const box = frameBox()
    const touch = (type: 'pointerDown' | 'pointerMove' | 'pointerUp', id: number, x: number, y: number) => fireEvent[type](box, { pointerType: 'touch', pointerId: id, clientX: x, clientY: y })
    // A tap is no click; one finger at no zoom moves nothing; two fingers at no zoom scroll nothing.
    touch('pointerDown', 1, 640, 400)
    touch('pointerUp', 1, 640, 400)
    await new Promise((r) => setTimeout(r, 350))
    touch('pointerDown', 2, 128, 400)
    touch('pointerMove', 2, 256, 400)
    touch('pointerUp', 2, 256, 400)
    touch('pointerDown', 3, 600, 400)
    touch('pointerDown', 4, 700, 400)
    touch('pointerMove', 3, 600, 300)
    touch('pointerMove', 4, 700, 300)
    touch('pointerUp', 3, 600, 300)
    touch('pointerUp', 4, 700, 300)
    expect(box).toHaveAttribute('data-zoom', '1')
    // A double tap zooms in, one finger then pans, a double tap zooms out.
    touch('pointerDown', 5, 320, 200)
    touch('pointerUp', 5, 320, 200)
    touch('pointerDown', 6, 322, 201)
    touch('pointerUp', 6, 322, 201)
    expect(box).toHaveAttribute('data-zoom', '2.5')
    const canvas = document.querySelector('canvas')
    const before = canvas?.style.transform
    touch('pointerDown', 7, 400, 400)
    touch('pointerMove', 7, 300, 350)
    touch('pointerUp', 7, 300, 350)
    expect(canvas?.style.transform).not.toBe(before)
    await new Promise((r) => setTimeout(r, 350))
    touch('pointerDown', 8, 100, 100)
    touch('pointerUp', 8, 100, 100)
    touch('pointerDown', 9, 100, 100)
    touch('pointerUp', 9, 100, 100)
    expect(box).toHaveAttribute('data-zoom', '1')
    // A pinch, and ctrl + wheel (a trackpad's pinch), zoom too.
    touch('pointerDown', 10, 600, 400)
    touch('pointerDown', 11, 700, 400)
    touch('pointerMove', 10, 550, 400)
    touch('pointerMove', 11, 750, 400)
    touch('pointerUp', 10, 550, 400)
    touch('pointerUp', 11, 750, 400)
    expect(Number(box.getAttribute('data-zoom'))).toBe(2)
    act(() => {
      box.dispatchEvent(new WheelEvent('wheel', { deltaY: -50, ctrlKey: true, clientX: 640, clientY: 400, bubbles: true, cancelable: true }))
      box.dispatchEvent(new WheelEvent('wheel', { deltaY: 60, clientX: 640, clientY: 400, bubbles: true, cancelable: true }))
    })
    expect(Number(box.getAttribute('data-zoom'))).toBeGreaterThan(2)
    // On a computer the plain wheel and a mouse drag pan the zoomed frame instead of reaching the page.
    const t0 = canvas?.style.transform
    act(() => {
      box.dispatchEvent(new WheelEvent('wheel', { deltaY: 80, clientX: 640, clientY: 400, bubbles: true, cancelable: true }))
    })
    const t1 = canvas?.style.transform
    expect(t1).not.toBe(t0)
    fireEvent.pointerDown(box, { pointerType: 'mouse', button: 0, clientX: 300, clientY: 300, pointerId: 20 })
    fireEvent.pointerMove(box, { pointerType: 'mouse', clientX: 350, clientY: 320, pointerId: 20 })
    fireEvent.pointerUp(box, { pointerType: 'mouse', button: 0, clientX: 350, clientY: 320, pointerId: 20 })
    expect(canvas?.style.transform).not.toBe(t1)
    fireEvent.keyDown(box, { key: 'a', code: 'KeyA' })
    await new Promise((r) => setTimeout(r, 350))
    expect(s.input).toEqual([])
    expect(box).not.toHaveAttribute('tabindex')
    // Taking control keeps the zoom.
    await userEvent.setup().click(screen.getByRole('button', { name: 'Take control' }))
    s.text({ t: 'state', state: 'live' })
    expect(Number(frameBox().getAttribute('data-zoom'))).toBeGreaterThan(2)
  })

  const MEMORY = 'The screen restarted: a page used too much memory.'
  const CRASH = 'The screen restarted after a crash.'

  it('says the screen restarted above the words until the module’s next state, never with the module’s own reason', async () => {
    const s = await live()
    await goLive(s)
    s.text({ t: 'state', state: 'live', reason: 'memory' })
    expect(state()).toBe('live')
    const line = screen.getByText(MEMORY)
    expect(line).toBeVisible()
    expect(line.closest('[role=status]')).not.toBeNull()
    // ControlLine's look: the hub's line, the warning-coloured restart glyph, above the words that stay.
    expect(glyph(MEMORY)).toContain('lucide-rotate-ccw')
    expect(glyph(MEMORY)).toContain('text-warning')
    expect(line.closest('div')).toHaveClass('flex', 'items-center', 'gap-3', 'rounded-lg', 'bg-surface-1', 'px-4', 'py-3', 'short:py-1.5', 'shrink-0')
    const words = screen.getByText('Your assistant says:')
    expect(line.compareDocumentPosition(words) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Done' })).toBeEnabled()
    s.text({ t: 'state', state: 'live', reason: 'crash' })
    expect(screen.queryByText(MEMORY)).toBeNull()
    expect(screen.getByText(CRASH)).toBeVisible()
    s.text({ t: 'state', state: 'live' })
    expect(screen.queryByText(CRASH)).toBeNull()
    s.text({ t: 'state', state: 'live', reason: 'Out of memory, sorry' })
    expect(screen.queryByText(MEMORY)).toBeNull()
    expect(screen.queryByText(/Out of memory/)).toBeNull()
    // Over, the line goes with the controls.
    s.text({ t: 'state', state: 'live', reason: 'memory' })
    s.shut(4000)
    expect(state()).toBe('ended')
    expect(screen.queryByText(MEMORY)).toBeNull()
  })

  it('shows the restart line along with the watch strip and the hand-off line; take clears it', async () => {
    const user = userEvent.setup()
    const s = await live()
    await goWatch(s)
    s.text({ t: 'state', state: 'watching', reason: 'crash' })
    expect(state()).toBe('watching')
    expect(screen.getByText(CRASH)).toBeVisible()
    expect(screen.getByText(STRIP)).toBeVisible()
    expect(screen.getByText(CRASH).compareDocumentPosition(screen.getByText(STRIP)) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Take control' })).toBeEnabled()
    await user.click(screen.getByRole('button', { name: 'Take control' }))
    expect(screen.queryByText(CRASH)).toBeNull()
    s.text({ t: 'state', state: 'live', reason: 'handoff' })
    s.text({ t: 'state', state: 'live', reason: 'memory' })
    expect(screen.getByText(HANDOFF)).toBeVisible()
    expect(screen.getByText(MEMORY)).toBeVisible()
  })

  it('keeps watching through a state it does not know', async () => {
    const s = await live()
    await goWatch(s)
    s.text({ t: 'state', state: 'paused', reason: 'handoff' })
    expect(state()).toBe('watching')
    expect(screen.getByRole('button', { name: 'Take control' })).toBeEnabled()
  })

  it('says it in Russian exactly as decided', async () => {
    await i18n.changeLanguage('ru')
    try {
      const s = await live()
      await goWatch(s)
      expect(screen.getByText('Ассистент работает — вы смотрите')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Взять управление' })).toBeInTheDocument()
      s.text({ t: 'state', state: 'live', reason: 'handoff' })
      expect(screen.getByText('Ассистент просит вас вмешаться')).toBeInTheDocument()
      s.text({ t: 'state', state: 'watching' })
      await userEvent.setup().click(screen.getByRole('button', { name: 'Взять управление' }))
      s.text({ t: 'state', state: 'live' })
      expect(screen.getByText('Вы управляете: ассистент ждёт, пока вы не нажмёте „Готово“.')).toBeInTheDocument()
    } finally {
      await i18n.changeLanguage('en')
    }
  })
})

describe('the frames', () => {
  it.each([
    ['wider than 4096 px', frame(8192, 600)],
    ['taller than 4096 px', frame(600, 4097)],
    ['without a size', [1, 0xff, 0xd8, 0xff, 0xda, 0x00, 0x02, 0x00]],
    ['no JPEG at all', [1, 0x89, 0x50, 0x4e, 0x47]],
  ])('drops a frame %s before decoding it (SR3 L3)', async (_what, bytes) => {
    const s = await live()
    s.binary(bytes)
    s.binary(frame(4096, 4096))
    await waitFor(() => expect(state()).toBe('live'))
    expect(vi.mocked(createImageBitmap)).toHaveBeenCalledTimes(1)
  })

  it('draws each JPEG on the canvas through createImageBitmap, decoding only the newest while one is busy', async () => {
    const draw = vi.fn()
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue({ drawImage: draw } as unknown as CanvasRenderingContext2D)
    const resolvers: ((b: ImageBitmap) => void)[] = []
    const decode = vi.fn((blob: Blob) => {
      expect(blob.type).toBe('image/jpeg')
      return new Promise<ImageBitmap>((r) => resolvers.push(r))
    })
    vi.stubGlobal('createImageBitmap', decode)
    const s = await live()
    s.text(META)
    s.binary(frame(1280, 800, 1))
    s.binary(frame(1280, 800, 2))
    s.binary(frame(1280, 800, 3))
    s.binary([2, ...jpeg(1280, 800), 4])
    expect(decode).toHaveBeenCalledTimes(1)
    const close = vi.fn()
    await act(async () => resolvers[0]({ width: 1280, height: 800, close } as unknown as ImageBitmap))
    await waitFor(() => expect(decode).toHaveBeenCalledTimes(2))
    // The frame in between was dropped; the newest one decodes next.
    expect(await (decode.mock.calls[1][0] as Blob).arrayBuffer()).toEqual(new Uint8Array([...jpeg(1280, 800), 3]).buffer)
    expect(draw).toHaveBeenCalledTimes(1)
    expect(close).toHaveBeenCalled()
    const canvas = document.querySelector('canvas')
    expect([canvas?.width, canvas?.height]).toEqual([1280, 800])
    // The first frame makes the screen live.
    expect(state()).toBe('live')
  })
})

describe('the dark screen', () => {
  const KEY = 'fh.live.dark'
  const darkSwitch = () => screen.getByRole('switch', { name: 'Dark screen' })
  /** inverted says whether the picture shows through the dark screen's filter. */
  const inverted = () => document.querySelector('canvas')?.classList.contains('[filter:invert(0.9)_hue-rotate(180deg)]')
  const theme = (t: 'dark' | 'light') => document.documentElement.setAttribute('data-theme', t)
  beforeEach(() => localStorage.removeItem(KEY))
  afterEach(() => {
    localStorage.removeItem(KEY)
    document.documentElement.removeAttribute('data-theme')
  })

  it('follows the app’s theme until a tap: on in dark, off in light, along when the theme changes', async () => {
    theme('dark')
    const s = await live()
    await goLive(s)
    expect(darkSwitch()).toBeChecked()
    expect(inverted()).toBe(true)
    // Only the picture: the frame's box (its rim, the card over it) keeps its colours.
    expect(frameBox().className).not.toContain('invert')
    await act(async () => theme('light'))
    expect(darkSwitch()).not.toBeChecked()
    expect(inverted()).toBe(false)
    expect(localStorage.getItem(KEY)).toBeNull()
  })

  it('stores a tap on this device: the next viewer opens with it, and the theme no longer moves it', async () => {
    const user = userEvent.setup()
    theme('dark')
    const s = await live()
    await goLive(s)
    await user.click(darkSwitch())
    expect(darkSwitch()).not.toBeChecked()
    expect(inverted()).toBe(false)
    expect(localStorage.getItem(KEY)).toBe('off')
    // The switch is the viewer's own: the page gets nothing.
    expect(s.input).toEqual([])

    cleanup()
    await goLive(await live())
    expect(darkSwitch()).not.toBeChecked()
    expect(inverted()).toBe(false)
    await user.click(darkSwitch())
    expect(localStorage.getItem(KEY)).toBe('on')
    await act(async () => theme('light'))
    expect(darkSwitch()).toBeChecked()
    expect(inverted()).toBe(true)
  })
})

// ---------------------------------------------------------------- a phone: the scroll stick and the keyboard (JK)

describe('a phone: the scroll stick and the phone’s keyboard', () => {
  /** The free area of a phone upright, 366 × 600; the box is 366 × 228, 186 px down. */
  const area = { width: 366, height: 600 }
  const box = { width: 366, height: 228 }
  const EMAIL = { t: 'focus', editable: true, kind: 'email', mode: 'email', enter: 'next', otp: false, x: 0.19, y: 0.27, w: 0.28, h: 0.05 }
  const rect = { x: 0.19, y: 0.27, w: 0.28, h: 0.05 }
  beforeEach(() => {
    const was = window.matchMedia
    vi.spyOn(window, 'matchMedia').mockImplementation((q: string) => ({ ...was(q), matches: q === '(pointer: coarse)' || was(q).matches }))
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(area.width)
    vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(area.height)
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  const field = () => screen.getByLabelText('Typing into the page') as HTMLInputElement
  const stick = () => screen.getByTestId('scroll-stick')
  /** timed records when each message of the viewer went (the clock may be a fake one). */
  const timed = (s: FakeSocket) => {
    const at: number[] = []
    const send = s.send.bind(s)
    s.send = (d: string) => {
      at.push(Date.now())
      send(d)
    }
    return at
  }
  const tapAt = (x: number, y: number, id: number) => {
    fireEvent.pointerDown(frameBox(), { pointerType: 'touch', pointerId: id, clientX: x, clientY: y })
    fireEvent.pointerUp(frameBox(), { pointerType: 'touch', pointerId: id, clientX: x, clientY: y })
  }

  it('shows the stick and ⌨ in control, and sends one wheel notch at a time at the stick’s rate, never a burst', async () => {
    const s = await live()
    await goLive(s)
    expect(screen.getByRole('group', { name: 'Page scroll' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Keyboard' })).toBeInTheDocument()
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] })
    vi.spyOn(Math, 'random').mockReturnValue(0.5)
    const at = timed(s)
    // jsdom lays nothing out: the stick's centre is (0, 0). A nudge out of the dead zone sends a notch at once; the
    // full pull right after brings the next one forward: 24 notches a second, not the nudge's 3.
    fireEvent.pointerDown(stick(), { pointerType: 'touch', pointerId: 7, clientX: 0, clientY: 0 })
    fireEvent.pointerMove(stick(), { pointerType: 'touch', pointerId: 7, clientX: 0, clientY: 11 })
    expect(s.input).toEqual([{ t: 'wheel', x: 0.5, y: 0.5, dx: 0, dy: 100 }])
    fireEvent.pointerMove(stick(), { pointerType: 'touch', pointerId: 7, clientX: 0, clientY: 50 })
    expect(s.input).toHaveLength(1)
    act(() => vi.advanceTimersByTime(1000))
    expect(s.input).toHaveLength(25)
    for (const m of s.input) expect(m).toEqual({ t: 'wheel', x: 0.5, y: 0.5, dx: 0, dy: 100 })
    const gaps = at.slice(1).map((t, i) => t - at[i])
    for (const g of gaps) expect(g).toBeGreaterThanOrEqual(41)
    // Released: the knob springs back and nothing more goes.
    fireEvent.pointerUp(stick(), { pointerType: 'touch', pointerId: 7, clientX: 0, clientY: 50 })
    act(() => vi.advanceTimersByTime(500))
    expect(s.input).toHaveLength(25)
    // A nudge up and left of the dead zone's edge: slow notches on both axes, each axis at its own rate, jittered.
    s.sent.length = 1
    at.length = 0
    vi.mocked(Math.random).mockReturnValueOnce(0).mockReturnValueOnce(0).mockReturnValue(1)
    fireEvent.pointerDown(stick(), { pointerType: 'touch', pointerId: 8, clientX: 0, clientY: 0 })
    fireEvent.pointerMove(stick(), { pointerType: 'touch', pointerId: 8, clientX: -32, clientY: -10 })
    expect(s.input).toEqual([
      { t: 'wheel', x: 0.5, y: 0.5, dx: -100, dy: 0 },
      { t: 'wheel', x: 0.5, y: 0.5, dx: 0, dy: -100 },
    ])
    act(() => vi.advanceTimersByTime(1000))
    const xs = s.input.filter((m) => m.dx !== 0).length
    const ys = s.input.filter((m) => m.dy !== 0).length
    expect(xs).toBeGreaterThan(ys)
    expect(ys).toBeGreaterThanOrEqual(2)
    expect(ys).toBeLessThanOrEqual(4)
    fireEvent.pointerUp(stick(), { pointerType: 'touch', pointerId: 8, clientX: -32, clientY: -10 })
  })

  it('gives VoiceOver four actions of three notches each, and moves to another corner on a long press', async () => {
    const user = userEvent.setup()
    const s = await live()
    await goLive(s)
    await user.click(screen.getByRole('button', { name: 'Down' }))
    await waitFor(() => expect(s.input).toHaveLength(3))
    expect(s.input.every((m) => m.t === 'wheel' && m.dy === 100 && m.dx === 0)).toBe(true)
    await user.click(screen.getByRole('button', { name: 'Left' }))
    await waitFor(() => expect(s.input).toHaveLength(6))
    expect(s.input.slice(3).every((m) => m.dx === -100)).toBe(true)
    expect(document.querySelector('[data-stick]')).toHaveAttribute('data-stick', 'br')
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    fireEvent.pointerDown(stick(), { pointerType: 'touch', pointerId: 9, clientX: 0, clientY: 0 })
    act(() => vi.advanceTimersByTime(600))
    // Picked up: it follows the finger and lands in the corner nearest to it, remembered on the device; no scroll.
    fireEvent.pointerMove(stick(), { pointerType: 'touch', pointerId: 9, clientX: 20, clientY: 30 })
    fireEvent.pointerUp(stick(), { pointerType: 'touch', pointerId: 9, clientX: 20, clientY: 30 })
    expect(document.querySelector('[data-stick]')).toHaveAttribute('data-stick', 'tl')
    expect(localStorage.getItem('fh.live.stick')).toBe('tl')
    expect(s.input).toHaveLength(6)
    localStorage.removeItem('fh.live.stick')
  })

  it('raises the keyboard on the module’s focus: the hidden field takes it with the page field’s traits', async () => {
    const s = await live()
    await goLive(s)
    s.text(EMAIL)
    expect(field()).toHaveFocus()
    expect(field()).toHaveAttribute('type', 'text')
    expect(field()).toHaveAttribute('inputmode', 'email')
    expect(field()).toHaveAttribute('autocomplete', 'email')
    expect(field()).toHaveAttribute('enterkeyhint', 'next')
    expect(field()).toHaveAttribute('autocorrect', 'off')
    expect(field()).toHaveAttribute('autocapitalize', 'none')
    expect(field()).toHaveAttribute('spellcheck', 'false')
    expect(state()).toBe('typing')
    // The key row on the keyboard; the stick and ⌨ hide while it is up.
    expect(screen.getByRole('button', { name: 'Tab' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Hide' })).toBeInTheDocument()
    expect(screen.queryByRole('group', { name: 'Page scroll' })).toBeNull()
    // The picture zooms and pans so the field reads above the keyboard.
    expect(Number(frameBox().getAttribute('data-zoom'))).toBeCloseTo(fieldView(rect, baseView(box, area), box, area, { w: 1280, h: 800 }).scale, 6)
    // A password: secure entry, nothing of the phone's memory. A one-time code: the SMS code's suggestion.
    s.text({ t: 'focus', editable: true, kind: 'password', x: 0.19, y: 0.4, w: 0.28, h: 0.05 })
    expect(field()).toHaveFocus()
    expect(field()).toHaveAttribute('type', 'password')
    expect(field()).toHaveAttribute('autocomplete', 'off')
    s.text({ t: 'focus', editable: true, kind: 'text', otp: true, x: 0.4, y: 0.5, w: 0.2, h: 0.05 })
    expect(field()).toHaveAttribute('autocomplete', 'one-time-code')
    expect(field()).toHaveAttribute('inputmode', 'numeric')
    expect(s.input).toEqual([])
  })

  it('types live: each character as text, Backspace, Enter and Tab as keys, an IME’s word as it grows; nothing stays in the field', async () => {
    const user = userEvent.setup()
    const s = await live()
    await goLive(s)
    s.text(EMAIL)
    const el = field()
    const type = (value: string) => {
      el.value = value
      fireEvent.input(el)
    }
    type(' o')
    expect(el.value).toBe(' ')
    type(' l')
    type('')
    expect(el.value).toBe(' ')
    fireEvent.keyDown(el, { key: 'Enter', code: 'Enter' })
    await user.click(screen.getByRole('button', { name: 'Tab' }))
    expect(el).toHaveFocus()
    // A word of an IME stays in the field while it is composed, its letters going one by one.
    fireEvent.compositionStart(el)
    type(' п')
    type(' пр')
    expect(el.value).toBe(' пр')
    fireEvent.compositionEnd(el)
    expect(el.value).toBe(' ')
    type(' pasted text')
    const key = (k: string, phase: 'down' | 'up') => ({ t: 'key', phase, key: k, code: k, mods: [] })
    expect(s.input).toEqual([
      { t: 'text', text: 'o' },
      { t: 'text', text: 'l' },
      key('Backspace', 'down'),
      key('Backspace', 'up'),
      key('Enter', 'down'),
      key('Enter', 'up'),
      key('Tab', 'down'),
      key('Tab', 'up'),
      { t: 'text', text: 'п' },
      { t: 'text', text: 'р' },
      { t: 'text', text: 'pasted text' },
    ])
  })

  it('lowers the keyboard on the module’s blur, «Hide», a tap outside the field and watch; a tap into the field raises it', async () => {
    const user = userEvent.setup()
    const s = await live()
    await goLive(s)
    s.text(EMAIL)
    expect(field()).toHaveFocus()
    s.text({ t: 'focus', editable: false })
    expect(field()).not.toHaveFocus()
    expect(state()).toBe('live')
    expect(screen.queryByRole('button', { name: 'Hide' })).toBeNull()
    expect(screen.getByRole('group', { name: 'Page scroll' })).toBeInTheDocument()

    // «Hide»: down, the page's field keeps its focus (nothing goes); a tap on the field raises it again.
    s.text(EMAIL)
    expect(field()).toHaveFocus()
    await user.click(screen.getByRole('button', { name: 'Hide' }))
    expect(field()).not.toHaveFocus()
    expect(s.input).toEqual([])
    const v = fieldView(rect, baseView(box, area), box, area, { w: 1280, h: 800 })
    const r = fieldOnScreen(rect, box, v)
    tapAt(r.x + r.w / 2, r.y + r.h / 2, 21)
    expect(field()).toHaveFocus()
    // A tap outside: the click goes to the page, and with no new field reported the keyboard goes down.
    await new Promise((res) => setTimeout(res, 350))
    tapAt(10, area.height - 10, 22)
    expect(field()).toHaveFocus()
    await waitFor(() => expect(s.input.filter((m) => m.t === 'pointer')).toHaveLength(4))
    await waitFor(() => expect(field()).not.toHaveFocus(), { timeout: 1500 })

    // A tap outside into another field: the module's new focus keeps the keyboard up.
    s.text(EMAIL)
    expect(field()).toHaveFocus()
    tapAt(10, area.height - 10, 23)
    s.text({ ...EMAIL, y: 0.4 })
    await new Promise((res) => setTimeout(res, 800))
    expect(field()).toHaveFocus()

    // Watch takes it down, and takes the stick away.
    s.text({ t: 'state', state: 'watching' })
    expect(field()).not.toHaveFocus()
    expect(screen.queryByRole('group', { name: 'Page scroll' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Keyboard' })).toBeNull()
  })

  it('raises the keyboard by hand with ⌨, as plain text, and «Done» takes it down', async () => {
    const user = userEvent.setup()
    const s = await live()
    await goLive(s)
    await user.click(screen.getByRole('button', { name: 'Keyboard' }))
    expect(field()).toHaveFocus()
    expect(field()).toHaveAttribute('inputmode', 'text')
    await user.click(screen.getByRole('button', { name: 'Done' }))
    expect(field()).not.toHaveFocus()
  })

  it('on iOS Safari waits for a tap on «Type» by the field, whose keyboard only rises from a tap', async () => {
    vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Mozilla/5.0 (iPhone; CPU iPhone OS 26_2 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.2 Mobile/15E148 Safari/604.1')
    const user = userEvent.setup()
    const s = await live()
    await goLive(s)
    s.text(EMAIL)
    expect(field()).not.toHaveFocus()
    const chip = screen.getByRole('button', { name: 'Type' })
    await user.click(chip)
    expect(field()).toHaveFocus()
    expect(field()).toHaveAttribute('inputmode', 'email')
    expect(screen.queryByRole('button', { name: 'Type' })).toBeNull()
    // «Hide» on the same field brings no chip back.
    await user.click(screen.getByRole('button', { name: 'Hide' }))
    expect(screen.queryByRole('button', { name: 'Type' })).toBeNull()
    // The next field does.
    s.text({ ...EMAIL, kind: 'password', y: 0.4 })
    expect(screen.getByRole('button', { name: 'Type' })).toBeInTheDocument()
  })
})


describe('the address bar, «Paste», the ripples and the notices (LIVE-SPEC)', () => {
  beforeEach(() => {
    // The free area is the page's own size, so the box is 1280 × 800 at the screen's top left.
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1280)
    vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(800)
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  const pill = () => screen.getByRole('button', { name: /^Page address/ })
  const addressField = () => screen.getByRole('textbox', { name: 'Page address' }) as HTMLInputElement
  const ripples = (by: string) => [...document.querySelectorAll<HTMLElement>(`[data-ripple="${by}"]`)]
  /** clipboard gives the page a clipboard that reads `read`. */
  const clipboard = (read: () => Promise<string>) => {
    const readText = vi.fn(read)
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { readText } })
    return readText
  }

  it('shows the domain with a lock in control; a tap edits the whole address, «Go» sends it to the module', async () => {
    const s = await live()
    await goLive(s)
    expect(pill()).toHaveTextContent('shop.example.net')
    expect(pill().querySelector('svg')).not.toBeNull()
    fireEvent.click(pill())
    const f = addressField()
    expect(f).toHaveValue('https://shop.example.net/login?next=/cart')
    expect(f).toHaveFocus()
    expect(f).toHaveAttribute('inputmode', 'url')
    expect(f).toHaveAttribute('enterkeyhint', 'go')
    expect(f.selectionStart).toBe(0)
    expect(f.selectionEnd).toBe(f.value.length)
    // The bar is the field alone now: no «Done», no tile.
    expect(screen.queryByRole('button', { name: 'Done' })).toBeNull()
    fireEvent.change(f, { target: { value: '  4pda.to/forum  ' } })
    fireEvent.click(screen.getByRole('button', { name: 'Go' }))
    expect(s.input).toEqual([{ t: 'navigate', url: '4pda.to/forum' }])
    expect(screen.queryByRole('textbox', { name: 'Page address' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Done' })).toBeEnabled()
  })

  it('cancels the editing with Esc, «Cancel» or a tap outside, sending nothing; «Clear» empties the field', async () => {
    const s = await live()
    await goLive(s)
    fireEvent.click(pill())
    fireEvent.keyDown(addressField(), { key: 'Escape' })
    expect(screen.queryByRole('textbox', { name: 'Page address' })).toBeNull()
    fireEvent.click(pill())
    fireEvent.click(screen.getByRole('button', { name: 'Clear' }))
    expect(addressField()).toHaveValue('')
    // An empty address goes nowhere.
    fireEvent.submit(addressField().form as HTMLFormElement)
    expect(screen.queryByRole('textbox', { name: 'Page address' })).toBeNull()
    fireEvent.click(pill())
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(screen.queryByRole('textbox', { name: 'Page address' })).toBeNull()
    fireEvent.click(pill())
    fireEvent.blur(addressField())
    expect(screen.queryByRole('textbox', { name: 'Page address' })).toBeNull()
    // A touch on the picture takes no focus, yet cancels too.
    fireEvent.click(pill())
    fireEvent.pointerDown(frameBox(), { pointerType: 'touch', pointerId: 7, clientX: 100, clientY: 100 })
    expect(screen.queryByRole('textbox', { name: 'Page address' })).toBeNull()
    fireEvent.pointerUp(frameBox(), { pointerType: 'touch', pointerId: 7, clientX: 100, clientY: 100 })
    expect(s.input.filter((m) => m.t !== 'pointer')).toEqual([])
  })

  it('cuts a long host at its start, so a deceptive subdomain never hides the domain that owns it', async () => {
    const s = await live()
    await goLive(s)
    s.text({ ...META, url: 'https://paypal.com.secure-login.evil.example/signin' })
    const host = document.querySelector('[data-host]') as HTMLElement
    // Right to left: an overflow is cut at the start, the end («evil.example») stays; the host reads left to right.
    expect(host).toHaveAttribute('dir', 'rtl')
    expect(host.className).toContain('truncate')
    expect(host.querySelector('bdi')).toHaveAttribute('dir', 'ltr')
    expect(host.textContent).toBe('paypal.com.secure-login.evil.example')
  })

  it('leads the pill with a state dot for a phone held upright: live, a hand-off, waiting', async () => {
    const s = await live()
    s.text({ t: 'session', title: '' })
    s.text(META)
    s.text({ t: 'state', state: 'watching' })
    s.binary(frame())
    await waitFor(() => expect(state()).toBe('watching'))
    expect(screen.getByRole('img', { name: 'Connected' })).toHaveAttribute('data-status', 'live')
    s.text({ t: 'state', state: 'live', reason: 'handoff' })
    expect(screen.getByRole('img', { name: 'Your assistant asks you to step in' })).toHaveAttribute('data-status', 'handoff')
    s.shut(1006)
    expect(screen.getByRole('img', { name: 'Connecting…' })).toHaveAttribute('data-status', 'waiting')
  })

  it('reloads the page with ↻', async () => {
    const s = await live()
    await goLive(s)
    fireEvent.click(screen.getByRole('button', { name: 'Reload page' }))
    expect(s.input).toEqual([{ t: 'reload' }])
  })

  it('shows the domain read-only in watch: no editing, no ↻, and nothing of the new input goes', async () => {
    const s = await live()
    s.text({ t: 'session', title: '' })
    s.text(META)
    s.text({ t: 'state', state: 'watching' })
    s.binary(frame())
    await waitFor(() => expect(state()).toBe('watching'))
    expect(screen.getByText('shop.example.net')).toBeInTheDocument()
    expect(document.querySelector('[data-address="read"]')).not.toBeNull()
    expect(screen.queryByRole('button', { name: /^Page address/ })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Reload page' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Paste' })).toBeNull()
  })

  it('shows no address bar before the module names an address, nor on a card', async () => {
    const s = await live()
    s.text({ ...META, url: '' })
    s.text({ t: 'state', state: 'live' })
    s.binary(frame())
    await waitFor(() => expect(state()).toBe('live'))
    expect(document.querySelector('[data-address]')).toBeNull()
    s.text(META)
    expect(document.querySelector('[data-address]')).not.toBeNull()
    s.shut(4000)
    expect(document.querySelector('[data-address]')).toBeNull()
  })

  it('draws a ring at the person’s click and at the agent’s, each in its colour, gone after 400 ms', async () => {
    const s = await live()
    await goLive(s)
    vi.useFakeTimers()
    const box = frameBox()
    fireEvent.pointerDown(box, { pointerType: 'mouse', button: 0, clientX: 640, clientY: 200, pointerId: 1 })
    fireEvent.pointerUp(box, { pointerType: 'mouse', button: 0, clientX: 640, clientY: 200, pointerId: 1 })
    expect(ripples('person')).toHaveLength(1)
    expect(ripples('person')[0].style.left).toBe('640px')
    expect(ripples('person')[0].style.top).toBe('200px')
    expect(ripples('person')[0].className).toContain('text-[#0A84FF]')
    s.text({ t: 'tap', x: 0.25, y: 0.75, by: 'agent' })
    expect(ripples('agent')).toHaveLength(1)
    expect(ripples('agent')[0].style.left).toBe('320px')
    expect(ripples('agent')[0].style.top).toBe('600px')
    expect(ripples('agent')[0].className).toContain('text-[#FF9F0A]')
    // The same point again is a new click: another ring.
    s.text({ t: 'tap', x: 0.25, y: 0.75, by: 'agent' })
    expect(ripples('agent')).toHaveLength(2)
    act(() => vi.advanceTimersByTime(400))
    expect(ripples('person')).toHaveLength(0)
    expect(ripples('agent')).toHaveLength(0)
    // A tap of anyone else's is not drawn.
    s.text({ t: 'tap', x: 0.25, y: 0.75 })
    expect(ripples('agent')).toHaveLength(0)
  })

  it('draws the agent’s rings in watch, and none for the person’s clicks there', async () => {
    const s = await live()
    s.text({ t: 'session', title: '' })
    s.text(META)
    s.text({ t: 'state', state: 'watching' })
    s.binary(frame())
    await waitFor(() => expect(state()).toBe('watching'))
    fireEvent.pointerDown(frameBox(), { pointerType: 'mouse', button: 0, clientX: 640, clientY: 200, pointerId: 1 })
    fireEvent.pointerUp(frameBox(), { pointerType: 'mouse', button: 0, clientX: 640, clientY: 200, pointerId: 1 })
    expect(ripples('person')).toHaveLength(0)
    s.text({ t: 'tap', x: 0.5, y: 0.5, by: 'agent' })
    expect(ripples('agent')).toHaveLength(1)
  })

  it('shows the module’s notices in its own words, a repeat anew, nothing for paste_done or an unknown code, each for 4 s', async () => {
    const s = await live()
    await goLive(s)
    s.text({ t: 'notice', code: 'address_refused' })
    expect(screen.getByText('This address is closed to the browser').closest('[role=status]')).not.toBeNull()
    s.text({ t: 'notice', code: 'navigate_failed' })
    expect(screen.getByText('The page didn’t open')).toBeInTheDocument()
    s.text({ t: 'notice', code: 'nothing_focused' })
    expect(screen.getByText('No field to paste into — tap a field')).toBeInTheDocument()
    expect(screen.queryByText('This address is closed to the browser')).toBeNull()
    s.text({ t: 'notice', code: 'paste_partial', n: 150, of: 3000 })
    expect(screen.getByText('Pasted 150 of 3000 characters')).toBeInTheDocument()
    s.text({ t: 'notice', code: 'paste_done', n: 3000, of: 3000 })
    s.text({ t: 'notice', code: 'Click <b>here</b>' })
    expect(screen.getByText('Pasted 150 of 3000 characters')).toBeInTheDocument()
    vi.useFakeTimers()
    s.text({ t: 'notice', code: 'address_refused' })
    act(() => vi.advanceTimersByTime(3900))
    expect(screen.getByText('This address is closed to the browser')).toBeInTheDocument()
    act(() => vi.advanceTimersByTime(200))
    expect(screen.queryByText('This address is closed to the browser')).toBeNull()
  })

  it('says the notices in Russian exactly as decided', async () => {
    await i18n.changeLanguage('ru')
    try {
      const s = await live()
      await goLive(s)
      s.text({ t: 'notice', code: 'address_refused' })
      expect(screen.getByText('Этот адрес закрыт для браузера')).toBeInTheDocument()
      s.text({ t: 'notice', code: 'navigate_failed' })
      expect(screen.getByText('Страница не открылась')).toBeInTheDocument()
      s.text({ t: 'notice', code: 'nothing_focused' })
      expect(screen.getByText('Нет поля для вставки — нажмите на поле')).toBeInTheDocument()
      s.text({ t: 'notice', code: 'paste_partial', n: 150, of: 3000 })
      expect(screen.getByText('Вставлено 150 из 3000 символов')).toBeInTheDocument()
      s.text({ t: 'notice', code: 'paste_partial', n: 1, of: 21 })
      expect(screen.getByText('Вставлено 1 из 21 символа')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Обновить страницу' })).toBeInTheDocument()
      expect(screen.getByRole('button', { name: /^Адрес страницы/ })).toBeInTheDocument()
    } finally {
      await i18n.changeLanguage('en')
    }
  })

  describe('on a phone', () => {
    const area = { width: 366, height: 600 }
    beforeEach(() => {
      const was = window.matchMedia
      vi.spyOn(window, 'matchMedia').mockImplementation((q: string) => ({ ...was(q), matches: q === '(pointer: coarse)' || was(q).matches }))
      vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(area.width)
      vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(area.height)
    })
    afterEach(() => {
      Reflect.deleteProperty(navigator, 'clipboard')
    })

    it('puts «Paste» right above ⌨, and sends the clipboard as one paste, inserted at once', async () => {
      const readText = clipboard(async () => 'Всем привет!\nPixel 9')
      const s = await live()
      await goLive(s)
      const paste = screen.getByRole('button', { name: 'Paste' })
      const kbd = screen.getByRole('button', { name: 'Keyboard' })
      // In the stick's cluster, before ⌨ (above it in a bottom corner).
      expect(paste.nextElementSibling).toBe(kbd)
      fireEvent.click(paste)
      expect(readText).toHaveBeenCalledTimes(1)
      await waitFor(() => expect(s.input).toEqual([{ t: 'paste', text: 'Всем привет!\nPixel 9', part: 1, parts: 1 }]))
    })

    it('sends a 20 000-character clipboard whole, in ordered parts that each fit a message, and shows the module’s word on it', async () => {
      const long = 'ж'.repeat(20000)
      clipboard(async () => long)
      const s = await live()
      await goLive(s)
      fireEvent.click(screen.getByRole('button', { name: 'Paste' }))
      await waitFor(() => expect(s.input).toHaveLength(7))
      const parts = s.input as { t: string; text: string; part: number; parts: number }[]
      parts.forEach((m, i) => {
        expect(m).toMatchObject({ t: 'paste', part: i + 1, parts: 7 })
        expect(new TextEncoder().encode(JSON.stringify(m)).length).toBeLessThan(8 << 10)
      })
      expect(parts.map((m) => m.text).join('')).toBe(long)
      // Nothing of its own: the module's notice says how it went.
      expect(screen.queryByText(/^Pasted/)).toBeNull()
      s.text({ t: 'notice', code: 'paste_partial', n: 19000, of: 20000 })
      expect(screen.getByText('Pasted 19000 of 20000 characters')).toBeInTheDocument()
    })

    it('says so when the browser will not read the clipboard, and sends nothing for an empty one', async () => {
      clipboard(async () => {
        throw new DOMException('denied', 'NotAllowedError')
      })
      const s = await live()
      await goLive(s)
      fireEvent.click(screen.getByRole('button', { name: 'Paste' }))
      expect(await screen.findByText('The browser didn’t let the clipboard be read')).toBeInTheDocument()
      clipboard(async () => '')
      fireEvent.click(screen.getByRole('button', { name: 'Paste' }))
      await act(() => Promise.resolve())
      expect(s.input).toEqual([])
    })

    it('puts «Paste» on the key row while the keyboard is up, between «Tab» and «Hide», keeping the keyboard', async () => {
      clipboard(async () => '123456')
      const s = await live()
      await goLive(s)
      fireEvent.click(screen.getByRole('button', { name: 'Keyboard' }))
      const field = screen.getByLabelText('Typing into the page')
      await waitFor(() => expect(field).toHaveFocus())
      const paste = screen.getByRole('button', { name: 'Paste' })
      const row = paste.closest('div')
      expect(row?.textContent).toMatch(/Tab.*Paste.*Hide/)
      // Only the row's: the stick and its «Paste» hide with the keyboard up.
      expect(screen.getAllByRole('button', { name: 'Paste' })).toHaveLength(1)
      fireEvent.pointerDown(paste)
      fireEvent.click(paste)
      await waitFor(() => expect(s.input).toEqual([{ t: 'paste', text: '123456', part: 1, parts: 1 }]))
      expect(field).toHaveFocus()
    })
  })
})
