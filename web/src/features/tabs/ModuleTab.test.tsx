import { configure, i18n, Toaster, type Me } from '@devxpro/mcp-gatekeeper-ui'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { HouseHeart } from 'lucide-react'
import { MemoryRouter, Route, Routes } from 'react-router'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import { qk } from '@/lib/queries'
import type { TabDocument } from '@/lib/tabs'
import type { FHAccount } from '@/lib/types'
import { ModuleTabPage } from './ModuleTab'

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })
beforeAll(async () => {
  await i18n.changeLanguage('ru')
})
afterEach(() => vi.restoreAllMocks())

const doc = (over: Partial<TabDocument> = {}): TabDocument => ({
  version: 1,
  title: 'Дела на неделю',
  sections: [
    {
      id: 'today',
      title: 'Сегодня',
      footer: 'Раз в минуту.',
      rows: [
        {
          id: 'dishes',
          title: 'Посуда',
          actions: [
            { id: 'done', title: 'Готово' },
            { id: 'delete', title: 'Удалить', style: 'destructive', confirm: 'Удалить «Посуда»?' },
            { id: 'hand', title: 'Передать' },
          ],
        },
        { id: 'recipe', title: 'Блины', url: 'https://example.com/recipes/pancakes' },
      ],
    },
  ],
  ...over,
})

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })
}

/** page renders /tab/chores with the account already in the cache; `answer` is the hub for every other request. */
function page(answer: (url: string, init?: RequestInit) => Response | Promise<Response>) {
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
        tab: { title: { en: 'Chores', ru: 'Дела' }, icon: 'checklist' },
      },
    ],
  } as FHAccount)
  render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={['/tab/chores']}>
        <Routes>
          <Route path="tab/:id" element={<ModuleTabPage />} />
        </Routes>
        <Toaster />
      </MemoryRouter>
    </QueryClientProvider>,
  )
  return fetch
}

const calls = (fetch: ReturnType<typeof page>) => fetch.mock.calls.map(([u, i]) => `${i?.method ?? 'GET'} ${String(u)}`)

describe('the tab page', () => {
  it('asks for the document in the language the person reads and draws it with its title', async () => {
    const fetch = page(() => json(doc()))
    expect(await screen.findByRole('heading', { level: 1, name: 'Дела на неделю' })).toBeInTheDocument()
    expect(calls(fetch)).toEqual(['GET /api/account/modules/chores/tab?lang=ru'])
    expect(screen.getByText('Сегодня')).toBeInTheDocument()
    expect(screen.getByText('Раз в минуту.')).toBeInTheDocument()
  })

  it('uses the tab label as its title when the document has none', async () => {
    page(() => json(doc({ title: undefined })))
    expect(await screen.findByRole('heading', { level: 1, name: 'Дела' })).toBeInTheDocument()
  })

  it('runs an action without a question at once, shows the new document and the toast', async () => {
    const user = userEvent.setup()
    const fetch = page((_url, init) =>
      init?.method === 'POST'
        ? json({ document: doc({ sections: [{ id: 'today', title: 'Сегодня', rows: [{ id: 'recipe', title: 'Блины' }] }] }), toast: 'Отмечено' })
        : json(doc()),
    )
    await user.click(await screen.findByRole('button', { name: 'Действия: Посуда' }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Готово' }))
    expect(await screen.findAllByText('Отмечено')).not.toHaveLength(0)
    await waitFor(() => expect(screen.queryByText('Посуда')).not.toBeInTheDocument())
    const post = fetch.mock.calls.find(([, i]) => i?.method === 'POST')
    expect(String(post?.[0])).toBe('/api/account/modules/chores/tab/action?lang=ru')
    expect(JSON.parse(String(post?.[1]?.body))).toEqual({ section: 'today', row: 'dishes', action: 'done' })
    expect(new Headers(post?.[1]?.headers).get('X-Family-Hub')).toBe('1')
  })

  it('asks the action’s question first, in a destructive sheet; cancel runs nothing', async () => {
    const user = userEvent.setup()
    const fetch = page(() => json(doc()))
    await user.click(await screen.findByRole('button', { name: 'Действия: Посуда' }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Удалить' }))
    const ask = await screen.findByRole('alertdialog')
    expect(within(ask).getByText('Удалить «Посуда»?')).toBeInTheDocument()
    await user.click(within(ask).getByRole('button', { name: 'Отмена' }))
    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
    expect(calls(fetch).filter((c) => c.startsWith('POST'))).toEqual([])
  })

  it('runs the confirmed action; without a document in the answer it reads the tab again', async () => {
    const user = userEvent.setup()
    let after = false
    const fetch = page((_url, init) => {
      if (init?.method === 'POST') {
        after = true
        return json({ toast: 'Удалено' })
      }
      return json(after ? doc({ sections: [{ id: 'today', rows: [{ id: 'recipe', title: 'Блины' }] }] }) : doc())
    })
    await user.click(await screen.findByRole('button', { name: 'Действия: Посуда' }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Удалить' }))
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Удалить' }))
    await waitFor(() => expect(screen.queryByText('Посуда')).not.toBeInTheDocument())
    expect(calls(fetch).filter((c) => c.startsWith('GET'))).toHaveLength(2)
    expect(screen.getAllByText('Удалено')).not.toHaveLength(0)
  })

  it('shows the module’s own sentence when it refuses an action', async () => {
    const user = userEvent.setup()
    page((_url, init) => (init?.method === 'POST' ? json({ error: 'action_refused', message: 'Передать можно только в понедельник.' }, 422) : json(doc())))
    await user.click(await screen.findByRole('button', { name: 'Действия: Посуда' }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Передать' }))
    expect((await screen.findAllByText('Передать можно только в понедельник.')).length).toBeGreaterThan(0)
    // The document stays as it was.
    expect(screen.getByRole('button', { name: 'Действия: Посуда' })).toBeInTheDocument()
  })

  it('says the hub’s words for any other error of an action', async () => {
    const user = userEvent.setup()
    page((_url, init) => (init?.method === 'POST' ? json({ error: 'upstream', message: 'the module chores did not answer' }, 502) : json(doc())))
    await user.click(await screen.findByRole('button', { name: 'Действия: Посуда' }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Готово' }))
    expect((await screen.findAllByText('Сервис не ответил. Попробуйте позже.')).length).toBeGreaterThan(0)
  })

  it('shows the host before a link opens, and opens it once, without the opener', async () => {
    const user = userEvent.setup()
    const open = vi.spyOn(window, 'open').mockReturnValue(null)
    page(() => json(doc()))
    await user.click(await screen.findByRole('button', { name: /Блины/ }))
    const ask = await screen.findByRole('alertdialog')
    expect(within(ask).getByText('example.com откроется в новой вкладке.')).toBeInTheDocument()
    expect(open).not.toHaveBeenCalled()
    await user.click(within(ask).getByRole('button', { name: 'Открыть' }))
    expect(open).toHaveBeenCalledExactlyOnceWith('https://example.com/recipes/pancakes', '_blank', 'noopener,noreferrer')
  })

  it('opens nothing when the person cancels', async () => {
    const user = userEvent.setup()
    const open = vi.spyOn(window, 'open').mockReturnValue(null)
    page(() => json(doc()))
    await user.click(await screen.findByRole('button', { name: /Блины/ }))
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Отмена' }))
    expect(open).not.toHaveBeenCalled()
  })
})

describe('the tab page, when it cannot show the document', () => {
  it('shows the hub’s words and a retry for an error, and loads again on retry', async () => {
    const user = userEvent.setup()
    let n = 0
    const fetch = page(() => (++n === 1 ? json({ error: 'upstream', message: 'x' }, 502) : json(doc())))
    await user.click(await screen.findByRole('button', { name: 'Повторить' }))
    expect(await screen.findByRole('button', { name: 'Действия: Посуда' })).toBeInTheDocument()
    expect(fetch).toHaveBeenCalledTimes(2)
  })

  it('says a switched-off service is off', async () => {
    page(() => json({ error: 'module_off', message: 'off' }, 403))
    expect(await screen.findByText('Сервис выключен')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'На главную' })).toBeInTheDocument()
  })

  it('shows the not-found page for a module that has no such tab', async () => {
    page(() => json({ error: 'not_found', message: 'no such module' }, 404))
    expect(await screen.findAllByText('Такой страницы нет')).not.toHaveLength(0)
  })

  it('shows the module’s empty state, or the hub’s own words without one', async () => {
    const fetch = page(() => json(doc({ sections: [{ id: 'a', rows: [] }], empty: { title: 'Дел нет', text: 'Отдыхайте.' } })))
    expect(await screen.findByText('Дел нет')).toBeInTheDocument()
    expect(screen.getByText('Отдыхайте.')).toBeInTheDocument()
    expect(fetch).toHaveBeenCalled()
  })
})
