import { configure, i18n, Toaster, type Me } from '@devxpro/mcp-gatekeeper-ui'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { HouseHeart } from 'lucide-react'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import { qk } from '@/lib/queries'
import type { TabDocument, TabPage } from '@/lib/tabs'
import type { FHAccount } from '@/lib/types'
import { RowBars, RowPage } from './RowPage'
import { Gated } from '@/test/gated'

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })
beforeAll(async () => {
  await i18n.changeLanguage('en')
})
afterEach(() => vi.restoreAllMocks())

const PAGE: TabPage = {
  version: 1,
  emoji: '👧',
  title: 'Check Bella’s homework',
  subtitle: 'today, 21:15',
  badge: { text: 'call', tone: 'accent' },
  blocks: [
    { type: 'text', title: 'Text', text: 'See whether it is done.\nIf not, sit down together.' },
    { type: 'people', title: 'Who', people: [{ id: 'alice', name: 'Alice', me: true }, { id: 'bella', name: 'Bella' }] },
    { type: 'facts', title: 'When', facts: [{ label: 'Next', value: 'today, 21:15' }, { label: 'Repeat', value: 'none' }] },
    { type: 'chart', title: 'From the future', text: 'never shown' },
  ],
  actions: [
    { id: 'done', title: 'Done' },
    { id: 'snooze', title: 'Snooze' },
    { id: 'delete', title: 'Delete reminder', style: 'destructive', confirm: 'Delete this reminder?' },
  ],
  edit: { id: 'edit', title: 'Edit', form: 'edit_task' },
}

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })

function Where() {
  return <output aria-label="path">{useLocation().pathname}</output>
}

function screenAt(
  answer: (url: string, init?: RequestInit) => Response | Promise<Response>,
  { at = '/tab/chores/today/homework', pages = true, doc }: { at?: string; pages?: boolean; doc?: TabDocument } = {},
) {
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const url = String(input)
    if (url === '/.well-known/family-hub') return json({ tab_pages: pages, form_fields: ['textarea', 'emoji', 'choice', 'people'] })
    return answer(url, init)
  })
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  qc.setQueryData<Me>(qk.me, { person: { id: 'per_1', name: 'Alice', role: 'owner', superadmin: false }, account: { id: 'acc_1', name: 'Example family' } })
  qc.setQueryData<FHAccount>(qk.account, {
    id: 'acc_1',
    name: 'Example family',
    members: [],
    invites: [],
    modules: [{ id: 'chores', name: 'Chores', description: '', enabled: true, configured: true, healthy: true, mcp_url: 'https://hub.example.com/mcp/chores', tab: { title: { en: 'Chores' }, icon: 'checklist' } }],
  } as FHAccount)
  if (doc) qc.setQueryData([...qk.tab('chores'), 'en'], doc)
  render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={[at]}>
        <Routes>
          <Route path="tab/:id/:section/:row" element={<Gated path="tab/:id/:section/:row" page={RowPage} Skeleton={RowBars} />} />
          <Route path="module/:id/:section/:row" element={<Gated path="module/:id/:section/:row" page={RowPage} Skeleton={RowBars} />} />
          <Route path="tab/:id" element={<p>The list</p>} />
        </Routes>
        <Where />
        <Toaster />
      </MemoryRouter>
    </QueryClientProvider>,
  )
  return fetch
}

const calls = (f: ReturnType<typeof screenAt>) => f.mock.calls.map(([u, i]) => `${i?.method ?? 'GET'} ${String(u)}`).filter((c) => !c.includes('well-known'))

describe('the page of a row', () => {
  it('asks for the page with the section and the row, and draws the header and the blocks in order', async () => {
    const fetch = screenAt(() => json(PAGE))
    expect(await screen.findByRole('heading', { level: 1, name: 'Check Bella’s homework' })).toBeInTheDocument()
    expect(calls(fetch)).toEqual(['GET /api/account/modules/chores/tab/page?lang=en&section=today&row=homework'])
    expect(screen.getByText('👧')).toBeInTheDocument()
    expect(screen.getByText('call').className).toContain('bg-accent-tint')
    expect(screen.getByText('call').className).toContain('rounded-full')
    expect(screen.getByText('today, 21:15', { selector: '[data-meta-line] span span' })).toBeInTheDocument()
    const headers = screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)
    expect(headers).toEqual(['Text', 'Who', 'When'])
    // The text keeps its line break and is plain text.
    const text = screen.getByText(/See whether it is done/)
    expect(text.textContent).toBe('See whether it is done.\nIf not, sit down together.')
    expect(text.className).toContain('whitespace-pre-wrap')
    expect(screen.getByText('Bella')).toBeInTheDocument()
    expect(within(screen.getByRole('region', { name: 'When' })).getByText('none')).toBeInTheDocument()
    // The block of a type from the future is skipped.
    expect(screen.queryByText('From the future')).toBeNull()
    expect(screen.queryByText('never shown')).toBeNull()
  })

  it('has "Edit" at the top right, the first action tinted, the others neutral, a destructive one as its own red card row', async () => {
    screenAt(() => json(PAGE))
    expect(await screen.findByRole('button', { name: 'Edit' })).toBeInTheDocument()
    const done = screen.getByRole('button', { name: 'Done' })
    expect(done.className).toContain('text-accent-tinted')
    expect(done.className).toContain('dark:bg-[color-mix(in_srgb,var(--accent)_22%,transparent)]')
    const snooze = screen.getByRole('button', { name: 'Snooze' })
    expect(snooze.className).not.toContain('text-accent-tinted')
    expect(snooze.className).toContain('bg-surface-1')
    // Both are 50 px, full width.
    expect(done.className).toContain('h-[50px]')
    expect(snooze.className).toContain('w-full')
    const del = screen.getByRole('button', { name: 'Delete reminder' })
    expect(del.className).toContain('text-danger-text')
    expect(del.className).toContain('h-[52px]')
    expect(del.parentElement?.className).toContain('bg-surface-1')
  })

  it('keeps every button neutral when the first action asks first (a reset never looks primary)', async () => {
    const careful: TabPage = { ...PAGE, actions: [{ id: 'reset', title: 'Forget choices', confirm: 'Forget them?' }, { id: 'done', title: 'Done' }] }
    screenAt(() => json(careful))
    const reset = await screen.findByRole('button', { name: 'Forget choices' })
    for (const b of [reset, screen.getByRole('button', { name: 'Done' })]) {
      expect(b.className).not.toContain('text-accent-tinted')
      expect(b.className).toContain('bg-surface-1')
    }
  })

  it('runs an action, reads the page again and shows the new state', async () => {
    const user = userEvent.setup()
    let snoozed = false
    const fetch = screenAt((_url, init) => {
      if (init?.method === 'POST') {
        snoozed = true
        return json({ document: { version: 1, sections: [] }, toast: 'Snoozed' })
      }
      return json({ ...PAGE, subtitle: snoozed ? 'tomorrow' : PAGE.subtitle })
    })
    await user.click(await screen.findByRole('button', { name: 'Snooze' }))
    expect(await screen.findAllByText('Snoozed')).not.toHaveLength(0)
    expect(await screen.findByText('tomorrow', { selector: '[data-meta-line] span span' })).toBeInTheDocument()
    const post = fetch.mock.calls.find(([, i]) => i?.method === 'POST')
    // `page=1` asks for the page in the answer; a hub that sends none (an older one) gets the page read again.
    expect(String(post?.[0])).toBe('/api/account/modules/chores/tab/action?lang=en&page=1')
    expect(JSON.parse(String(post?.[1]?.body))).toEqual({ section: 'today', row: 'homework', action: 'snooze' })
    expect(calls(fetch).filter((c) => c.startsWith('GET'))).toHaveLength(2)
  })

  it('takes the new page from the action’s answer: one request, no second read', async () => {
    const user = userEvent.setup()
    const fetch = screenAt((_url, init) =>
      init?.method === 'POST'
        ? json({ document: { version: 1, sections: [] }, document_rev: 'docrev', toast: 'Snoozed', page: { ...PAGE, subtitle: 'tomorrow' }, page_rev: 'pagerev' })
        : json(PAGE),
    )
    await user.click(await screen.findByRole('button', { name: 'Snooze' }))
    expect(await screen.findByText('tomorrow', { selector: '[data-meta-line] span span' })).toBeInTheDocument()
    expect(calls(fetch)).toEqual(['GET /api/account/modules/chores/tab/page?lang=en&section=today&row=homework', 'POST /api/account/modules/chores/tab/action?lang=en&page=1'])
  })

  it('goes back to the list when the answer says the row is gone', async () => {
    const user = userEvent.setup()
    const fetch = screenAt((_url, init) => (init?.method === 'POST' ? json({ document: { version: 1, sections: [] }, toast: 'Done', page_gone: true }) : json(PAGE)))
    await user.click(await screen.findByRole('button', { name: 'Done' }))
    expect(await screen.findByText('The list')).toBeInTheDocument()
    expect(calls(fetch).filter((c) => c.startsWith('GET'))).toHaveLength(1)
  })

  it('keeps every button at full opacity while an action runs; only the pressed one spins', async () => {
    const user = userEvent.setup()
    let release: (r: Response) => void = () => undefined
    screenAt((_url, init) => (init?.method === 'POST' ? new Promise<Response>((r) => (release = r)) : json(PAGE)))
    await user.click(await screen.findByRole('button', { name: 'Snooze' }))
    const snooze = screen.getByRole('button', { name: 'Snooze' })
    expect(snooze).toHaveAttribute('aria-busy', 'true')
    for (const name of ['Done', 'Edit', 'Delete reminder']) {
      const b = screen.getByRole('button', { name })
      expect(b).toBeDisabled()
      expect(b).not.toHaveAttribute('aria-busy')
      expect(b.className).not.toMatch(/(^|\s)disabled:opacity-40/)
    }
    release(json({ toast: 'Snoozed', page: PAGE }))
    await waitFor(() => expect(screen.getByRole('button', { name: 'Done' })).toBeEnabled())
  })

  it('draws the header from the list’s row while the page is on its way, never the module’s label', async () => {
    let release: (r: Response) => void = () => undefined
    screenAt(() => new Promise<Response>((r) => (release = r)), {
      doc: { version: 1, sections: [{ id: 'today', title: 'Today', rows: [{ id: 'homework', title: 'Check Bella’s homework', subtitle: 'today, 21:15', emoji: '👧', page: true }] }] },
    })
    expect(await screen.findByRole('heading', { level: 1, name: 'Check Bella’s homework' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Done' })).toBeNull()
    release(json(PAGE))
    expect(await screen.findByRole('button', { name: 'Done' })).toBeInTheDocument()
    expect(screen.getAllByRole('heading', { level: 1 })).toHaveLength(1)
  })

  it('asks the question first; after the delete the module says the row is gone and the person is back at the list', async () => {
    const user = userEvent.setup()
    let gone = false
    const fetch = screenAt((_url, init) => {
      if (init?.method === 'POST') {
        gone = true
        return json({ document: { version: 1, sections: [] }, toast: 'Deleted' })
      }
      return gone ? json({ error: 'gone', message: 'gone' }, 404) : json(PAGE)
    })
    await user.click(await screen.findByRole('button', { name: 'Delete reminder' }))
    const sheet = await screen.findByRole('alertdialog')
    expect(within(sheet).getByText('Delete this reminder?')).toBeInTheDocument()
    expect(calls(fetch).filter((c) => c.startsWith('POST'))).toHaveLength(0)
    await user.click(within(sheet).getByRole('button', { name: 'Delete reminder' }))
    expect(await screen.findByText('The list')).toBeInTheDocument()
    expect(screen.getByLabelText('path')).toHaveTextContent('/tab/chores')
  })

  it('a row that is gone when the page opens goes back to the list', async () => {
    screenAt(() => json({ error: 'gone', message: 'gone' }, 404))
    expect(await screen.findByText('The list')).toBeInTheDocument()
  })

  it('opens the edit form with the page’s ids, and reads the page again once it is saved', async () => {
    const user = userEvent.setup()
    let saved = false
    const fetch = screenAt((url, init) => {
      if (url.startsWith('/api/account/modules/chores/forms/edit_task')) {
        if (init?.method === 'POST') {
          saved = true
          return json({ toast: 'Saved' })
        }
        return json({ id: 'edit_task', title: { en: 'Edit' }, fields: [{ key: 'title', label: { en: 'Title' }, type: 'text', required: true, value: 'Check' }] })
      }
      return json({ ...PAGE, title: saved ? 'Renamed' : PAGE.title })
    })
    await user.click(await screen.findByRole('button', { name: 'Edit' }))
    expect(await screen.findByLabelText('Title')).toHaveValue('Check')
    expect(calls(fetch)).toContain('GET /api/account/modules/chores/forms/edit_task?lang=en&section=today&row=homework&action=edit')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByRole('heading', { level: 1, name: 'Renamed' })).toBeInTheDocument()
  })

  it('goes back to the list at once when the hub does not serve pages', async () => {
    const fetch = screenAt(() => json(PAGE), { pages: false })
    expect(await screen.findByText('The list')).toBeInTheDocument()
    // The page is read alongside the discovery (no waterfall on a deep link): that one read, nothing else.
    expect(calls(fetch).filter((c) => !c.includes('/tab/page?'))).toEqual([])
  })

  it('is its own page under /module/ for a module that is not in the tab bar', async () => {
    screenAt(() => json(PAGE), { at: '/module/chores/today/homework' })
    expect(await screen.findByRole('heading', { level: 1, name: 'Check Bella’s homework' })).toBeInTheDocument()
  })

  it('shows the hub’s words and a retry for an error', async () => {
    const user = userEvent.setup()
    let n = 0
    screenAt(() => (n++ === 0 ? json({ error: 'upstream', message: 'The service did not answer.' }, 502) : json(PAGE)))
    expect(await screen.findByText("The service didn't answer. Try later.")).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Try again' }))
    await waitFor(() => expect(screen.getByRole('heading', { level: 1, name: 'Check Bella’s homework' })).toBeInTheDocument())
  })

  it('draws a 64 px header tile from the page’s lead: a monogram, or a symbol; the emoji only without one', async () => {
    const { container, unmount } = (() => {
      screenAt(() => json({ ...PAGE, lead: { monogram: 'm', key: 'alice' } }))
      return { container: document.body, unmount: () => undefined }
    })()
    await screen.findByRole('heading', { level: 1, name: 'Check Bella’s homework' })
    const tile = container.querySelector('[data-lead="monogram"]') as HTMLElement
    expect(tile).toHaveTextContent('M')
    expect(tile.className).toContain('size-16')
    expect(screen.queryByText('👧')).toBeNull()
    unmount()
  })

  it('shows a spinner on the button that runs and turns every button off meanwhile; icons sit before the labels', async () => {
    const user = userEvent.setup()
    let release: () => void = () => undefined
    const gate = new Promise<void>((r) => (release = r))
    screenAt(async (_url, init) => {
      if (init?.method === 'POST') {
        await gate
        return json({ toast: 'Snoozed' })
      }
      return json({ ...PAGE, actions: PAGE.actions?.map((a) => (a.id === 'snooze' ? { ...a, icon: 'pause' } : a)) })
    })
    const snooze = await screen.findByRole('button', { name: 'Snooze' })
    expect(snooze.querySelector('svg')).not.toBeNull()
    await user.click(snooze)
    await waitFor(() => expect(snooze).toHaveAttribute('aria-busy', 'true'))
    expect(screen.getByRole('button', { name: 'Done' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Delete reminder' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Edit' })).toBeDisabled()
    release()
    await waitFor(() => expect(screen.getByRole('button', { name: 'Done' })).toBeEnabled())
  })
})

describe('live sessions from a row’s page', () => {
  it('opens the module’s tab for a `live` action when the hub does not serve the viewer, posting nothing', async () => {
    const user = userEvent.setup()
    const fetch = screenAt(() => json({ ...PAGE, actions: [{ id: 'screen', title: 'Open the screen', live: 'l-0123456789abcdef' }] }))
    await user.click(await screen.findByRole('button', { name: 'Open the screen' }))
    await waitFor(() => expect(screen.getByLabelText('path')).toHaveTextContent(/^\/tab\/chores$/))
    expect(calls(fetch).filter((c) => c.startsWith('POST'))).toEqual([])
  })

  it('follows the session an action’s answer names in place of its toast', async () => {
    const user = userEvent.setup()
    screenAt((_url, init) => (init?.method === 'POST' ? json({ live: 'l-0123456789abcdef', toast: 'Update the app' }) : json(PAGE)))
    await user.click(await screen.findByRole('button', { name: 'Snooze' }))
    await waitFor(() => expect(screen.getByLabelText('path')).toHaveTextContent(/^\/tab\/chores$/))
    expect(screen.queryByText('Update the app')).toBeNull()
  })
})
