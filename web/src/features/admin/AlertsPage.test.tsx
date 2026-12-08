import { configure, i18n, StepUpProvider } from '@devxpro/mcp-gatekeeper-ui'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { HouseHeart } from 'lucide-react'
import { MemoryRouter } from 'react-router'
import { beforeAll, describe, expect, it, vi } from 'vitest'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import { qk } from '@/lib/queries'
import type { AdminModule, TelegramSettings } from '@/lib/types'
import { WatchedSection } from './AlertsPage'

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })
beforeAll(async () => {
  await i18n.changeLanguage('ru')
})

const mod = (id: string, name: string): AdminModule => ({
  id,
  name,
  version: '1.0.0',
  repo: `github.com/example/${id}`,
  path: '',
  commit: 'a'.repeat(40),
  state: 'running',
  deployed_at: '2026-11-28T10:00:00.000Z',
  visibility: { all: true, accounts: [] },
  enabled_in: 1,
})

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })
}

/** section renders the watched modules with the hub's answers already in the cache. */
function section(watched: string[]) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  qc.setQueryData<TelegramSettings>(qk.telegram, { chat_id: '', token_set: false, watched })
  qc.setQueryData<AdminModule[]>(qk.adminModules, [mod('diary', 'Diary'), mod('notes', 'Notes')])
  qc.setQueryData(qk.icons, {}) // no module icons: the tiles ask nothing
  render(
    <QueryClientProvider client={qc}>
      <MemoryRouter>
        <StepUpProvider>
          <WatchedSection />
        </StepUpProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  )
  return qc
}

describe('WatchedSection', () => {
  it('has a switch for every installed module, and for a watched one that is not installed', () => {
    section(['diary', 'gone'])
    expect(screen.getByRole('switch', { name: 'Diary' })).toBeChecked()
    expect(screen.getByRole('switch', { name: 'Notes' })).not.toBeChecked()
    expect(screen.getByRole('switch', { name: 'gone' })).toBeChecked()
    expect(screen.getByText('Не установлен')).toBeInTheDocument()
  })

  it('a switch sends the whole new list and shows what the hub saved', async () => {
    const user = userEvent.setup()
    const fetch = vi.spyOn(globalThis, 'fetch').mockResolvedValue(json({ chat_id: '', token_set: false, watched: ['diary', 'notes'] }))
    const qc = section(['diary'])
    await user.click(screen.getByRole('switch', { name: 'Notes' }))
    expect(fetch).toHaveBeenCalledOnce()
    const [url, init] = fetch.mock.calls[0]
    expect(String(url)).toBe('/api/admin/alerts/telegram')
    expect(init?.method).toBe('PUT')
    expect(JSON.parse(String(init?.body))).toEqual({ watched: ['diary', 'notes'] })
    expect(screen.getByRole('switch', { name: 'Notes' })).toBeChecked()
    expect(qc.getQueryData<TelegramSettings>(qk.telegram)?.watched).toEqual(['diary', 'notes'])
  })

  it('a cancelled confirmation puts the switch back', async () => {
    const user = userEvent.setup()
    const fetch = vi.spyOn(globalThis, 'fetch').mockResolvedValue(json({ error: 'step_up_required', message: 'confirm it is you' }, 403))
    section(['diary'])
    await user.click(screen.getByRole('switch', { name: 'Diary' }))
    const dialog = await screen.findByRole('dialog', { name: 'Подтвердите, что это вы' })
    expect(dialog).toHaveTextContent('Чтобы выключить оповещения о «Diary», нужен Face ID или Touch ID.')
    await user.click(screen.getByRole('button', { name: 'Отмена' }))
    expect(fetch).toHaveBeenCalledOnce()
    expect(await screen.findByRole('switch', { name: 'Diary' })).toBeChecked()
  })
})
