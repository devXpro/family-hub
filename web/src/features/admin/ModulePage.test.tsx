import { configure, i18n, StepUpProvider } from '@devxpro/mcp-gatekeeper-ui'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { HouseHeart } from 'lucide-react'
import { MemoryRouter, Route, Routes } from 'react-router'
import { beforeAll, describe, expect, it, vi } from 'vitest'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import { fetchRelease, qk, useAdminModules } from '@/lib/queries'
import type { AdminModule, ModuleRelease } from '@/lib/types'
import { ModulePage, UpdateRows } from './ModulePage'

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })
beforeAll(async () => {
  await i18n.changeLanguage('en')
})

const c1 = '0655544' + 'a'.repeat(33)
const c2 = '5a664dc' + 'b'.repeat(33)
const page = 'https://github.com/example/tasks/releases/tag/v1.1.0'

const tasks: AdminModule = {
  id: 'tasks',
  name: 'Tasks',
  version: '1.0.0',
  repo: 'github.com/example/tasks',
  path: '',
  commit: c1,
  state: 'running',
  deployed_at: '2026-11-28T10:00:00.000Z',
  visibility: { all: true, accounts: [] },
  enabled_in: 1,
}

const release = (r: Partial<ModuleRelease>): ModuleRelease => ({ module: 'tasks', state: 'unknown', update: false, installed: { commit: c1, version: '1.0.0' }, ...r })

function json(body: unknown) {
  return new Response(JSON.stringify(body), { status: 200, headers: { 'content-type': 'application/json' } })
}

/** rows renders the update rows with the release check already answered (or still asked, without one). */
function rows(r?: ModuleRelease) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  if (r) qc.setQueryData(qk.release(tasks.id), r)
  render(
    <QueryClientProvider client={qc}>
      <MemoryRouter>
        <UpdateRows module={tasks} />
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

describe('UpdateRows', () => {
  it('an update: "Update: v1.0.0 → v1.1.0" leads to the update, "What\'s new" to the release', () => {
    rows(
      release({
        state: 'update',
        update: true,
        installed: { commit: c1, tag: 'v1.0.0', version: '1.0.0' },
        latest: { commit: c2, tag: 'v1.1.0', version: '1.1.0', url: page },
      }),
    )
    expect(screen.getByRole('link', { name: 'Update: v1.0.0 → v1.1.0' })).toHaveAttribute('href', '/admin/deploy?module=tasks')
    const news = screen.getByRole('link', { name: "What's new" })
    expect(news).toHaveAttribute('href', page)
    expect(news).toHaveAttribute('target', '_blank')
    expect(screen.queryByRole('button', { name: 'Check again' })).toBeNull()
  })

  it('the latest version runs: no link, "Check again" reads the repo again', async () => {
    const user = userEvent.setup()
    const fetch = vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      json(release({ state: 'update', update: true, installed: { commit: c2, tag: 'v1.1.0' }, latest: { commit: c1, tag: 'v1.2.0', version: '1.2.0' } })),
    )
    rows(release({ state: 'latest', installed: { commit: c2, tag: 'v1.1.0', version: '1.1.0' }, latest: { commit: c2, tag: 'v1.1.0', url: page } }))
    expect(screen.getByText('The latest version, v1.1.0, is installed')).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: /^Update/ })).toBeNull()

    await user.click(screen.getByRole('button', { name: 'Check again' }))
    expect(fetch).toHaveBeenCalledOnce()
    expect(String(fetch.mock.calls[0][0])).toBe('/api/admin/modules/tasks/release?refresh=1')
    expect(await screen.findByRole('link', { name: 'Update: v1.1.0 → v1.2.0' })).toBeInTheDocument()
  })

  it('without release tags it names commits', () => {
    rows(release({ state: 'no_releases', update: true, latest: { commit: c2, branch: 'main' } }))
    expect(screen.getByRole('link', { name: 'Update: 0655544 → 5a664dc' })).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: "What's new" })).toBeNull()
  })

  it('without release tags and nothing new: the commit that runs', () => {
    rows(release({ state: 'no_releases', installed: { commit: c1 }, latest: { commit: c1, branch: 'main' } }))
    expect(screen.getByText('The latest version is installed (commit 0655544)')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Check again' })).toBeInTheDocument()
  })

  it('unknown: the plain "Update" of before', () => {
    rows(release({ state: 'unknown', message: 'git clone: timed out' }))
    expect(screen.getByRole('link', { name: 'Update' })).toHaveAttribute('href', '/admin/deploy?module=tasks')
  })

  it('while the deployer is asked the row says so, and has its place and its link', () => {
    vi.spyOn(globalThis, 'fetch').mockReturnValue(new Promise<Response>(() => undefined))
    rows()
    const row = screen.getByRole('link', { name: 'Checking for updates…' })
    expect(row).toHaveAttribute('href', '/admin/deploy?module=tasks')
    // No chevron yet, but its place: the row may turn out to lead nowhere.
    expect(row.querySelector('.lucide-chevron-right')).toBeNull()
    expect(row.querySelector('.w-4')).not.toBeNull()
  })
})

it('the release check has a minute: GitHub may take most of it', () => {
  vi.spyOn(globalThis, 'fetch').mockReturnValue(new Promise<Response>(() => undefined))
  const limit = vi.spyOn(AbortSignal, 'timeout')
  void fetchRelease('tasks')
  expect(limit.mock.calls).toEqual([[60_000]])
})

describe('ModulePage', () => {
  it('a module that was removed: its page stays until the new list is read, and «Admin» opens with that', async () => {
    const user = userEvent.setup()
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
    qc.setQueryData(qk.adminModules, [tasks])
    let list!: (r: Response) => void
    vi.spyOn(globalThis, 'fetch').mockImplementation((input, init) => {
      if (init?.method === 'DELETE' || String(input).includes('/jobs/')) return Promise.resolve(json({ id: 'job_1', module: 'tasks', kind: 'remove', state: 'succeeded', steps: [], log_tail: '', started_at: '2026-12-25T06:00:00Z' }))
      if (String(input) === '/api/admin/modules') return new Promise((r) => (list = r))
      return Promise.resolve(json([]))
    })
    const lists: number[] = []
    const Admin = () => {
      lists.push(useAdminModules().data?.length ?? -1)
      return <p>Admin page</p>
    }
    render(
      <QueryClientProvider client={qc}>
        <StepUpProvider>
          <MemoryRouter initialEntries={['/admin/modules/tasks']}>
            <Routes>
              <Route path="/admin/modules/:id" element={<ModulePage />} />
              <Route path="/admin" element={<Admin />} />
            </Routes>
          </MemoryRouter>
        </StepUpProvider>
      </QueryClientProvider>,
    )
    await user.click(screen.getByRole('button', { name: /^Remove/ }))
    const sheet = within(await screen.findByRole('dialog'))
    await user.click(sheet.getByText('Erase the data'))
    await user.click(sheet.getByRole('button', { name: 'Remove and erase the data' }))
    await waitFor(() => expect(list).toBeDefined())
    expect(screen.getByRole('heading', { level: 1, name: 'Tasks' })).toBeInTheDocument()
    list(json([]))
    expect(await screen.findByText('Admin page')).toBeInTheDocument()
    expect(new Set(lists)).toEqual(new Set([0]))
  })

  /** show renders the module's page with the module list already answered. */
  const show = (m: AdminModule) => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
    qc.setQueryData(qk.adminModules, [m])
    return render(
      <QueryClientProvider client={qc}>
        <StepUpProvider>
          <MemoryRouter initialEntries={[`/admin/modules/${m.id}`]}>
            <Routes>
              <Route path="/admin/modules/:id" element={<ModulePage />} />
            </Routes>
          </MemoryRouter>
        </StepUpProvider>
      </QueryClientProvider>,
    )
  }

  it("names the module as its tab does, in the person's language, and by the manifest's name without a tab", async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(() => Promise.resolve(json([])))
    await i18n.changeLanguage('ru')
    try {
      const titled = { ...tasks, title: { en: 'Tasks', ru: 'Задачи' } }
      const { unmount } = show(titled)
      expect(screen.getByRole('heading', { level: 1, name: 'Задачи' })).toBeInTheDocument()
      unmount()
      show(tasks)
      expect(screen.getByRole('heading', { level: 1, name: 'Tasks' })).toBeInTheDocument()
    } finally {
      await i18n.changeLanguage('en')
      vi.restoreAllMocks()
    }
  })

  it('asks for the sessions of a module whose manifest declares workers, and of no other (L1: 404s)', async () => {
    const asked: string[] = []
    vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
      const url = String(input)
      asked.push(url)
      if (url.endsWith('/workers')) return Promise.resolve(json({ limit: 2, max: 4, workers: [], kinds: [] }))
      return Promise.resolve(json([]))
    })
    try {
      const { unmount } = show(tasks)
      expect(await screen.findByRole('heading', { level: 1, name: 'Tasks' })).toBeInTheDocument()
      await new Promise((r) => setTimeout(r, 20))
      expect(asked.filter((u) => u.includes('/workers'))).toEqual([])
      expect(screen.queryByRole('region', { name: 'Sessions' })).toBeNull()
      unmount()
      show({ ...tasks, id: 'browser', name: 'Browser', workers: true })
      expect(await screen.findByRole('region', { name: 'Sessions' })).toHaveTextContent('No sessions now')
      expect(asked.filter((u) => u.includes('/workers'))).toEqual(['/api/admin/modules/browser/workers'])
    } finally {
      vi.restoreAllMocks()
    }
  })
})
