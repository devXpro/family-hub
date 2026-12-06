import { configure, i18n, StepUpProvider, type CardSlotProps, type Me } from '@devxpro/mcp-gatekeeper-ui'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { HouseHeart } from 'lucide-react'
import type { ComponentType } from 'react'
import { MemoryRouter } from 'react-router'
import { beforeAll, describe, expect, it, vi } from 'vitest'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import { qk } from '@/lib/queries'
import type { AccountModule, SetupState } from '@/lib/types'
import { ServiceSetup, ServiceStatus } from './slots'

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })
beforeAll(async () => {
  await i18n.changeLanguage('ru')
})

// The service card's parts for a personal setup: everyone's own «Мой …» row, and a pill that reads the viewer's own
// setup, since the family's flag means nothing then. A family setup stays the owner's, as before.

const notes: AccountModule = {
  id: 'notes',
  name: 'Notes',
  description: 'Everyone has their own notebook.',
  enabled: true,
  configured: false,
  healthy: true,
  mcp_url: 'https://hub.example.test/m/notes/mcp',
  setup_scope: 'person',
  setup_steps: [{ id: 'login' }, { id: 'code' }],
}

const diary: AccountModule = {
  id: 'diary',
  name: 'Diary',
  description: 'The school diary.',
  enabled: true,
  configured: false,
  healthy: true,
  mcp_url: 'https://hub.example.test/m/diary/mcp',
}

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })
}

/** own answers the viewer's own setup of notes (configured, or an error status); every request is kept. */
function own(configured: boolean | number) {
  return vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
    const url = String(input)
    if (url === '/api/account/modules/notes/setup') {
      if (typeof configured === 'number') return json({ error: 'module_unavailable', message: 'the module did not answer' }, configured)
      return json({ fields: [], configured, step: 'login' } satisfies SetupState)
    }
    return json({ error: 'not_found', message: 'not found' }, 404)
  })
}

function slot(Slot: ComponentType<CardSlotProps>, m: AccountModule, owner: boolean) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  qc.setQueryData<Me>(qk.me, {
    person: { id: 'per_1', name: 'Member', role: owner ? 'owner' : 'member', superadmin: false },
    account: { id: 'acc_1', name: 'Example family' },
  })
  return render(
    <QueryClientProvider client={qc}>
      <MemoryRouter>
        <StepUpProvider>
          <Slot resource={m} owner={owner} />
        </StepUpProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  ).container
}

describe('ServiceSetup', () => {
  it.each([
    [true, 'Готово'],
    [false, 'Нужно настроить'],
  ])('a member has their own row of a personal service, with their own state (configured: %s)', async (configured, words) => {
    const fetch = own(configured)
    slot(ServiceSetup, { ...notes, configured: !configured }, false)
    const row = await screen.findByRole('button', { name: /^Мой Notes/ })
    expect(row).not.toHaveTextContent(words) // nothing is said before their own setup answers
    await waitFor(() => expect(row).toHaveTextContent(words))
    expect(fetch.mock.calls.map(([u]) => String(u))).toEqual(['/api/account/modules/notes/setup'])
  })

  it('the row of a personal service opens the person’s own setup', async () => {
    const user = userEvent.setup()
    own(false)
    slot(ServiceSetup, notes, false)
    await user.click(await screen.findByRole('button', { name: /^Мой Notes/ }))
    expect(await screen.findByRole('dialog', { name: 'Настройка: Notes' })).toBeInTheDocument()
  })

  it('a member has no row of a family setup, and nothing is asked', () => {
    const fetch = own(true)
    expect(slot(ServiceSetup, diary, false)).toBeEmptyDOMElement()
    expect(fetch).not.toHaveBeenCalled()
  })

  it('the owner’s row of a family setup is the one of before', () => {
    const fetch = own(true)
    slot(ServiceSetup, diary, true)
    expect(screen.getByRole('button', { name: /^Настройка/ })).toHaveTextContent('Нужно настроить')
    expect(fetch).not.toHaveBeenCalled()
  })
})

describe('ServiceStatus', () => {
  it.each([
    [true, 'Работает'],
    [false, 'Нужна настройка'],
    [502, 'Не отвечает'],
  ])('of a personal service is the viewer’s own (their setup: %s)', async (configured, words) => {
    own(configured)
    slot(ServiceStatus, { ...notes, configured: configured !== true }, false)
    expect(await screen.findByText(words)).toBeInTheDocument()
  })

  it('of a family service is the family’s, as before, and a switched-off personal one asks nothing', () => {
    const fetch = own(true)
    slot(ServiceStatus, { ...diary, configured: true }, false)
    expect(screen.getByText('Работает')).toBeInTheDocument()
    slot(ServiceStatus, { ...notes, enabled: false }, false)
    expect(screen.getByText('Выключен')).toBeInTheDocument()
    expect(fetch).not.toHaveBeenCalled()
  })
})
