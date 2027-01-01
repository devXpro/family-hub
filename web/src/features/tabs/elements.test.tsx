import { configure, i18n, Toaster, type Me } from '@devxpro/mcp-gatekeeper-ui'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { HouseHeart } from 'lucide-react'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import { qk } from '@/lib/queries'
import type { TabDocument, TabPage, TabSection } from '@/lib/tabs'
import type { FHAccount } from '@/lib/types'
import { ModuleSectionTabPage, ModuleTabPage } from './ModuleTab'
import { QrBlock, StepsBlock } from './parts'
import { RowBars, RowPage } from './RowPage'
import { SectionView, TabView } from './TabView'
import { Gated } from '@/test/gated'

// The generic elements of the UI build and the renderer rules (docs/CONTRACT.md "Tabs").

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })
beforeAll(async () => {
  await i18n.changeLanguage('en')
})
afterEach(() => vi.restoreAllMocks())

const LIVE = 'l-0123456789abcdef'
const noop = () => undefined

/** onPhone makes the web narrower than 600 px for the test (the setup's matchMedia answers min-width queries only). */
function onPhone() {
  const was = window.matchMedia
  window.matchMedia = ((query: string) => ({ ...was(query), matches: query.includes('max-width') || query.includes('min-width') ? query.includes('max-width') : false })) as typeof window.matchMedia
  return () => {
    window.matchMedia = was
  }
}

function view(doc: TabDocument, extra: Partial<Parameters<typeof TabView>[0]> = {}) {
  const handlers = { onOpenUrl: vi.fn(), onActions: vi.fn(), onTap: vi.fn(), onAttention: vi.fn() }
  render(
    <QueryClientProvider client={new QueryClient()}><MemoryRouter>
      <TabView doc={doc} sectionTo={(s) => `/tab/x/section/${s}`} liveTo={(s) => `/live/x/${s}`} {...handlers} {...extra} />
    </MemoryRouter></QueryClientProvider>,
  )
  return handlers
}

const FILES: TabSection = {
  id: 'files',
  title: 'Files',
  search: 'Search files',
  footer: '7 files.',
  rows: [
    { id: 'f1', title: 'Tickets.pdf', subtitle: '248 KB · 2 h ago', lead: { symbol: 'file-pdf', tone: 'success' }, badge: { text: 'shared', tone: 'accent' }, actions: [{ id: 'd', title: 'Download', url: 'https://example.net/x' }] },
    { id: 'f2', title: 'Invoice.pdf', subtitle: '96 KB · yesterday', lead: { symbol: 'file-pdf' }, actions: [{ id: 'd', title: 'Download', url: 'https://example.net/y' }] },
    { id: 'f3', title: 'Shop.png', subtitle: '1.4 MB · yesterday', lead: { symbol: 'file-image' }, actions: [{ id: 'd', title: 'Download', url: 'https://example.net/z' }] },
  ],
}

describe('the attention card', () => {
  const attention = {
    title: 'Solve the captcha on shop.example.net',
    subtitle: "Your assistant's request · since 12:18",
    action: { id: 'screen', title: 'Open browser screen', icon: 'screen', live: LIVE },
  }

  it('stands above the sections under the hub’s «Waiting for you», with the module’s words and a live link', () => {
    view({ version: 1, attention, sections: [{ id: 's', title: 'Session', rows: [{ id: 'r', title: 'Running' }] }] })
    const card = screen.getByRole('region', { name: 'Waiting for you' })
    expect(card.compareDocumentPosition(screen.getByRole('region', { name: 'Session' })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(within(card).getByText('Solve the captcha on shop.example.net').className).toContain('line-clamp-3')
    // The subtitle is a meta line: its parts, never cut.
    expect(within(card).getByText("Your assistant's request")).toBeInTheDocument()
    expect(within(card).getByText('since 12:18')).toBeInTheDocument()
    expect(card.querySelector('.line-clamp-3 [data-meta-line]')).toBeNull()
    expect(card.querySelector('[data-attention="warning"]')).not.toBeNull()
    expect(within(card).getByRole('link', { name: 'Open browser screen' })).toHaveAttribute('href', `/live/x/${LIVE}`)
  })

  it('runs any other kind of action through the page, and says danger when the module does', async () => {
    const h = view({ version: 1, attention: { ...attention, tone: 'danger', action: { id: 'pay', title: 'Pay now' } }, sections: [] })
    expect(document.querySelector('[data-attention="danger"]')).not.toBeNull()
    await userEvent.click(screen.getByRole('button', { name: 'Pay now' }))
    expect(h.onAttention).toHaveBeenCalledWith({ id: 'pay', title: 'Pay now' })
    // With no rows at all it stands above the empty state.
    expect(screen.getByText('Nothing here yet')).toBeInTheDocument()
  })
})

describe('the renderer rules', () => {
  it('puts a magnifier with a 44 px target in a searchable section’s header, to its page with the search focused', () => {
    view({ version: 1, sections: [FILES] })
    const link = screen.getByRole('link', { name: 'Search files' })
    expect(link).toHaveAttribute('href', '/tab/x/section/files?search=1')
    expect(link.className).toContain('size-11')
  })

  it('draws a row with a url with the open glyph and no «…» (R7)', () => {
    view({ version: 1, sections: [{ id: 's', rows: [{ id: 'r', title: 'Recipe', url: 'https://example.net/r', actions: [{ id: 'a', title: 'Share' }] }] }] })
    expect(screen.queryByRole('button', { name: 'Actions for Recipe' })).toBeNull()
  })

  it('draws a tap row with a danger lead in red (R6)', () => {
    view({ version: 1, sections: [{ id: 's', rows: [{ id: 'reset', title: 'Reset profile', lead: { symbol: 'reset', tone: 'danger' }, tap: 'reset', actions: [{ id: 'reset', title: 'Reset', style: 'destructive', confirm: 'Sure?' }] }] }] })
    expect(screen.getByText('Reset profile').className).toContain('text-danger-text')
  })

  it('draws a file type in its own tint on the neutral tile, whatever the tone', () => {
    view({ version: 1, sections: [FILES] })
    const tile = screen.getByText('Tickets.pdf').closest('.fh-row')?.querySelector<HTMLElement>('[data-lead="symbol"]')
    expect(tile?.style.getPropertyValue('--tint-light')).toBe('#FF3B30')
    expect(tile?.className).toContain('text-[var(--tint-light)]')
    expect(tile?.className).not.toContain('text-success')
  })

  it('keeps a badge whole beside the meta line, cuts an ordinary line after 3 lines and never a status line (R3–R5)', () => {
    view({
      version: 1,
      sections: [
        {
          id: 's',
          rows: [
            { id: 'a', title: 'Ordinary', subtitle: 'one · two', badge: { text: 'shared', tone: 'accent' } },
            { id: 'b', title: 'Failed', subtitle: 'the router did not answer · since 12:12', lead: { symbol: 'failed', tone: 'danger' } },
          ],
        },
      ],
    })
    const ordinary = screen.getByText('Ordinary').closest('.fh-row') as HTMLElement
    expect(ordinary.querySelector('[data-meta-line] .line-clamp-3')).not.toBeNull()
    expect(within(ordinary).getByText('shared').parentElement?.className).toContain('whitespace-nowrap')
    const failed = screen.getByText('Failed').closest('.fh-row') as HTMLElement
    expect(failed.querySelector('[data-meta-line] .line-clamp-3')).toBeNull()
  })

  it('shows the phone’s footer on a phone only', () => {
    const section: TabSection = { id: 'v', title: 'Vault', footer: 'Scan the code on the iPhone.', phone: { footer: 'Copy the code.' }, rows: [{ id: 'r', title: 'Code' }] }
    view({ version: 1, sections: [section] })
    expect(screen.getByText('Scan the code on the iPhone.')).toBeInTheDocument()
    const restore = onPhone()
    try {
      render(
        <QueryClientProvider client={new QueryClient()}><MemoryRouter>
          <TabView doc={{ version: 1, sections: [{ ...section, id: 'v2' }] }} onOpenUrl={noop} onActions={noop} onTap={noop} />
        </MemoryRouter></QueryClientProvider>,
      )
      expect(screen.getByText('Copy the code.')).toBeInTheDocument()
    } finally {
      restore()
    }
  })
})

describe('the section page’s search', () => {
  it('is focused when asked, filters, says how many it found in place of the footer, and clears', async () => {
    render(
      <QueryClientProvider client={new QueryClient()}><MemoryRouter>
        <SectionView s={FILES} focusSearch onOpenUrl={noop} onActions={noop} onTap={noop} />
      </MemoryRouter></QueryClientProvider>,
    )
    const field = screen.getByRole('searchbox', { name: 'Search files' })
    expect(field).toHaveFocus()
    expect(field.className).toContain('caret-accent')
    expect(field.className).toContain('focus-visible:outline-solid')
    expect(screen.getByText('7 files.')).toBeInTheDocument()
    await userEvent.type(field, 'pdf')
    expect(screen.getByText('2 of 3 found')).toBeInTheDocument()
    expect(screen.queryByText('7 files.')).toBeNull()
    expect(screen.queryByText('Shop.png')).toBeNull()
    await userEvent.click(screen.getByRole('button', { name: 'Clear' }))
    expect(field).toHaveValue('')
    expect(screen.getByText('Shop.png')).toBeInTheDocument()
    await userEvent.type(field, 'zzz')
    expect(screen.getByText('Nothing found')).toBeInTheDocument()
  })
})

describe('the qr and steps blocks', () => {
  it('draws the QR first on a wide screen, then the code, and copies the text a scan gives', async () => {
    const write = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: write }, configurable: true })
    Object.defineProperty(window, 'isSecureContext', { value: true, configurable: true })
    render(
      <>
        <QrBlock text="K7QXM2PAR9TDW4HE" caption="K7QX M2PA R9TD W4HE" />
        <Toaster />
      </>,
    )
    const qr = screen.getByRole('img', { name: 'K7QX M2PA R9TD W4HE' })
    const code = screen.getByText('K7QX M2PA R9TD W4HE', { selector: 'code' })
    expect(qr.compareDocumentPosition(code) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Show QR code' })).toBeNull()
    await userEvent.click(screen.getByRole('button', { name: 'Copy' }))
    expect(write).toHaveBeenCalledWith('K7QXM2PAR9TDW4HE')
    expect(await screen.findAllByText('Copied')).not.toHaveLength(0)
  })

  it('puts the code first on a phone, with «Show QR code» that shows it above the code and goes', async () => {
    const restore = onPhone()
    try {
      render(<QrBlock text="K7QXM2PAR9TDW4HE" caption="K7QX M2PA R9TD W4HE" />)
      expect(screen.queryByRole('img')).toBeNull()
      await userEvent.click(screen.getByRole('button', { name: 'Show QR code' }))
      const qr = screen.getByRole('img', { name: 'K7QX M2PA R9TD W4HE' })
      expect(qr.compareDocumentPosition(screen.getByText('K7QX M2PA R9TD W4HE', { selector: 'code' })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
      expect(screen.queryByRole('button', { name: 'Show QR code' })).toBeNull()
    } finally {
      restore()
    }
  })

  it('numbers the steps, every one a text node', () => {
    render(<StepsBlock steps={['Open <b>Vault</b>.', 'Scan.']} />)
    const items = screen.getAllByRole('listitem')
    expect(items).toHaveLength(2)
    expect(items[0]).toHaveTextContent('1Open <b>Vault</b>.')
  })
})

// ---------------------------------------------------------------- the page and the tab with the hub's own action kinds

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })

function Where() {
  const l = useLocation()
  return <output aria-label="path">{l.pathname + l.search}</output>
}

function hub(at: string, answer: (url: string, init?: RequestInit) => Response) {
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const url = String(input)
    if (url === '/.well-known/family-hub') return json({ tab_pages: true, live: true })
    return answer(url, init)
  })
  const opened = vi.spyOn(window, 'open').mockReturnValue(null)
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  qc.setQueryData<Me>(qk.me, { person: { id: 'per_1', name: 'Alice', role: 'owner', superadmin: false }, account: { id: 'acc_1', name: 'Example family' } })
  qc.setQueryData<FHAccount>(qk.account, {
    id: 'acc_1',
    name: 'Example family',
    members: [],
    invites: [],
    modules: [{ id: 'web', name: 'Web', description: '', enabled: true, configured: true, healthy: true, mcp_url: 'https://hub.example.com/mcp/web', tab: { title: { en: 'Web' }, icon: 'globe' } }],
  } as FHAccount)
  render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={[at]}>
        <Routes>
          <Route path="tab/:id" element={<Gated path="tab/:id" page={ModuleTabPage} />} />
          <Route path="tab/:id/section/:section" element={<Gated path="tab/:id/section/:section" page={ModuleSectionTabPage} />} />
          <Route path="tab/:id/:section/:row" element={<Gated path="tab/:id/:section/:row" page={RowPage} Skeleton={RowBars} />} />
          <Route path="live/:module/:session" element={<p>The screen</p>} />
        </Routes>
        <Where />
        <Toaster />
      </MemoryRouter>
    </QueryClientProvider>,
  )
  return { fetch, opened }
}

const posts = (fetch: { mock: { calls: unknown[][] } }) => fetch.mock.calls.filter((call) => (call[1] as RequestInit | undefined)?.method === 'POST')

describe('the hub’s own action kinds on a tab', () => {
  const origin = window.location.origin
  const DOC: TabDocument = {
    version: 1,
    sections: [
      {
        id: 'files',
        title: 'Files',
        rows: [
          {
            id: 'f1',
            title: 'Tickets.pdf',
            actions: [
              { id: 'download', title: 'Download', icon: 'download', url: `${origin}/api/web/public/f/T0k3n/tickets.pdf` },
              { id: 'elsewhere', title: 'Open the shop', url: 'https://shop.example.net/order' },
              { id: 'copy-link', title: 'Copy link', icon: 'copy', copy: `${origin}/api/web/public/f/T0k3n/tickets.pdf` },
              { id: 'screen', title: 'Open browser screen', icon: 'screen', live: LIVE },
              { id: 'delete', title: 'Delete', icon: 'trash', style: 'destructive', confirm: 'Delete it?' },
            ],
          },
        ],
      },
    ],
  }
  const menu = async () => {
    await userEvent.click(await screen.findByRole('button', { name: 'Actions for Tickets.pdf' }))
    return screen.findByRole('dialog')
  }

  it('copies a text with the hub’s toast, never asking the module', async () => {
    const write = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: write }, configurable: true })
    Object.defineProperty(window, 'isSecureContext', { value: true, configurable: true })
    const { fetch } = hub('/tab/web', () => json(DOC))
    await userEvent.click(within(await menu()).getByRole('button', { name: 'Copy link' }))
    await waitFor(() => expect(write).toHaveBeenCalledWith(`${origin}/api/web/public/f/T0k3n/tickets.pdf`))
    expect(await screen.findAllByText('Copied')).not.toHaveLength(0)
    expect(posts(fetch)).toHaveLength(0)
  })

  it('opens the module’s own public file at once, and asks with the host for any other link (R9)', async () => {
    const { fetch, opened } = hub('/tab/web', () => json(DOC))
    await userEvent.click(within(await menu()).getByRole('button', { name: 'Download' }))
    expect(opened).toHaveBeenCalledWith(`${origin}/api/web/public/f/T0k3n/tickets.pdf`, '_blank', 'noopener,noreferrer')
    await userEvent.click(within(await menu()).getByRole('button', { name: 'Open the shop' }))
    const ask = await screen.findByRole('alertdialog')
    expect(ask).toHaveTextContent('Open this link?')
    expect(ask).toHaveTextContent('shop.example.net')
    await userEvent.click(within(ask).getByRole('button', { name: 'Open' }))
    expect(opened).toHaveBeenLastCalledWith('https://shop.example.net/order', '_blank', 'noopener,noreferrer')
    expect(posts(fetch)).toHaveLength(0)
  })

  it('opens a live session’s screen on the hub’s own route, and draws a destructive item red', async () => {
    hub('/tab/web', () => json(DOC))
    const sheet = await menu()
    const del = within(sheet).getByRole('button', { name: 'Delete' })
    expect(del.querySelector('svg')?.getAttribute('class')).toContain('text-danger-text')
    await userEvent.click(within(sheet).getByRole('button', { name: 'Open browser screen' }))
    expect(await screen.findByText('The screen')).toBeInTheDocument()
    expect(screen.getByLabelText('path')).toHaveTextContent(`/live/web/${LIVE}`)
  })

  it('opens the screen of a session a posted action names, instead of its toast', async () => {
    const doc: TabDocument = { version: 1, sections: [{ id: 's', rows: [{ id: 'run', title: 'Running', actions: [{ id: 'open', title: 'Open' }, { id: 'end', title: 'End' }] }] }] }
    hub('/tab/web', (_url, init) => (init?.method === 'POST' ? json({ toast: 'Opened', live: LIVE }) : json(doc)))
    await userEvent.click(await screen.findByRole('button', { name: 'Actions for Running' }))
    await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Open' }))
    expect(await screen.findByText('The screen')).toBeInTheDocument()
    expect(screen.queryByText('Opened')).toBeNull()
  })

  it('focuses the section page’s search when the magnifier opened it', async () => {
    hub('/tab/web/section/files?search=1', () => json({ ...DOC, sections: [{ ...(DOC.sections ?? [])[0], search: true }] }))
    expect(await screen.findByRole('searchbox', { name: 'Search' })).toHaveFocus()
  })
})

describe('a page’s new blocks', () => {
  const PAGE: TabPage = {
    version: 1,
    title: 'Connected',
    subtitle: 'Checked · 2 min ago',
    blocks: [
      { type: 'facts', facts: [{ label: 'Browser key', value: 'YWKM KTLR HZN7 PWC2', mono: true }, { label: 'Checked', value: '2 min ago' }] },
      { type: 'steps', title: 'How to connect', steps: ['Open Vault.', 'Scan the code.'], phone: { steps: ['Copy the code.'] } },
      { type: 'qr', title: 'Scan it', text: 'K7QXM2PAR9TDW4HE' },
    ],
    actions: [{ id: 'copy', title: 'Copy key', copy: 'YWKM KTLR HZN7 PWC2' }],
  }

  it('draws mono facts selectable in the monospaced face, the steps, and the QR with its text when there is no caption', async () => {
    hub('/tab/web/vault/connected', () => json(PAGE))
    const key = await screen.findByText('YWKM KTLR HZN7 PWC2')
    expect(key.className).toContain('font-mono')
    expect(key.className).toContain('select-text')
    expect(screen.getByText('2 min ago', { selector: 'dd' }).className).not.toContain('font-mono')
    expect(screen.getByText('Open Vault.')).toBeInTheDocument()
    expect(screen.queryByText('Copy the code.')).toBeNull()
    expect(screen.getByText('K7QXM2PAR9TDW4HE', { selector: 'code' })).toBeInTheDocument()
    expect(screen.getByRole('img', { name: 'K7QXM2PAR9TDW4HE' })).toBeInTheDocument()
  })
})

describe('rows of 4 lines and more', () => {
  it('pin the lead and «…» to the title line only while 4 lines tall, never latching a moment’s layout', async () => {
    // jsdom lays nothing out: the row's text block reports the height the test gives, and the observer fires on demand.
    let height = 100
    const observers: (() => void)[] = []
    const was = globalThis.ResizeObserver
    globalThis.ResizeObserver = class {
      constructor(cb: () => void) {
        observers.push(cb)
      }
      observe = () => undefined
      disconnect = () => undefined
      unobserve = () => undefined
    } as unknown as typeof ResizeObserver
    const spy = vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockImplementation(() => height)
    try {
      view({ version: 1, sections: [{ id: 's', rows: [{ id: 'r', title: 'Running', subtitle: 'since 12:10', lead: { symbol: 'play' }, actions: [{ id: 'a', title: 'End' }, { id: 'b', title: 'Open' }] }] }] })
      const row = screen.getByText('Running').closest('.fh-row') as HTMLElement
      expect(row.className).toContain('items-start')
      // The page settles: two lines. The row centres its lead and «…» again.
      height = 52
      await act(async () => observers.forEach((fire) => fire()))
      expect(row.className).toContain('items-center')
      expect(row.className).not.toContain('items-start')
    } finally {
      spy.mockRestore()
      globalThis.ResizeObserver = was
    }
  })
})
