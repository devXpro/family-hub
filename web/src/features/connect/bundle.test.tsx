import { AppProvider, configure, ConnectPage, ConsentPage, dismissToast, i18n, StepUpProvider, toastStore, type Connection, type Me } from '@devxpro/mcp-gatekeeper-ui'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { HouseHeart } from 'lucide-react'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import { connect, consent } from '@/App'
import { ModuleTile } from '@/components/ui/tile'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import { bundleResourceName } from '@/lib/bundle'
import { qk } from '@/lib/queries'
import { serviceCards } from '@/lib/setup'
import type { AccountBundle, AccountModule, BundleModule, FHAccount } from '@/lib/types'
import { GroupTile } from './bundle'

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })
beforeAll(async () => {
  await i18n.changeLanguage('en')
})
afterEach(() => {
  vi.restoreAllMocks()
  for (const t of toastStore.getSnapshot()) dismissToast(t.id)
})

// The card «All in one» at the end of /connect, as App wires it: the gatekeeper's page with the hub's slots; its
// `useExtra` reads GET /api/account/bundle while the page is open.

const module = (id: string, name: string): AccountModule => ({
  id,
  name,
  description: `${name} service.`,
  enabled: true,
  configured: true,
  healthy: true,
  mcp_url: `https://hub.example.com/mcp/${id}`,
})
const modules = [module('calendar', 'Calendar'), module('notes', 'Notes'), module('photos', 'Photos')]
const account: FHAccount = { id: 'acc_1', name: 'Example family', members: [], invites: [], modules }

const row = (id: string, name: string, o: Partial<BundleModule> = {}): BundleModule => ({ id, name, selected: true, new: false, needs_setup: false, ...o })
const card = (rows: BundleModule[]): AccountBundle => ({ name: 'Family Hub', mcp_url: 'https://hub.example.com/mcp/all', saved: true, modules: rows })
const threeServices = card([row('calendar', 'Calendar'), row('notes', 'Notes', { new: true, selected: false }), row('photos', 'Photos', { needs_setup: true })])

const me: Me = { person: { id: 'per_1', name: 'Alice', role: 'owner', superadmin: false }, account: { id: 'acc_1', name: 'Example family' } }

const conn = (resource: string, at: string): Connection => ({
  grant_id: `grt_${resource}_${at}`,
  resource,
  assistant: 'claude',
  client_name: 'Claude',
  person: { id: 'per_1', name: 'Alice' },
  created_at: at,
})

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })

interface Hub {
  /** GET /api/account; default `account` */
  account?: FHAccount
  bundle?: AccountBundle | 404
  connections?: Connection[]
  /** the answer to a PUT, with the ids it carried; default: the card with exactly those ticked */
  put?: (ids: string[]) => Response | Promise<Response>
}

/** hub answers the page and keeps every request; PUT bodies are in `puts`. */
function hub(h: Hub) {
  const calls: string[] = []
  const puts: string[][] = []
  let bundle = h.bundle
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const url = String(input)
    const method = init?.method ?? 'GET'
    calls.push(`${method} ${url}`)
    if (url === '/api/me') return json(me)
    if (url === '/api/account') return json(h.account ?? account)
    if (url === '/api/account/connections') return json(h.connections ?? [])
    if (url === '/api/account/icons') return json({})
    if (url === '/api/account/bundle' && method === 'GET') return bundle === 404 || !bundle ? json({ error: 'not_found', message: 'not found' }, 404) : json(bundle)
    if (url === '/api/account/bundle' && method === 'PUT') {
      const { modules: ids } = JSON.parse(String(init?.body)) as { modules: string[] }
      puts.push(ids)
      if (h.put) return h.put(ids)
      if (bundle && bundle !== 404) bundle = { ...bundle, modules: bundle.modules.map((m) => ({ ...m, selected: ids.includes(m.id) })) }
      return json(bundle)
    }
    return json({ error: 'not_found', message: 'not found' }, 404)
  })
  return { calls, puts }
}

function page() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  qc.setQueryData(qk.me, me)
  return render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={['/connect']}>
        <StepUpProvider>
          <AppProvider resources={(a) => serviceCards(a as FHAccount, 'en')} ResourceTile={ModuleTile} connect={connect}>
            <ConnectPage />
          </AppProvider>
        </StepUpProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

const bundleCard = () => screen.findByRole('region', { name: 'All in one' })
async function opened() {
  const c = await bundleCard()
  await userEvent.click(within(c).getByRole('button', { name: 'All in one: details' }))
  return c
}

describe('the card «Family Hub»', () => {
  it('draws no card for fewer than two services, and the page keeps its old sub-text', async () => {
    hub({ bundle: card([row('calendar', 'Calendar')]) })
    page()
    await screen.findByRole('region', { name: 'Calendar' })
    expect(screen.queryByRole('region', { name: 'All in one' })).toBeNull()
    expect(screen.getByText('Connect them to ChatGPT or Claude — every service has its own address.')).toBeInTheDocument()
  })

  it('draws no card on a hub without the bundle (404)', async () => {
    const { calls } = hub({ bundle: 404 })
    page()
    await screen.findByRole('region', { name: 'Calendar' })
    await waitFor(() => expect(calls).toContain('GET /api/account/bundle'))
    expect(screen.queryByRole('region', { name: 'All in one' })).toBeNull()
  })

  it('asks for the card once the page is open, and shows it under its heading with the page sub-text of the bundle', async () => {
    const { calls } = hub({ bundle: threeServices })
    page()
    const c = await bundleCard()
    expect(calls.filter((x) => x === 'GET /api/account/bundle')).toHaveLength(1)
    expect(screen.getByRole('heading', { name: 'If your assistant takes only one connector' })).toBeInTheDocument()
    expect(document.body).toHaveTextContent('every service has its own address, and “All in one” has one for all of them.')
    expect(within(c).getByText('One connector instead of many')).toBeInTheDocument()
    // The pill counts what is ticked.
    expect(within(c).getByText('2 of 3')).toBeInTheDocument()
  })

  it('lists the services with a switch each, «new» and «Needs setup», and the hint', async () => {
    hub({ bundle: threeServices })
    page()
    const c = await opened()
    expect(within(c).getByText('What is in “Family Hub”')).toBeInTheDocument()
    expect(within(c).getByRole('switch', { name: 'Calendar' })).toBeChecked()
    // «new» sits next to the name: the accessible name of the switch carries it.
    expect(within(c).getByRole('switch', { name: /Notes/ })).not.toBeChecked()
    expect(within(c).getByText('new')).toBeInTheDocument()
    expect(within(c).getByRole('switch', { name: 'Photos' })).toBeChecked()
    expect(within(c).getByText('Needs setup')).toBeInTheDocument()
    expect(within(c).getByText('After changes, refresh the tool list in Claude or ChatGPT.')).toBeInTheDocument()
  })

  it('names a service with a tab as its tab does, on its card and among the ticks', async () => {
    const tabbed = modules.map((m) => (m.id === 'photos' ? { ...m, tab: { title: { en: 'Pictures', ru: 'Фото' }, icon: 'image' } } : m))
    hub({ account: { ...account, modules: tabbed }, bundle: threeServices })
    page()
    expect(await screen.findByRole('region', { name: 'Pictures' })).toBeInTheDocument()
    const c = await opened()
    expect(within(c).getByRole('switch', { name: 'Pictures' })).toBeChecked()
    expect(within(c).queryByRole('switch', { name: 'Photos' })).toBeNull()
  })

  it('names the connector «Family Hub» in the connect block, with the address', async () => {
    hub({ bundle: threeServices })
    page()
    const c = await opened()
    await userEvent.click(within(c).getByRole('button', { name: /^Assistants/ }))
    expect(within(c).getByText('In Claude and ChatGPT it is called “Family Hub”.')).toBeInTheDocument()
    expect(c).toHaveTextContent('https://hub.example.com/mcp/all')
    const claude = within(c).getByRole('link', { name: /Claude/ })
    expect(claude.getAttribute('href')).toContain('connectorName=Family%20Hub')
  })

  it('with nothing ticked: a warning pill, both assistant buttons off, and the reason in place of the hint', async () => {
    hub({ bundle: card([row('calendar', 'Calendar', { selected: false }), row('notes', 'Notes', { selected: false })]) })
    page()
    const c = await opened()
    expect(within(c).getByText('0 of 2')).toBeInTheDocument()
    await userEvent.click(within(c).getByRole('button', { name: /^Assistants/ }))
    for (const name of [/ChatGPT/, /Claude/]) {
      const b = within(c).getByRole('link', { name }).closest('[aria-disabled]') ?? within(c).getByRole('button', { name })
      expect(b).toHaveAttribute('aria-disabled', 'true')
    }
    expect(within(c).getByText('Tick at least one service to connect your assistant.')).toBeInTheDocument()
  })

  it('says once which ticked services are also connected on their own, in the order they were connected', async () => {
    hub({ bundle: threeServices, connections: [conn('photos', '2026-12-02T10:00:00Z'), conn('calendar', '2026-12-01T10:00:00Z'), conn('notes', '2026-12-03T10:00:00Z'), conn('all', '2026-12-04T10:00:00Z')] })
    page()
    const note = await screen.findByRole('note')
    // Notes is connected on its own but not in the bundle: not named. The bundle's own connection is not a duplicate.
    expect(note).toHaveTextContent('Already connected on their own: Calendar, Photos. If one chat has both them and “All in one” on, the tools will appear twice.')
    expect(screen.getAllByRole('note')).toHaveLength(1)
  })

  it('has no callout when nothing is connected on its own', async () => {
    hub({ bundle: threeServices, connections: [conn('all', '2026-12-04T10:00:00Z')] })
    page()
    await bundleCard()
    expect(screen.queryByRole('note')).toBeNull()
  })

  it('shows its connections, named «Family Hub», on its own card', async () => {
    hub({ bundle: threeServices, connections: [{ ...conn('all', '2026-12-04T10:00:00Z') }] })
    page()
    const c = await opened()
    await userEvent.click(within(c).getByRole('button', { name: /^Assistants/ }))
    expect(within(c).getByRole('button', { name: /Disconnect/ })).toBeInTheDocument()
  })
})

describe('the ticks', () => {
  it('a switch waits for the hub: it keeps its place and is busy until the answer, then follows it', async () => {
    let release: (r: Response) => void = () => undefined
    const { puts } = hub({ bundle: threeServices, put: () => new Promise<Response>((r) => (release = r)) })
    page()
    const c = await opened()
    await userEvent.click(within(c).getByRole('switch', { name: 'Calendar' }))
    // Calendar is ticked: unticking asks for [photos] only, and nothing moves before the answer.
    await waitFor(() => expect(puts).toEqual([['photos']]))
    const sw = within(c).getByRole('switch', { name: 'Calendar' })
    expect(sw).toBeChecked()
    expect(sw).toBeDisabled()
    expect(within(c).getByRole('img', { name: 'Waiting for confirmation' })).toBeInTheDocument()
    expect(within(c).getByText('2 of 3')).toBeInTheDocument()
    release(json(card([row('calendar', 'Calendar', { selected: false }), row('notes', 'Notes', { new: true, selected: false }), row('photos', 'Photos', { needs_setup: true })])))
    await waitFor(() => expect(within(c).getByRole('switch', { name: 'Calendar' })).not.toBeChecked())
    expect(within(c).getByRole('switch', { name: 'Calendar' })).toBeEnabled()
    expect(within(c).getByText('1 of 3')).toBeInTheDocument()
  })

  it('ticking in asks the hub with the new set of services; ids it is not asked about stay as they are', async () => {
    const { puts } = hub({ bundle: threeServices })
    page()
    const c = await opened()
    await userEvent.click(within(c).getByRole('switch', { name: /Notes/ }))
    await waitFor(() => expect(within(c).getByRole('switch', { name: /Notes/ })).toBeChecked())
    expect(puts).toEqual([['calendar', 'notes', 'photos']])
    expect(within(c).getByText('3 of 3')).toBeInTheDocument()
  })

  it('unticking the last service turns the assistant buttons off', async () => {
    hub({ bundle: card([row('calendar', 'Calendar'), row('notes', 'Notes', { selected: false })]) })
    page()
    const c = await opened()
    await userEvent.click(within(c).getByRole('switch', { name: 'Calendar' }))
    await waitFor(() => expect(within(c).getByText('0 of 2')).toBeInTheDocument())
    await userEvent.click(within(c).getByRole('button', { name: /^Assistants/ }))
    expect(within(c).getByText('Tick at least one service to connect your assistant.')).toBeInTheDocument()
  })

  it('adding a service that needs the passkey asks for it first, and cancelling changes nothing', async () => {
    const { puts } = hub({ bundle: threeServices, put: () => json({ error: 'step_up_required', message: 'confirm with your passkey first' }, 403) })
    page()
    const c = await opened()
    await userEvent.click(within(c).getByRole('switch', { name: /Notes/ }))
    // The sheet names the service, in the hub's words.
    expect(await screen.findByText('To add “Notes” to “All in one”, confirm with your passkey.')).toBeInTheDocument()
    expect(within(c).getByRole('switch', { name: /Notes/ })).toBeDisabled()
    await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(within(c).getByRole('switch', { name: /Notes/ })).toBeEnabled())
    expect(within(c).getByRole('switch', { name: /Notes/ })).not.toBeChecked()
    // One try, no retry after a cancel.
    expect(puts).toHaveLength(1)
    expect(toastStore.getSnapshot()).toHaveLength(0)
  })

  it('an error is said in a toast, the switch stays, and the card is read again', async () => {
    const { calls } = hub({ bundle: threeServices, put: () => json({ error: 'invalid', message: 'notes is not one of your services' }, 400) })
    page()
    const c = await opened()
    await userEvent.click(within(c).getByRole('switch', { name: /Notes/ }))
    await waitFor(() => expect(toastStore.getSnapshot()).toHaveLength(1))
    expect(within(c).getByRole('switch', { name: /Notes/ })).not.toBeChecked()
    await waitFor(() => expect(calls.filter((x) => x === 'GET /api/account/bundle').length).toBeGreaterThan(1))
  })
})

describe('GroupTile', () => {
  function tile(group: string, list: AccountModule[]) {
    hub({})
    const qc = new QueryClient()
    qc.setQueryData(qk.account, { ...account, modules: list })
    qc.setQueryData(qk.icons, {})
    return render(
      <QueryClientProvider client={qc}>
        <GroupTile group={group} />
      </QueryClientProvider>,
    )
  }

  it('draws the tile of the service whose name is the group', () => {
    const { container } = tile('Notes', modules)
    expect(container.querySelector('span')).not.toBeNull()
  })

  it('finds a service by «Name (id)», the label of two services that share a name', () => {
    const twin = { ...module('notes-2', 'Notes'), id: 'notes-2' }
    const { container } = tile('Notes (notes-2)', [module('notes', 'Notes'), twin])
    expect(container.querySelector('span')).not.toBeNull()
  })

  it('draws nothing for a group it does not know', () => {
    const { container } = tile('Unknown', modules)
    expect(container).toBeEmptyDOMElement()
  })
})

describe('the name of a connection to the bundle (connect.resourceName)', () => {
  it('names the bundle «Family Hub» and no other resource', () => {
    expect(bundleResourceName('all')).toBe('Family Hub')
    expect(bundleResourceName('notes')).toBeUndefined()
    expect(connect.resourceName).toBe(bundleResourceName)
  })
})

describe('the consent of the bundle (consent.Description)', () => {
  function consentPage(resource: { id: string; name: string; description: string }) {
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = String(input)
      if (url === '/api/me') return json(me)
      if (url === '/api/account') return json(account)
      if (url === '/api/account/icons') return json({})
      if (url.startsWith('/api/oauth/txn/txn_1'))
        return json({
          assistant: 'claude',
          client_name: 'Claude',
          redirect_host: 'claude.ai',
          resource: { ...resource, tools: [{ name: 'notes_list', title: 'List notes', access: 'read', group: 'Notes' }] },
          account: { id: 'acc_1', name: 'Example family' },
          already_granted: false,
          started_from: 'assistant',
        })
      return json({ error: 'not_found', message: 'not found' }, 404)
    })
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    qc.setQueryData(qk.me, me)
    return render(
      <QueryClientProvider client={qc}>
        <MemoryRouter initialEntries={['/consent?txn=txn_1']}>
          <AppProvider resources={(a) => serviceCards(a as FHAccount, 'en')} ResourceTile={ModuleTile} connect={connect} consent={consent}>
            <ConsentPage />
          </AppProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    )
  }

  it('says the hub’s own sentence under the title of the bundle, in the person’s language', async () => {
    consentPage({ id: 'all', name: 'Family Hub', description: 'One connector for the services you put in it on the Services page.' })
    expect(await screen.findByText('Services you ticked in “All in one”.')).toBeInTheDocument()
    expect(screen.queryByText(/One connector for the services/)).toBeNull()
  })

  it('says it in Russian for a person who reads Russian', async () => {
    await i18n.changeLanguage('ru')
    try {
      consentPage({ id: 'all', name: 'Family Hub', description: 'One connector for the services you put in it on the Services page.' })
      expect(await screen.findByText(ru['bundle.consent'])).toBeInTheDocument()
      expect(screen.queryByText('Services you ticked in “All in one”.')).toBeNull()
    } finally {
      await i18n.changeLanguage('en')
    }
  })

  it('keeps the server’s text for any other resource', async () => {
    consentPage({ id: 'notes', name: 'Notes', description: 'Notes service.' })
    expect(await screen.findByText('Notes service.')).toBeInTheDocument()
    expect(screen.queryByText('Services you ticked in “All in one”.')).toBeNull()
  })
})
