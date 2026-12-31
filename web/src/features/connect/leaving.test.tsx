import { AppProvider, configure, ConnectPage, dismissToast, i18n, StepUpProvider, toastStore, type CardSlotProps, type Me } from '@devxpro/mcp-gatekeeper-ui'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { HouseHeart } from 'lucide-react'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import { ModuleTile } from '@/components/ui/tile'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import { qk } from '@/lib/queries'
import { serviceCards, type BareCard } from '@/lib/setup'
import type { AccountModule, FHAccount, LeavingModule, SetupState } from '@/lib/types'
import { ServiceDetail, ServiceEnd, ServiceSetup, ServiceStatus } from './slots'

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })
beforeAll(async () => {
  await i18n.changeLanguage('en')
})
afterEach(() => {
  for (const t of toastStore.getSnapshot()) dismissToast(t.id)
})

// A personal service switched off for the family, or hidden from it, while the viewer is still signed in to it
// (GET /api/account "leaving"): "Sign out" is all they get, on the owner's card of it or on a bare card, and nobody gets
// the "My …" row while it is off. The page is the gatekeeper's, with Family Hub's cards and slots as App wires them.

const notes: AccountModule = {
  id: 'notes',
  name: 'Notes',
  description: 'Everyone has their own notebook.',
  enabled: false,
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
  configured: true,
  healthy: true,
  mcp_url: 'https://hub.example.test/m/diary/mcp',
}

const off: LeavingModule = { id: 'notes', name: 'Notes', hidden: false }
const hidden: LeavingModule = { ...off, hidden: true }

const family = (modules: AccountModule[], leaving: LeavingModule[] = []): FHAccount => ({
  id: 'acc_1',
  name: 'Example family',
  members: [],
  invites: [],
  modules,
  leaving,
})

const me = (role: 'owner' | 'member'): Me => ({
  person: { id: 'per_1', name: 'Member', role, superadmin: false },
  account: { id: 'acc_1', name: 'Example family' },
})

const signedIn: SetupState = {
  fields: [
    { key: 'login', label: { en: 'Email' }, type: 'text', required: true, set: true, step: 'login' },
    { key: 'code', label: { en: 'Code' }, type: 'text', required: true, set: false, step: 'code' },
    { key: 'password', label: { en: 'Password' }, type: 'sealed', required: false, set: false, step: 'code' },
  ],
  configured: true,
  step: 'login',
}

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })
}

/**
 * hub answers the page: /api/account with accounts in turn (the last one again), no connections, and the notebook's
 * setup: its GET signed in, its PUT by put. It keeps every request, and the values of every PUT.
 */
function hub(role: 'owner' | 'member', accounts: FHAccount[], put: (values: Record<string, string>) => Response = () => json({ ...signedIn, configured: false }), setup = signedIn) {
  const calls: string[] = []
  const puts: Record<string, string>[] = []
  let n = 0
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const url = String(input)
    const method = init?.method ?? 'GET'
    calls.push(`${method} ${url}`)
    if (url === '/api/me') return json(me(role))
    if (url === '/api/account') return json(accounts[Math.min(n++, accounts.length - 1)])
    if (url === '/api/account/connections') return json([])
    if (url === '/api/account/modules/notes/setup' && method === 'GET') return json(setup)
    if (url === '/api/account/modules/notes/setup' && method === 'PUT') {
      const { values } = JSON.parse(String(init?.body)) as { values: Record<string, string> }
      puts.push(values)
      return put(values)
    }
    return json({ error: 'not_found', message: 'not found' }, 404)
  })
  return { calls, puts }
}

/** page renders /connect for a person of the family, wired as App wires it. */
function page(role: 'owner' | 'member') {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  qc.setQueryData<Me>(qk.me, me(role))
  render(
    <QueryClientProvider client={qc}>
      <MemoryRouter>
        <StepUpProvider>
          <AppProvider
            resources={(a) => serviceCards(a as FHAccount, 'en')}
            ResourceTile={ModuleTile}
            connect={{ Badge: ServiceStatus, Note: ServiceDetail, BodyEnd: ServiceSetup, End: ServiceEnd, collapsible: true }}
          >
            <ConnectPage />
          </AppProvider>
        </StepUpProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

/** opened finds the card of a service and opens it with a tap on its header, as App's collapsed cards need. */
async function opened(name: string) {
  const card = await screen.findByRole('region', { name })
  await userEvent.click(within(card).getByRole('button', { name: `${name}: details` }))
  return card
}

const toasts = () => toastStore.getSnapshot().map((t) => t.text)

describe('serviceCards', () => {
  it('lays leaving on the owner’s card of the module, and gives what the account does not list a bare card', () => {
    const [d, n] = serviceCards(family([diary, notes], [off]), 'en')
    expect(d).toEqual(diary)
    expect(n).toEqual({ ...notes, leaving: off })
    const bare: BareCard = { bare: true, id: 'notes', name: 'Notes', mcp_url: '', enabled: false, listed: true, setup_scope: 'person', leaving: hidden }
    expect(serviceCards(family([diary], [hidden]), 'en')).toEqual([diary, bare])
  })

  it('gives a member who is not signed in to a switched-off service no card of it', () => {
    // A member's modules are the ones that are on; with nothing to leave, nothing more.
    expect(serviceCards(family([diary]), 'en')).toEqual([diary])
    expect(serviceCards({ ...family([diary]), leaving: undefined }, 'en')).toEqual([diary])
  })

  it('titles a module with a tab as its tab does, in the viewer’s language, and keeps every manifest name (the connector’s)', () => {
    const browser: AccountModule = { ...diary, id: 'browser', name: 'Browser', tab: { title: { en: 'Browser', ru: 'Браузер' }, icon: 'globe' } }
    const [b, d] = serviceCards(family([browser, diary]), 'ru')
    expect(b).toMatchObject({ name: 'Browser', title: 'Браузер' })
    expect(d).toEqual(diary)
    expect(serviceCards(family([browser]), 'pl')[0]).toMatchObject({ name: 'Browser', title: 'Browser' })
  })
})

describe('a bare card', () => {
  /** bare renders Family Hub's parts of a bare card as the page does for a card that is off: no BodyEnd. */
  function bare(leaving: LeavingModule, owner: boolean) {
    const [card] = serviceCards(family([], [leaving]), 'en')
    const props: CardSlotProps = { resource: card, owner }
    hub(owner ? 'owner' : 'member', [family([], [leaving])])
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    qc.setQueryData<Me>(qk.me, me(owner ? 'owner' : 'member'))
    return render(
      <QueryClientProvider client={qc}>
        <MemoryRouter>
          <StepUpProvider>
            <ServiceStatus {...props} />
            <ServiceDetail {...props} />
            <ServiceEnd {...props} />
          </StepUpProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    ).container
  }

  it.each([
    [false, 'This service is switched off'],
    [true, 'This service is no longer available'],
  ])('of a member (hidden: %s) says why it is there and offers "Sign out" only', (isHidden, words) => {
    const card = bare(isHidden ? hidden : off, false)
    expect(card).toHaveTextContent(new RegExp(`^${words}Sign out$`))
    expect(screen.getByRole('button', { name: 'Sign out' })).toBeInTheDocument()
    expect(screen.queryByRole('switch')).toBeNull()
  })

  it('of the owner has no switch either', () => {
    bare(hidden, true)
    expect(screen.getByRole('button', { name: 'Sign out' })).toBeInTheDocument()
    expect(screen.queryByRole('switch')).toBeNull()
  })
})

describe('/connect with collapsed cards', () => {
  it('a closed card shows the status and why it is there; the switch and "Sign out" wait for the tap', async () => {
    hub('owner', [family([diary, notes], [off])])
    page('owner')
    const card = await screen.findByRole('region', { name: 'Notes' })
    expect(within(card).getByText('Off')).toBeInTheDocument()
    expect(within(card).queryByRole('switch')).toBeNull()
    expect(within(card).queryByRole('button', { name: 'Sign out' })).toBeNull()
    const toggle = within(card).getByRole('button', { name: 'Notes: details' })
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    await userEvent.click(toggle)
    expect(toggle).toHaveAttribute('aria-expanded', 'true')
    expect(within(card).getByRole('switch', { name: /On for the family/ })).toBeInTheDocument()
    expect(within(card).getByRole('button', { name: 'Sign out' })).toBeInTheDocument()
    // The other card stays closed.
    const diaryCard = screen.getByRole('region', { name: 'Diary' })
    expect(within(diaryCard).getByText('Working')).toBeInTheDocument()
    expect(within(diaryCard).queryByLabelText('Connection address')).toBeNull()
  })
})

describe('/connect while a personal service is off', () => {
  it('the owner’s card of a switched-off one has the switch, then "Sign out", and no "My …" row', async () => {
    hub('owner', [family([diary, notes], [off])])
    page('owner')
    const card = await opened('Notes')
    expect(within(card).getByText('Off')).toBeInTheDocument()
    const sw = within(card).getByRole('switch', { name: /On for the family/ })
    const out = within(card).getByRole('button', { name: 'Sign out' })
    expect(sw.compareDocumentPosition(out) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(within(card).queryByRole('button', { name: /^My Notes/ })).toBeNull()
    expect(within(card).queryByLabelText('Connection address')).toBeNull()
  })

  it('the owner not signed in to it gets the switch alone', async () => {
    hub('owner', [family([diary, notes])])
    page('owner')
    const card = await opened('Notes')
    expect(within(card).getByRole('switch', { name: /On for the family/ })).toBeInTheDocument()
    expect(within(card).queryByRole('button', { name: 'Sign out' })).toBeNull()
  })

  it('a hidden one is a bare card for the owner too: the footnote and "Sign out", no switch', async () => {
    hub('owner', [family([diary], [hidden])])
    page('owner')
    const card = await opened('Notes')
    expect(card).toHaveTextContent('This service is no longer available')
    expect(within(card).getByRole('button', { name: 'Sign out' })).toBeInTheDocument()
    expect(within(card).queryByRole('switch')).toBeNull()
    expect(within(card).queryByText('Off')).toBeNull()
  })

  it('a member not signed in to a switched-off one does not see it', async () => {
    const { calls } = hub('member', [family([diary])])
    page('member')
    expect(await screen.findByRole('region', { name: 'Diary' })).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: 'Notes' })).toBeNull()
    expect(calls).not.toContain('GET /api/account/modules/notes/setup')
  })

  it('"Sign out" reads the setup’s keys, sends every one empty after a confirmation, and the card goes', async () => {
    const user = userEvent.setup()
    const { calls, puts } = hub('owner', [family([diary], [hidden]), family([diary])])
    page('owner')
    const card = await opened('Notes')
    await user.click(within(card).getByRole('button', { name: 'Sign out' }))
    const ask = await screen.findByRole('alertdialog', { name: 'Sign out of “Notes”?' })
    expect(ask).toHaveTextContent("While it is off, you can't sign in again.")
    expect(calls).not.toContain('GET /api/account/modules/notes/setup') // nothing is read before the yes
    await user.click(within(ask).getByRole('button', { name: 'Sign out' }))

    await waitFor(() => expect(screen.queryByRole('region', { name: 'Notes' })).toBeNull())
    expect(puts).toEqual([{ login: '', code: '', password: '' }])
    const setup = calls.filter((c) => c.endsWith('/notes/setup'))
    expect(setup).toEqual(['GET /api/account/modules/notes/setup', 'PUT /api/account/modules/notes/setup'])
    expect(toasts()).toContain('Signed out of “Notes”')
  })

  it('"Sign out" leaves out a code field’s key: a PUT never carries one', async () => {
    const user = userEvent.setup()
    const withCode: SetupState = { ...signedIn, fields: [...(signedIn.fields ?? []), { key: 'pairing', label: { en: 'Pairing code' }, type: 'code', required: false, set: false, step: 'code' }] }
    const { puts } = hub('owner', [family([diary], [hidden]), family([diary])], undefined, withCode)
    page('owner')
    const card = await opened('Notes')
    await user.click(within(card).getByRole('button', { name: 'Sign out' }))
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Sign out' }))
    await waitFor(() => expect(puts).toHaveLength(1))
    expect(puts[0]).toEqual({ login: '', code: '', password: '' })
  })

  it('a refused sign-out (module_off) says so and keeps the card', async () => {
    const user = userEvent.setup()
    hub('owner', [family([diary, notes], [off])], () => json({ error: 'module_off', message: 'the module is switched off for the account' }, 403))
    page('owner')
    const card = await opened('Notes')
    await user.click(within(card).getByRole('button', { name: 'Sign out' }))
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Sign out' }))
    await waitFor(() => expect(toasts()).toContain("This service is switched off: you can't sign in to it now."))
    expect(screen.getByRole('region', { name: 'Notes' })).toBeInTheDocument()
  })
})
