import { configure, i18n } from '@devxpro/mcp-gatekeeper-ui'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { HouseHeart } from 'lucide-react'
import { MemoryRouter } from 'react-router'
import { beforeAll, describe, expect, it, vi } from 'vitest'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import { qk } from '@/lib/queries'
import type { AdminModule, ModuleRelease } from '@/lib/types'
import { UpdateRows } from './ModulePage'

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })
beforeAll(async () => {
  await i18n.changeLanguage('ru') // the wording the owner asked for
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
  it('an update: «Обновить: v1.0.0 → v1.1.0» leads to the update, «Что нового» to the release', () => {
    rows(
      release({
        state: 'update',
        update: true,
        installed: { commit: c1, tag: 'v1.0.0', version: '1.0.0' },
        latest: { commit: c2, tag: 'v1.1.0', version: '1.1.0', url: page },
      }),
    )
    expect(screen.getByRole('link', { name: 'Обновить: v1.0.0 → v1.1.0' })).toHaveAttribute('href', '/admin/deploy?module=tasks')
    const news = screen.getByRole('link', { name: 'Что нового' })
    expect(news).toHaveAttribute('href', page)
    expect(news).toHaveAttribute('target', '_blank')
    expect(screen.queryByRole('button', { name: 'Проверить снова' })).toBeNull()
  })

  it('the latest version runs: no link, «Проверить снова» reads the repo again', async () => {
    const user = userEvent.setup()
    const fetch = vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      json(release({ state: 'update', update: true, installed: { commit: c2, tag: 'v1.1.0' }, latest: { commit: c1, tag: 'v1.2.0', version: '1.2.0' } })),
    )
    rows(release({ state: 'latest', installed: { commit: c2, tag: 'v1.1.0', version: '1.1.0' }, latest: { commit: c2, tag: 'v1.1.0', url: page } }))
    expect(screen.getByText('Установлена последняя версия v1.1.0')).toBeInTheDocument()
    expect(screen.queryByRole('link')).toBeNull()

    await user.click(screen.getByRole('button', { name: 'Проверить снова' }))
    expect(fetch).toHaveBeenCalledOnce()
    expect(String(fetch.mock.calls[0][0])).toBe('/api/admin/modules/tasks/release?refresh=1')
    expect(await screen.findByRole('link', { name: 'Обновить: v1.1.0 → v1.2.0' })).toBeInTheDocument()
  })

  it('without release tags it names commits', () => {
    rows(release({ state: 'no_releases', update: true, latest: { commit: c2, branch: 'main' } }))
    expect(screen.getByRole('link', { name: 'Обновить: 0655544 → 5a664dc' })).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'Что нового' })).toBeNull()
  })

  it('without release tags and nothing new: the commit that runs', () => {
    rows(release({ state: 'no_releases', installed: { commit: c1 }, latest: { commit: c1, branch: 'main' } }))
    expect(screen.getByText('Установлена последняя версия (коммит 0655544)')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Проверить снова' })).toBeInTheDocument()
  })

  it('unknown: the plain «Обновить» of before', () => {
    rows(release({ state: 'unknown', message: 'git clone: timed out' }))
    expect(screen.getByRole('link', { name: 'Обновить' })).toHaveAttribute('href', '/admin/deploy?module=tasks')
  })

  it('while the deployer is asked: the plain «Обновить», still a link', () => {
    vi.spyOn(globalThis, 'fetch').mockReturnValue(new Promise<Response>(() => undefined))
    rows()
    expect(screen.getByRole('link', { name: 'Обновить' })).toHaveAttribute('href', '/admin/deploy?module=tasks')
  })
})
