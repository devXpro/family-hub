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
import type { TabDocument } from '@/lib/tabs'
import type { FHAccount } from '@/lib/types'
import { ModuleScreenPage, ModuleTabPage } from './ModuleTab'

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })
beforeAll(async () => {
  await i18n.changeLanguage('en')
})
afterEach(() => vi.restoreAllMocks())

const doc = (over: Partial<TabDocument> = {}): TabDocument => ({
  version: 1,
  title: 'Chores this week',
  sections: [
    {
      id: 'today',
      title: 'Today',
      footer: 'Once a minute.',
      rows: [
        {
          id: 'dishes',
          title: 'Dishes',
          actions: [
            { id: 'done', title: 'Done' },
            { id: 'delete', title: 'Delete', style: 'destructive', confirm: 'Delete “Dishes”?' },
            { id: 'hand', title: 'Hand over' },
          ],
        },
        { id: 'recipe', title: 'Pancakes', url: 'https://example.com/recipes/pancakes' },
      ],
    },
  ],
  ...over,
})

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })
}

/**
 * page renders /tab/chores (or `at`) with the account already in the cache; `answer` is the hub for every other
 * request. `pinned` is the viewer's pin on the account's tab: absent on a hub without pins.
 */
function page(answer: (url: string, init?: RequestInit) => Response | Promise<Response>, { at = '/tab/chores', pinned }: { at?: string; pinned?: boolean } = {}) {
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => answer(String(input), init))
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  qc.setQueryData<Me>(qk.me, { person: { id: 'per_1', name: 'Alice', role: 'owner', superadmin: false }, account: { id: 'acc_1', name: 'Example family' } })
  qc.setQueryData<FHAccount>(qk.account, {
    id: 'acc_1',
    name: 'Example family',
    members: [],
    invites: [],
    modules: [
      {
        id: 'chores',
        name: 'Chores',
        description: '',
        enabled: true,
        configured: true,
        healthy: true,
        mcp_url: 'https://hub.example.com/mcp/chores',
        tab: { title: { en: 'Chores', pl: 'Obowiązki' }, icon: 'checklist', ...(pinned !== undefined && { pinned }) },
      },
    ],
  } as FHAccount)
  render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={[at]}>
        <Routes>
          <Route path="tab/:id" element={<ModuleTabPage />} />
          <Route path="module/:id" element={<ModuleScreenPage />} />
          <Route path="connect" element={<p>Services page</p>} />
        </Routes>
        <Where />
        <Toaster />
      </MemoryRouter>
    </QueryClientProvider>,
  )
  return fetch
}

/** Where shows the router's path, for the tests of the routes. */
function Where() {
  return <output aria-label="path">{useLocation().pathname}</output>
}

const calls = (fetch: ReturnType<typeof page>) => fetch.mock.calls.map(([u, i]) => `${i?.method ?? 'GET'} ${String(u)}`)

describe('the tab page', () => {
  it('asks for the document in the language the person reads and draws it with its title', async () => {
    const fetch = page(() => json(doc()))
    expect(await screen.findByRole('heading', { level: 1, name: 'Chores this week' })).toBeInTheDocument()
    expect(calls(fetch)).toEqual(['GET /api/account/modules/chores/tab?lang=en'])
    expect(screen.getByText('Today')).toBeInTheDocument()
    expect(screen.getByText('Once a minute.')).toBeInTheDocument()
  })

  it('uses the tab label as its title when the document has none', async () => {
    page(() => json(doc({ title: undefined })))
    expect(await screen.findByRole('heading', { level: 1, name: 'Chores' })).toBeInTheDocument()
  })

  it('runs an action without a question at once, shows the new document and the toast', async () => {
    const user = userEvent.setup()
    const fetch = page((_url, init) =>
      init?.method === 'POST'
        ? json({ document: doc({ sections: [{ id: 'today', title: 'Today', rows: [{ id: 'recipe', title: 'Pancakes' }] }] }), toast: 'Marked done' })
        : json(doc()),
    )
    await user.click(await screen.findByRole('button', { name: 'Actions for Dishes' }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Done' }))
    expect(await screen.findAllByText('Marked done')).not.toHaveLength(0)
    await waitFor(() => expect(screen.queryByText('Dishes')).not.toBeInTheDocument())
    const post = fetch.mock.calls.find(([, i]) => i?.method === 'POST')
    expect(String(post?.[0])).toBe('/api/account/modules/chores/tab/action?lang=en')
    expect(JSON.parse(String(post?.[1]?.body))).toEqual({ section: 'today', row: 'dishes', action: 'done' })
    expect(new Headers(post?.[1]?.headers).get('X-Family-Hub')).toBe('1')
  })

  it('asks the action’s question first, in a destructive sheet; cancel runs nothing', async () => {
    const user = userEvent.setup()
    const fetch = page(() => json(doc()))
    await user.click(await screen.findByRole('button', { name: 'Actions for Dishes' }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Delete' }))
    const ask = await screen.findByRole('alertdialog')
    expect(within(ask).getByText('Delete “Dishes”?')).toBeInTheDocument()
    await user.click(within(ask).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
    expect(calls(fetch).filter((c) => c.startsWith('POST'))).toEqual([])
  })

  it('runs the confirmed action; without a document in the answer it reads the tab again', async () => {
    const user = userEvent.setup()
    let after = false
    const fetch = page((_url, init) => {
      if (init?.method === 'POST') {
        after = true
        return json({ toast: 'Deleted' })
      }
      return json(after ? doc({ sections: [{ id: 'today', rows: [{ id: 'recipe', title: 'Pancakes' }] }] }) : doc())
    })
    await user.click(await screen.findByRole('button', { name: 'Actions for Dishes' }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Delete' }))
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(screen.queryByText('Dishes')).not.toBeInTheDocument())
    expect(calls(fetch).filter((c) => c.startsWith('GET'))).toHaveLength(2)
    expect(screen.getAllByText('Deleted')).not.toHaveLength(0)
  })

  it('shows the module’s own sentence when it refuses an action', async () => {
    const user = userEvent.setup()
    page((_url, init) => (init?.method === 'POST' ? json({ error: 'action_refused', message: 'Chores can be handed over on Mondays only.' }, 422) : json(doc())))
    await user.click(await screen.findByRole('button', { name: 'Actions for Dishes' }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Hand over' }))
    expect((await screen.findAllByText('Chores can be handed over on Mondays only.')).length).toBeGreaterThan(0)
    // The document stays as it was.
    expect(screen.getByRole('button', { name: 'Actions for Dishes' })).toBeInTheDocument()
  })

  it('says the hub’s words for any other error of an action', async () => {
    const user = userEvent.setup()
    page((_url, init) => (init?.method === 'POST' ? json({ error: 'upstream', message: 'the module chores did not answer' }, 502) : json(doc())))
    await user.click(await screen.findByRole('button', { name: 'Actions for Dishes' }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Done' }))
    expect((await screen.findAllByText("The service didn't answer. Try later.")).length).toBeGreaterThan(0)
  })

  it('shows the host before a link opens, and opens it once, without the opener', async () => {
    const user = userEvent.setup()
    const open = vi.spyOn(window, 'open').mockReturnValue(null)
    page(() => json(doc()))
    await user.click(await screen.findByRole('button', { name: /Pancakes/ }))
    const ask = await screen.findByRole('alertdialog')
    expect(within(ask).getByText('example.com opens in a new tab.')).toBeInTheDocument()
    expect(open).not.toHaveBeenCalled()
    await user.click(within(ask).getByRole('button', { name: 'Open' }))
    expect(open).toHaveBeenCalledExactlyOnceWith('https://example.com/recipes/pancakes', '_blank', 'noopener,noreferrer')
  })

  it('opens nothing when the person cancels', async () => {
    const user = userEvent.setup()
    const open = vi.spyOn(window, 'open').mockReturnValue(null)
    page(() => json(doc()))
    await user.click(await screen.findByRole('button', { name: /Pancakes/ }))
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Cancel' }))
    expect(open).not.toHaveBeenCalled()
  })
})

describe('the tab page, when it cannot show the document', () => {
  it('shows the hub’s words and a retry for an error, and loads again on retry', async () => {
    const user = userEvent.setup()
    let n = 0
    const fetch = page(() => (++n === 1 ? json({ error: 'upstream', message: 'x' }, 502) : json(doc())))
    await user.click(await screen.findByRole('button', { name: 'Try again' }))
    expect(await screen.findByRole('button', { name: 'Actions for Dishes' })).toBeInTheDocument()
    expect(fetch).toHaveBeenCalledTimes(2)
  })

  it('says a switched-off service is off', async () => {
    page(() => json({ error: 'module_off', message: 'off' }, 403))
    expect(await screen.findByText('This service is switched off')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Go home' })).toBeInTheDocument()
  })

  it('shows the not-found page for a module that has no such tab', async () => {
    page(() => json({ error: 'not_found', message: 'no such module' }, 404))
    expect(await screen.findAllByText("This page doesn't exist")).not.toHaveLength(0)
  })

  it('shows the module’s empty state, or the hub’s own words without one', async () => {
    const fetch = page(() => json(doc({ sections: [{ id: 'a', rows: [] }], empty: { title: 'No chores', text: 'Enjoy the rest.' } })))
    expect(await screen.findByText('No chores')).toBeInTheDocument()
    expect(screen.getByText('Enjoy the rest.')).toBeInTheDocument()
    expect(fetch).toHaveBeenCalled()
  })
})

describe('the screen without a tab', () => {
  it.each([false, true])('shows a module’s document at /module/:id under "Services" with a way back (pinned: %s)', async (pinned) => {
    const view = page(() => json(doc()), { at: '/module/chores', pinned })
    expect(await screen.findByRole('heading', { level: 1, name: 'Chores this week' })).toBeInTheDocument()
    expect(screen.getByLabelText('path')).toHaveTextContent('/module/chores')
    expect(screen.getByRole('button', { name: 'Back: Services' })).toBeInTheDocument()
    expect(calls(view)).toEqual(['GET /api/account/modules/chores/tab?lang=en'])
  })

  it('takes /tab/:id of a module the viewer has not pinned to /module/:id', async () => {
    page(() => json(doc()), { pinned: false })
    expect(await screen.findByRole('heading', { level: 1, name: 'Chores this week' })).toBeInTheDocument()
    expect(screen.getByLabelText('path')).toHaveTextContent('/module/chores')
  })

  it.each([true, undefined])('keeps /tab/:id of a pinned module, and of a hub without pins (pinned: %s)', async (pinned) => {
    page(() => json(doc()), { pinned })
    expect(await screen.findByRole('heading', { level: 1, name: 'Chores this week' })).toBeInTheDocument()
    expect(screen.getByLabelText('path')).toHaveTextContent('/tab/chores')
    expect(screen.queryByRole('button', { name: 'Back: Services' })).not.toBeInTheDocument()
  })

  it('says not found for a module that has no tab', async () => {
    page(() => json({ error: 'not_found', message: 'no such module' }, 404), { at: '/module/nowhere' })
    expect(await screen.findAllByText("This page doesn't exist")).not.toHaveLength(0)
  })
})
