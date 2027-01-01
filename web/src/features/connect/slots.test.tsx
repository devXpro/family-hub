import { configure, i18n, StepUpProvider, useAccount, type CardSlotProps, type Me } from '@devxpro/mcp-gatekeeper-ui'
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
import type { AccountModule, FHAccount, SetupState } from '@/lib/types'
import { ServiceBody, ServiceSetup, ServiceStatus } from './slots'

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })
beforeAll(async () => {
  await i18n.changeLanguage('en')
})

// The service card's parts for a personal setup: everyone's own "My …" row, and a pill that reads the viewer's own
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
    [true, 'Done'],
    [false, 'Needs setup'],
  ])('a member has their own row of a personal service, with their own state (configured: %s)', async (configured, words) => {
    const fetch = own(configured)
    slot(ServiceSetup, { ...notes, configured: !configured }, false)
    const row = await screen.findByRole('button', { name: /^My Notes/ })
    expect(row).not.toHaveTextContent(words) // nothing is said before their own setup answers
    await waitFor(() => expect(row).toHaveTextContent(words))
    expect(fetch.mock.calls.map(([u]) => String(u))).toEqual(['/api/account/modules/notes/setup'])
  })

  it('the row of a personal service opens the person’s own setup', async () => {
    const user = userEvent.setup()
    own(false)
    slot(ServiceSetup, notes, false)
    await user.click(await screen.findByRole('button', { name: /^My Notes/ }))
    expect(await screen.findByRole('dialog', { name: 'Setup: Notes' })).toBeInTheDocument()
  })

  it('a member has no row of a family setup, and nothing is asked', () => {
    const fetch = own(true)
    expect(slot(ServiceSetup, diary, false)).toBeEmptyDOMElement()
    expect(fetch).not.toHaveBeenCalled()
  })

  it('the owner’s row of a family setup is the one of before', () => {
    const fetch = own(true)
    slot(ServiceSetup, diary, true)
    expect(screen.getByRole('button', { name: /^Setup/ })).toHaveTextContent('Needs setup')
    expect(fetch).not.toHaveBeenCalled()
  })
})

describe('ServiceStatus', () => {
  it.each([
    [true, 'Working'],
    [false, 'Needs setup'],
    [502, 'Not responding'],
  ])('of a personal service is the viewer’s own (their setup: %s)', async (configured, words) => {
    own(configured)
    slot(ServiceStatus, { ...notes, configured: configured !== true }, false)
    expect(await screen.findByText(words)).toBeInTheDocument()
  })

  it('of a family service is the family’s, as before, and a switched-off personal one asks nothing', () => {
    const fetch = own(true)
    slot(ServiceStatus, { ...diary, configured: true }, false)
    expect(screen.getByText('Working')).toBeInTheDocument()
    slot(ServiceStatus, { ...notes, enabled: false }, false)
    expect(screen.getByText('Off')).toBeInTheDocument()
    expect(fetch).not.toHaveBeenCalled()
  })
})

// A module whose manifest has no setup fields (GET /api/account `has_setup: false`): no Setup row, for nobody, and
// never "Needs setup", whatever its `configured`; a hub without `has_setup` keeps the row (the tests above).

describe('a service without setup fields', () => {
  it.each([
    ['the owner, a family service', diary, true],
    ['a member, a personal service', notes, false],
    ['the owner, a personal service', notes, true],
  ])('has no Setup row for %s, and nothing is asked', (_who, m, owner) => {
    const fetch = own(false)
    expect(slot(ServiceSetup, { ...m, has_setup: false }, owner)).toBeEmptyDOMElement()
    expect(fetch).not.toHaveBeenCalled()
  })

  it.each([
    ['a family service', diary],
    ['a personal service', notes],
  ])('of %s is never "Needs setup": working or not responding', (_why, m) => {
    const fetch = own(false)
    slot(ServiceStatus, { ...m, configured: false, has_setup: false }, true)
    expect(screen.getByText('Working')).toBeInTheDocument()
    slot(ServiceStatus, { ...m, configured: false, healthy: false, has_setup: false }, true)
    expect(screen.getByText('Not responding')).toBeInTheDocument()
    expect(screen.queryByText('Needs setup')).toBeNull()
    expect(fetch).not.toHaveBeenCalled()
  })

  it('with setup fields keeps its row as before', () => {
    own(true)
    slot(ServiceSetup, { ...diary, has_setup: true }, true)
    expect(screen.getByRole('button', { name: /^Setup/ })).toHaveTextContent('Needs setup')
  })
})

// "Open" and "Show in tab bar" of a service that declares a tab: for every viewer, the switch the viewer's own pin.

const chores: AccountModule = {
  ...diary,
  id: 'chores',
  name: 'Chores',
  configured: true,
  mcp_url: 'https://hub.example.test/m/chores/mcp',
  tab: { title: { en: 'Chores' }, icon: 'checklist', pinned: false },
}

/** card renders the body of a service's card with the account in the cache (as the page reads it) and answers the pin. */
function card(m: AccountModule, answer: (init?: RequestInit) => Response, owner = false) {
  let held = { id: 'acc_1', name: 'Example family', members: [], invites: [], modules: [m] } as FHAccount
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    if (String(input) === '/api/me/tabs/chores' && init?.method === 'PUT') {
      const res = answer(init)
      if (res.ok) held = { ...held, modules: [{ ...m, tab: m.tab && { ...m.tab, pinned: (JSON.parse(String(init.body)) as { pinned: boolean }).pinned } }] }
      return res
    }
    if (String(input) === '/api/account') return json(held)
    return json({ error: 'not_found', message: 'not found' }, 404)
  })
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  qc.setQueryData<Me>(qk.me, { person: { id: 'per_1', name: 'Member', role: owner ? 'owner' : 'member', superadmin: false }, account: { id: 'acc_1', name: 'Example family' } })
  qc.setQueryData<FHAccount>(qk.account, held)
  const view = render(
    <QueryClientProvider client={qc}>
      <MemoryRouter>
        <StepUpProvider>
          <Live owner={owner} />
        </StepUpProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  )
  return { fetch, qc, view }
}

/** Live is the card as the page draws it: its resource is read from the account in the cache, so a change shows. */
function Live({ owner }: { owner: boolean }) {
  const m = useAccount<FHAccount>().data?.modules?.[0]
  return m ? <ServiceBody resource={m} owner={owner} /> : null
}

const pinnedInCache = (qc: QueryClient) => qc.getQueryData<FHAccount>(qk.account)?.modules?.[0]?.tab?.pinned

describe('ServiceBody: the screen of a module with a tab', () => {
  it('links "Open" to the screen without a tab while the viewer does not pin it, to its tab once they do', () => {
    const first = card(chores, () => new Response(null, { status: 204 }))
    expect(screen.getByRole('link', { name: 'Open' })).toHaveAttribute('href', '/module/chores')
    expect(screen.getByRole('switch', { name: 'Show in tab bar' })).not.toBeChecked()
    first.view.unmount()
    card({ ...chores, tab: { title: { en: 'Chores' }, icon: 'checklist', pinned: true } }, () => new Response(null, { status: 204 }))
    expect(screen.getByRole('link', { name: 'Open' })).toHaveAttribute('href', '/tab/chores')
    expect(screen.getByRole('switch', { name: 'Show in tab bar' })).toBeChecked()
  })

  it('is the same for a member, who has no setup row of a family service', () => {
    card(chores, () => new Response(null, { status: 204 }), false)
    expect(screen.getByRole('link', { name: 'Open' })).toBeInTheDocument()
    expect(screen.getByRole('switch', { name: 'Show in tab bar' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^Setup/ })).not.toBeInTheDocument()
  })

  it('has neither for a module without a tab', () => {
    const { view } = card(diary, () => new Response(null, { status: 204 }))
    expect(view.container).toBeEmptyDOMElement()
  })

  it('has "Open" but no switch on a hub without pins', () => {
    card({ ...chores, tab: { title: { en: 'Chores' }, icon: 'checklist' } }, () => new Response(null, { status: 204 }))
    expect(screen.getByRole('link', { name: 'Open' })).toHaveAttribute('href', '/tab/chores')
    expect(screen.queryByRole('switch')).not.toBeInTheDocument()
  })

  it('pins at once, sends the pin, and keeps it', async () => {
    const user = userEvent.setup()
    let sent: unknown
    const { qc } = card(chores, (init) => {
      sent = JSON.parse(String(init?.body))
      return new Response(null, { status: 204 })
    })
    await user.click(screen.getByRole('switch', { name: 'Show in tab bar' }))
    await waitFor(() => expect(screen.getByRole('switch', { name: 'Show in tab bar' })).toBeChecked())
    await waitFor(() => expect(sent).toEqual({ pinned: true }))
    // The tab bar and the link follow with the hub's answer.
    await waitFor(() => expect(pinnedInCache(qc)).toBe(true))
    expect(screen.getByRole('link', { name: 'Open' })).toHaveAttribute('href', '/tab/chores')
    expect(screen.getByRole('switch', { name: 'Show in tab bar' })).toBeChecked()
  })

  it('puts the switch back and says why when the hub refuses', async () => {
    const user = userEvent.setup()
    const { qc } = card(chores, () => json({ error: 'not_found', message: 'no such module' }, 404))
    await user.click(screen.getByRole('switch', { name: 'Show in tab bar' }))
    await waitFor(() => expect(pinnedInCache(qc)).toBe(false))
    expect(screen.getByRole('switch', { name: 'Show in tab bar' })).not.toBeChecked()
    expect(screen.getByRole('link', { name: 'Open' })).toHaveAttribute('href', '/module/chores')
  })
})
