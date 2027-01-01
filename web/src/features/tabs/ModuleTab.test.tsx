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
import { ModuleScreenPage, ModuleSectionTabPage, ModuleTabPage } from './ModuleTab'
import { Gated } from '@/test/gated'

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
          <Route path="tab/:id" element={<Gated path="tab/:id" page={ModuleTabPage} />} />
          <Route path="module/:id" element={<Gated path="module/:id" page={ModuleScreenPage} />} />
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
    // A row's action asks for the row's page in the answer (`page=1`).
    expect(String(post?.[0])).toBe('/api/account/modules/chores/tab/action?lang=en&page=1')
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

  it.each([
    ['not for this person any more', 403, 'module_off', 'This service is switched off'],
    ['gone', 404, 'not_found', "This page doesn't exist"],
    ['not to be read right now', 500, 'internal', undefined],
  ])('a tab on show that is %s', async (_, status, error, says) => {
    const user = userEvent.setup()
    let refused = false
    page((_url, init) => (init?.method === 'POST' ? json({}) : refused ? json({ error, message: '' }, status) : json(doc())))
    const more = await screen.findByRole('button', { name: 'Actions for Dishes' })
    refused = true
    await user.click(more)
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Done' }))
    if (says) {
      expect(await screen.findAllByText(says)).not.toHaveLength(0)
      expect(screen.queryByRole('button', { name: 'Actions for Dishes' })).toBeNull()
    } else {
      await new Promise((r) => setTimeout(r, 50))
      expect(screen.getByRole('button', { name: 'Actions for Dishes' })).toBeInTheDocument()
    }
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

describe('the document’s own actions and the forms they open', () => {
  const withActions = (actions: TabDocument['actions']) =>
    doc({
      actions,
      sections: [
        {
          id: 'today',
          rows: [{ id: 'dishes', title: 'Dishes', actions: [{ id: 'edit', title: 'Edit', form: 'new_chore' }] }],
        },
      ],
    })

  const simpleForm = {
    id: 'new_chore',
    title: { en: 'New chore' },
    fields: [{ key: 'title', label: { en: 'Title' }, type: 'text', required: true, value: 'Dishes' }],
  }

  it('draws the document’s buttons after the title', async () => {
    page(() => json(withActions([{ id: 'clear', title: 'Clear done' }, { id: 'add', title: 'Add', form: 'new_chore' }])))
    expect(await screen.findByRole('button', { name: 'Clear done' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Add' })).toBeInTheDocument()
  })

  it('draws no button for a document without actions, nor for null', async () => {
    page(() => json(withActions(null)))
    expect(await screen.findByRole('heading', { level: 1, name: 'Chores this week' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Clear done' })).toBeNull()
  })

  it('posts a document action with an empty section and row', async () => {
    const user = userEvent.setup()
    const fetch = page((_url, init) => (init?.method === 'POST' ? json({ toast: 'Cleared' }) : json(withActions([{ id: 'clear', title: 'Clear done' }]))))
    await user.click(await screen.findByRole('button', { name: 'Clear done' }))
    expect((await screen.findAllByText('Cleared')).length).toBeGreaterThan(0)
    const post = fetch.mock.calls.find(([, i]) => i?.method === 'POST')
    expect(String(post?.[0])).toBe('/api/account/modules/chores/tab/action?lang=en')
    expect(JSON.parse(String(post?.[1]?.body))).toEqual({ section: '', row: '', action: 'clear' })
  })

  it('a document action with a question asks it first, and posts the same way', async () => {
    const user = userEvent.setup()
    const fetch = page((_url, init) => (init?.method === 'POST' ? json({}) : json(withActions([{ id: 'clear', title: 'Clear done', style: 'destructive', confirm: 'Clear everything done?' }]))))
    await user.click(await screen.findByRole('button', { name: 'Clear done' }))
    const ask = await screen.findByRole('alertdialog')
    expect(within(ask).getByText('Clear everything done?')).toBeInTheDocument()
    expect(calls(fetch).filter((c) => c.startsWith('POST'))).toEqual([])
    await user.click(within(ask).getByRole('button', { name: 'Clear done' }))
    await waitFor(() => expect(calls(fetch).filter((c) => c.startsWith('POST'))).toHaveLength(1))
    const post = fetch.mock.calls.find(([, i]) => i?.method === 'POST')
    expect(JSON.parse(String(post?.[1]?.body))).toEqual({ section: '', row: '', action: 'clear' })
  })

  it('a form action opens the form instead of posting an action', async () => {
    const user = userEvent.setup()
    const fetch = page((url, init) => {
      if (url.includes('/forms/new_chore')) return init?.method === 'POST' ? json({ toast: 'Added' }) : json({ ...simpleForm, fields: [{ ...simpleForm.fields[0], value: undefined }] })
      return json(withActions([{ id: 'add', title: 'Add', form: 'new_chore' }]))
    })
    await user.click(await screen.findByRole('button', { name: 'Add' }))
    expect(await screen.findByRole('heading', { name: 'New chore' })).toBeInTheDocument()
    expect(calls(fetch)).toContain('GET /api/account/modules/chores/forms/new_chore?lang=en&action=add')
    expect(calls(fetch).some((c) => c.includes('/tab/action'))).toBe(false)
    // Posted as the form's own route, with the opener's ids (empty ones included), and the tab is read again.
    await user.type(screen.getByLabelText('Title'), 'Water the plants')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(calls(fetch)).toContain('POST /api/account/modules/chores/forms/new_chore?lang=en'))
    const post = fetch.mock.calls.find(([, i]) => i?.method === 'POST')
    expect(JSON.parse(String(post?.[1]?.body))).toEqual({ values: { title: 'Water the plants' }, section: '', row: '', action: 'add' })
    expect((await screen.findAllByText('Added')).length).toBeGreaterThan(0)
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  })

  it('a row’s form action opens the form with the row’s ids and the module’s prefill, and the answer’s document replaces the old one', async () => {
    const user = userEvent.setup()
    const fetch = page((url, init) => {
      if (url.includes('/forms/new_chore')) {
        return init?.method === 'POST' ? json({ document: doc({ title: 'After edit', sections: [{ id: 'today', rows: [{ id: 'dishes', title: 'Dishes, twice' }] }] }), toast: 'Saved' }) : json(simpleForm)
      }
      return json(withActions([]))
    })
    await user.click(await screen.findByRole('button', { name: 'Actions for Dishes' }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Edit' }))
    expect(await screen.findByLabelText('Title')).toHaveValue('Dishes')
    expect(calls(fetch)).toContain('GET /api/account/modules/chores/forms/new_chore?lang=en&section=today&row=dishes&action=edit')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByRole('heading', { level: 1, name: 'After edit' })).toBeInTheDocument()
    expect(screen.getByText('Dishes, twice')).toBeInTheDocument()
    const post = fetch.mock.calls.find(([, i]) => i?.method === 'POST')
    expect(JSON.parse(String(post?.[1]?.body))).toEqual({ values: { title: 'Dishes' }, section: 'today', row: 'dishes', action: 'edit' })
    expect(calls(fetch).filter((c) => c.startsWith('GET') && c.includes('/tab?'))).toHaveLength(1) // the answer's document, no second read
  })

  it('a form the page cannot draw says "Update needed" and posts nothing', async () => {
    const user = userEvent.setup()
    const fetch = page((url) => (url.includes('/forms/') ? json({ ...simpleForm, fields: [{ key: 'c', label: { en: 'Colour' }, type: 'color', required: true }] }) : json(withActions([{ id: 'add', title: 'Add', form: 'new_chore' }]))))
    await user.click(await screen.findByRole('button', { name: 'Add' }))
    expect(await screen.findByText('Update needed: reload the page')).toBeInTheDocument()
    expect(screen.queryByLabelText('Colour')).toBeNull()
    expect(calls(fetch).filter((c) => c.startsWith('POST'))).toEqual([])
  })

  it('a module switched off meanwhile: the form closes and the tab is read again', async () => {
    const user = userEvent.setup()
    let tabs = 0
    const fetch = page((url, init) => {
      if (url.includes('/forms/')) return init?.method === 'POST' ? json({ error: 'not_found', message: 'gone' }, 404) : json(simpleForm)
      tabs++
      return json(withActions([{ id: 'add', title: 'Add', form: 'new_chore' }]))
    })
    await user.click(await screen.findByRole('button', { name: 'Add' }))
    await user.type(await screen.findByLabelText('Title'), 'x')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(tabs).toBe(2))
    await waitFor(() => expect(screen.queryByLabelText('Title')).toBeNull())
    expect(calls(fetch).filter((c) => c.startsWith('POST'))).toHaveLength(1)
  })
})

describe('rows with pages and the icon actions of the header', () => {
  const paged = (): TabDocument =>
    doc({
      actions: [
        { id: 'add', title: 'Add', icon: 'plus', form: 'new_task' },
        { id: 'clear', title: 'Clear done' },
      ],
      sections: [{ id: 'today', title: 'Today', rows: [{ id: 'r1', title: 'Paged row', page: true, people: [{ id: 'alice', name: 'Alice' }] }, { id: 'r2', title: 'Plain row' }] }],
    })
  const answer = (pages: boolean) => (url: string) => (url === '/.well-known/family-hub' ? json({ tab_pages: pages }) : json(paged()))

  it('draws a document action with an icon as a round button in the header, named by its title, and the others as before', async () => {
    page(answer(true))
    const add = await screen.findByRole('button', { name: 'Add' })
    expect(add.className).toContain('rounded-full')
    expect(add.querySelector('svg')).not.toBeNull()
    expect(add.textContent).toBe('')
    expect(screen.getByRole('button', { name: 'Clear done' }).textContent).toBe('Clear done')
  })

  it('links a row with a page to it, under the module’s own screen', async () => {
    page(answer(true))
    expect(await screen.findByRole('link', { name: /Paged row/ })).toHaveAttribute('href', '/tab/chores/today/r1')
    expect(screen.queryByRole('link', { name: /Plain row/ })).toBeNull()
  })

  it('links to /module/ under a module that is not in the tab bar', async () => {
    page(answer(true), { at: '/module/chores', pinned: false })
    expect(await screen.findByRole('link', { name: /Paged row/ })).toHaveAttribute('href', '/module/chores/today/r1')
  })

  it('draws no link when the hub’s discovery does not say it serves pages', async () => {
    page(answer(false))
    await screen.findByText('Paged row')
    expect(screen.queryByRole('link', { name: /Paged row/ })).toBeNull()
  })

  it('a discovery that failed is asked for again, and the rows then open their pages', async () => {
    let n = 0
    const good = answer(true)
    page((url) => (url === '/.well-known/family-hub' && ++n === 1 ? json({}, 502) : good(url)))
    await screen.findByText('Paged row')
    expect(screen.queryByRole('link', { name: /Paged row/ })).toBeNull()
    expect(await screen.findByRole('link', { name: /Paged row/ }, { timeout: 3_000 })).toBeInTheDocument()
    expect(n).toBe(2)
  })

  it('asks discovery only for a list that has a row with a page', async () => {
    const fetch = page(() => json(doc()))
    await screen.findByText('Dishes')
    expect(fetch.mock.calls.map(([u]) => String(u))).not.toContain('/.well-known/family-hub')
  })
})


describe('a section’s own page', () => {
  const logins = (): TabDocument => ({
    version: 1,
    title: 'Vault',
    sections: [
      { id: 'logins', title: 'Logins', footer: 'Newest first.', preview: 2, rows: ['alpha', 'beta', 'gamma', 'delta'].map((t) => ({ id: t, title: `${t}.example.com`, subtitle: t === 'gamma' ? 'checkout.example.org' : undefined, actions: [{ id: 'del', title: 'Delete', style: 'destructive' as const, icon: 'trash' }, { id: 'open', title: 'Open', icon: 'eye' }] })) },
    ],
  })

  function sectionPage(at = '/tab/chores/section/logins') {
    const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async () => json(logins()))
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
    qc.setQueryData<Me>(qk.me, { person: { id: 'per_1', name: 'Alice', role: 'owner', superadmin: false }, account: { id: 'acc_1', name: 'Example family' } })
    qc.setQueryData<FHAccount>(qk.account, {
      id: 'acc_1',
      name: 'Example family',
      members: [],
      invites: [],
      modules: [{ id: 'chores', name: 'Chores', description: '', enabled: true, configured: true, healthy: true, mcp_url: 'https://hub.example.com/mcp/chores', tab: { title: { en: 'Chores' }, icon: 'checklist' } }],
    } as FHAccount)
    render(
      <QueryClientProvider client={qc}>
        <MemoryRouter initialEntries={[at]}>
          <Routes>
            <Route path="tab/:id" element={<Gated path="tab/:id" page={ModuleTabPage} />} />
            <Route path="tab/:id/section/:section" element={<Gated path="tab/:id/section/:section" page={ModuleSectionTabPage} />} />
          </Routes>
          <Where />
        </MemoryRouter>
      </QueryClientProvider>,
    )
    return fetch
  }

  it('shows «Show all (N)» on the tab and opens the section page from it', async () => {
    const user = userEvent.setup()
    sectionPage('/tab/chores')
    await user.click(await screen.findByRole('link', { name: 'Show all (4)' }))
    expect(screen.getByLabelText('path')).toHaveTextContent('/tab/chores/section/logins')
    expect(await screen.findByText('delta.example.com')).toBeInTheDocument()
  })

  it('draws every row of the section, a search field and the footer, and searches on the device', async () => {
    const user = userEvent.setup()
    const fetch = sectionPage()
    expect(await screen.findByText('alpha.example.com')).toBeInTheDocument()
    expect(screen.getAllByText(/\.example\.com$/)).toHaveLength(4)
    expect(screen.getByText('Newest first.')).toBeInTheDocument()
    const search = screen.getByRole('searchbox', { name: 'Search' })
    await user.type(search, 'GAMMA')
    expect(screen.getAllByText(/\.example\.com$/)).toHaveLength(1)
    // The subtitle is searched too.
    await user.clear(search)
    await user.type(search, 'checkout')
    expect(screen.getByText('gamma.example.com')).toBeInTheDocument()
    await user.clear(search)
    await user.type(search, 'nothing like it')
    expect(screen.getByText('Nothing found')).toBeInTheDocument()
    // It never asks the hub again: the same document, filtered here.
    expect(fetch.mock.calls).toHaveLength(1)
  })

  it('keeps the row menu: icons from the actions, the destructive one last', async () => {
    const user = userEvent.setup()
    sectionPage()
    await user.click(await screen.findByRole('button', { name: 'Actions for alpha.example.com' }))
    const sheet = await screen.findByRole('dialog')
    const buttons = within(sheet).getAllByRole('button').filter((b) => ['Open', 'Delete'].includes(b.textContent ?? ''))
    expect(buttons.map((b) => b.textContent)).toEqual(['Open', 'Delete'])
    expect(buttons[0].querySelector('svg')).not.toBeNull()
    expect(buttons[1].querySelector('.text-danger-text')).not.toBeNull()
  })

  it('goes back to the tab when the section is gone', async () => {
    sectionPage('/tab/chores/section/gone')
    expect(await screen.findByRole('heading', { level: 1, name: 'Vault' })).toBeInTheDocument()
    expect(screen.getByLabelText('path')).toHaveTextContent('/tab/chores')
  })
})

describe('live sessions: the screen viewer', () => {
  const SESSION = 'l-0123456789abcdef'
  const withLive = (): TabDocument =>
    doc({
      actions: [{ id: 'screen', title: 'Open the screen', live: SESSION }],
      sections: [{ id: 'today', title: 'Today', rows: [{ id: 'run', title: 'Running', actions: [{ id: 'open', title: 'Open the screen' }, { id: 'stop', title: 'Stop' }] }] }],
    })
  const answer =
    (discovery: object, result: object = {}) =>
    (url: string, init?: RequestInit) =>
      url === '/.well-known/family-hub' ? json(discovery) : init?.method === 'POST' ? json(result) : json(withLive())

  it('opens the viewer of a `live` action in the same tab, posting nothing, on a hub that serves it', async () => {
    const user = userEvent.setup()
    const fetch = page(answer({ live: true }))
    await user.click(await screen.findByRole('button', { name: 'Open the screen' }))
    await waitFor(() => expect(screen.getByLabelText('path')).toHaveTextContent(`/live/chores/${SESSION}`))
    expect(calls(fetch).filter((c) => c.startsWith('POST'))).toEqual([])
  })

  it('stays on the module’s tab on a hub whose discovery does not say `live`', async () => {
    const user = userEvent.setup()
    const fetch = page(answer({ tab_pages: true }))
    await user.click(await screen.findByRole('button', { name: 'Open the screen' }))
    await waitFor(() => expect(calls(fetch)).toContain('GET /.well-known/family-hub'))
    expect(screen.getByLabelText('path')).toHaveTextContent('/tab/chores')
    expect(calls(fetch).filter((c) => c.startsWith('POST'))).toEqual([])
  })

  it('opens the session an action’s answer names, instead of its toast', async () => {
    const user = userEvent.setup()
    page(answer({ live: true }, { live: SESSION, toast: 'Update the app' }))
    await user.click(await screen.findByRole('button', { name: 'Actions for Running' }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Open the screen' }))
    await waitFor(() => expect(screen.getByLabelText('path')).toHaveTextContent(`/live/chores/${SESSION}`))
    expect(screen.queryByText('Update the app')).toBeNull()
  })

  it('shows the toast of an answer whose session is of the wrong form, and opens nothing', async () => {
    const user = userEvent.setup()
    page(answer({ live: true }, { live: '../../admin', toast: 'Update the app' }))
    await user.click(await screen.findByRole('button', { name: 'Actions for Running' }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Open the screen' }))
    expect(await screen.findAllByText('Update the app')).not.toHaveLength(0)
    expect(screen.getByLabelText('path')).toHaveTextContent('/tab/chores')
  })
})
