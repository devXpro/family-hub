import { configure, i18n, Toaster } from '@devxpro/mcp-gatekeeper-ui'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { HouseHeart } from 'lucide-react'
import type { ComponentType } from 'react'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import type { NotifyState } from '@/lib/notify'
import type { AccountModule, FHAccount } from '@/lib/types'
import { qk } from '@/lib/queries'
import { NotifyPage } from './NotifyPage'
import { NotifySection } from './NotifySection'

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })
beforeAll(async () => {
  await i18n.changeLanguage('en')
})
afterEach(() => vi.restoreAllMocks())

const state = (over: Partial<NotifyState> = {}): NotifyState => ({
  push: true,
  modules: [
    { id: 'chores', name: 'Chores', kinds: ['alert', 'call'], alert: true, call: true },
    { id: 'photos', name: 'Photos', kinds: ['alert'], alert: true },
  ],
  devices: [
    { id: 'dev_phone', platform: 'ios', name: 'iPhone', ring: true, alerts: true, created_at: '2026-12-01T10:00:00Z', last_used_at: '2026-12-09T10:00:00Z' },
    { id: 'dev_watch', platform: 'watchos', name: 'Apple Watch', ring: false, alerts: false, created_at: '2026-12-01T10:00:00Z' },
  ],
  ...over,
})

function json(body: unknown, status = 200, headers: Record<string, string> = {}) {
  return new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json', ...headers } })
}

/**
 * render puts `Ui` under a client that already holds the state the hub answered and the account (its modules name the
 * services: `modules`); every other request goes to `answer`.
 */
function show(
  Ui: ComponentType,
  initial: NotifyState | undefined,
  answer: (url: string, init?: RequestInit) => Response = () => new Response(null, { status: 204 }),
  modules: AccountModule[] = [],
) {
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => answer(String(input), init))
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  if (initial) qc.setQueryData(qk.notify, initial)
  qc.setQueryData<FHAccount>(qk.account, { id: 'acc_1', name: 'Example family', members: [], invites: [], modules })
  render(
    <QueryClientProvider client={qc}>
      <MemoryRouter>
        <Ui />
        <Toaster />
      </MemoryRouter>
    </QueryClientProvider>,
  )
  return { fetch, qc }
}

const writes = (fetch: ReturnType<typeof show>['fetch']) => fetch.mock.calls.map(([u, i]) => `${i?.method ?? 'GET'} ${String(u)} ${i?.body ?? ''}`.trim())

describe('the switches', () => {
  it('draw only the kinds a module declared', () => {
    show(NotifyPage, state())
    const chores = screen.getByRole('region', { name: 'Chores' })
    expect(within(chores).getByRole('switch', { name: /Notifications/ })).toBeChecked()
    expect(within(chores).getByRole('switch', { name: /Calls/ })).toBeChecked()
    const photos = screen.getByRole('region', { name: 'Photos' })
    expect(within(photos).getByRole('switch', { name: /Notifications/ })).toBeInTheDocument()
    expect(within(photos).queryByRole('switch', { name: /Calls/ })).not.toBeInTheDocument()
  })

  it('name a module with a tab as its tab does, in the person’s language, and one without by its name', () => {
    const chores: AccountModule = { id: 'chores', name: 'Home chores', description: '', enabled: true, configured: true, healthy: true, mcp_url: '', tab: { title: { en: 'Chores', ru: 'Дела' }, icon: 'list' } }
    const [first, second] = state().modules ?? []
    show(NotifyPage, state({ modules: [{ ...first, name: 'Home chores' }, second] }), undefined, [chores])
    expect(screen.getByRole('region', { name: 'Chores' })).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: 'Home chores' })).toBeNull()
    expect(screen.getByRole('region', { name: 'Photos' })).toBeInTheDocument()
  })

  it('flip at once and tell the hub only the kind that changed', async () => {
    const user = userEvent.setup()
    const { fetch } = show(NotifyPage, state())
    const call = within(screen.getByRole('region', { name: 'Chores' })).getByRole('switch', { name: /Calls/ })
    await user.click(call)
    expect(call).not.toBeChecked()
    await waitFor(() => expect(writes(fetch)).toEqual(['PUT /api/me/notify/chores {"call":false}']))
    expect(within(screen.getByRole('region', { name: 'Chores' })).getByRole('switch', { name: /Notifications/ })).toBeChecked()
  })

  it('go back, with the hub’s words, when the hub refuses', async () => {
    const user = userEvent.setup()
    show(NotifyPage, state(), () => json({ error: 'invalid', message: 'x' }, 400))
    const alert = within(screen.getByRole('region', { name: 'Photos' })).getByRole('switch', { name: /Notifications/ })
    await user.click(alert)
    await waitFor(() => expect(alert).toBeChecked())
    expect((await screen.findAllByText('Check what you entered.')).length).toBeGreaterThan(0)
  })

  it('say so when no service notifies, and keep the devices', () => {
    show(NotifyPage, state({ modules: [{ id: 'quiet', name: 'Quiet', kinds: [] }] }))
    expect(screen.getByText('No service sends notifications yet')).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: 'Quiet' })).not.toBeInTheDocument()
    expect(screen.getByRole('region', { name: 'iPhone' })).toBeInTheDocument()
  })

  it('say when the hub sends nothing', () => {
    show(NotifyPage, state({ push: false }))
    expect(screen.getByText("This hub isn't sending notifications or calls right now.")).toBeInTheDocument()
  })
})

describe('the devices', () => {
  it('list each with its own switch, and a test banner only for one that takes banners', () => {
    show(NotifyPage, state())
    const phone = screen.getByRole('region', { name: 'iPhone' })
    expect(within(phone).getByRole('switch', { name: 'Ring this device' })).toBeChecked()
    expect(within(phone).getByRole('button', { name: 'Test call' })).toBeInTheDocument()
    expect(within(phone).getByRole('button', { name: 'Test notification' })).toBeInTheDocument()
    const watch = screen.getByRole('region', { name: 'Apple Watch' })
    expect(within(watch).getByRole('switch', { name: 'Ring this device' })).not.toBeChecked()
    expect(within(watch).getByRole('button', { name: 'Test call' })).toBeInTheDocument()
    expect(within(watch).queryByRole('button', { name: 'Test notification' })).not.toBeInTheDocument()
    expect(within(phone).getByText(/Last used/)).toBeInTheDocument()
  })

  it('show the key fingerprints of a device that has keys, read-only, and nothing for one without', () => {
    const base = state()
    const keys = { sign: 'YWKM KTLR HZN7 PWC2', agree: 'B3DF 6SAX B3X2 OPHT', set_at: '2026-12-10T09:00:00.000Z' }
    show(NotifyPage, state({ devices: (base.devices ?? []).map((d) => (d.platform === 'ios' ? { ...d, keys } : d)) }))
    const phone = screen.getByRole('region', { name: 'iPhone' })
    expect(within(phone).getByText('Signing key')).toBeInTheDocument()
    expect(within(phone).getByText('YWKM KTLR HZN7 PWC2')).toBeInTheDocument()
    expect(within(phone).getByText('Encryption key')).toBeInTheDocument()
    expect(within(phone).getByText('B3DF 6SAX B3X2 OPHT')).toBeInTheDocument()
    // read-only: no button or link of them, only the rows of before
    expect(within(phone).getAllByRole('button').map((b) => b.textContent)).toEqual(['Test call', 'Test notification', 'Delete'])
    const watch = screen.getByRole('region', { name: 'Apple Watch' })
    expect(within(watch).queryByText('Signing key')).toBeNull()
  })

  it('give a device without keys no key rows', () => {
    show(NotifyPage, state())
    expect(screen.queryByText('Signing key')).toBeNull()
    expect(screen.queryByText('Encryption key')).toBeNull()
  })

  it('give a watch with its own alert token both test buttons', () => {
    const base = state()
    show(NotifyPage, state({ devices: (base.devices ?? []).map((d) => (d.platform === 'watchos' ? { ...d, alerts: true } : d)) }))
    const watch = screen.getByRole('region', { name: 'Apple Watch' })
    expect(within(watch).getByRole('button', { name: 'Test call' })).toBeInTheDocument()
    expect(within(watch).getByRole('button', { name: 'Test notification' })).toBeInTheDocument()
  })

  it('switch ringing with a PATCH', async () => {
    const user = userEvent.setup()
    const { fetch } = show(NotifyPage, state(), () => json({ device: {} }))
    await user.click(within(screen.getByRole('region', { name: 'Apple Watch' })).getByRole('switch', { name: 'Ring this device' }))
    await waitFor(() => expect(writes(fetch)).toEqual(['PATCH /api/me/devices/dev_watch {"ring":true}']))
  })

  it('send a test call, and say so', async () => {
    const user = userEvent.setup()
    const { fetch } = show(NotifyPage, state(), () => json({ id: 'ntf_1' }, 202))
    await user.click(within(screen.getByRole('region', { name: 'iPhone' })).getByRole('button', { name: 'Test call' }))
    await waitFor(() => expect(writes(fetch)).toEqual(['POST /api/me/devices/dev_phone/test {"kind":"call"}']))
    expect((await screen.findAllByText('Test call sent')).length).toBeGreaterThan(0)
  })

  it('send a test banner', async () => {
    const user = userEvent.setup()
    const { fetch } = show(NotifyPage, state(), () => json({ id: 'ntf_1' }, 202))
    await user.click(within(screen.getByRole('region', { name: 'iPhone' })).getByRole('button', { name: 'Test notification' }))
    await waitFor(() => expect(writes(fetch)).toEqual(['POST /api/me/devices/dev_phone/test {"kind":"alert"}']))
    expect((await screen.findAllByText('Test notification sent')).length).toBeGreaterThan(0)
  })

  it('say the rate-limit words when the hub says 429', async () => {
    const user = userEvent.setup()
    show(NotifyPage, state(), () => json({ error: 'rate_limited', message: 'x' }, 429, { 'Retry-After': '120' }))
    await user.click(within(screen.getByRole('region', { name: 'iPhone' })).getByRole('button', { name: 'Test call' }))
    expect((await screen.findAllByText('Too many tries. Wait a minute.')).length).toBeGreaterThan(0)
  })

  it('delete one after an action sheet, and keep the other', async () => {
    const user = userEvent.setup()
    const { fetch } = show(NotifyPage, state())
    await user.click(within(screen.getByRole('region', { name: 'Apple Watch' })).getByRole('button', { name: 'Delete Apple Watch' }))
    const ask = await screen.findByRole('alertdialog')
    expect(within(ask).getByText('Delete Apple Watch?')).toBeInTheDocument()
    expect(writes(fetch)).toEqual([])
    await user.click(within(ask).getByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(screen.queryByRole('region', { name: 'Apple Watch' })).not.toBeInTheDocument())
    expect(writes(fetch)).toEqual(['DELETE /api/me/devices/dev_watch'])
    expect(screen.getByRole('region', { name: 'iPhone' })).toBeInTheDocument()
  })

  it('delete nothing on cancel', async () => {
    const user = userEvent.setup()
    const { fetch } = show(NotifyPage, state())
    await user.click(within(screen.getByRole('region', { name: 'iPhone' })).getByRole('button', { name: 'Delete iPhone' }))
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Cancel' }))
    expect(writes(fetch)).toEqual([])
    expect(screen.getByRole('region', { name: 'iPhone' })).toBeInTheDocument()
  })

  it('tell the person to install the app when they have none', () => {
    show(NotifyPage, state({ devices: [] }))
    expect(screen.getByText('Install the Family Hub AI app on your iPhone to get notifications and calls.')).toBeInTheDocument()
  })
})

describe('the row on Family', () => {
  it('leads to the page when the hub can send', () => {
    show(NotifySection, state({ devices: [] }))
    expect(screen.getByRole('link', { name: 'Notifications and calls' })).toHaveAttribute('href', '/account/notifications')
  })

  it('shows for a person with a device even when the hub cannot send now', () => {
    show(NotifySection, state({ push: false }))
    expect(screen.getByRole('link', { name: 'Notifications and calls' })).toBeInTheDocument()
  })

  it('is not there when the hub cannot send and the person has no device', () => {
    show(NotifySection, state({ push: false, devices: [] }))
    expect(screen.queryByRole('link')).not.toBeInTheDocument()
  })

  it('is not there while it loads, or when the hub does not know the route', async () => {
    show(NotifySection, undefined, () => json({ error: 'not_found', message: 'x' }, 404))
    await waitFor(() => expect(screen.queryByRole('link')).not.toBeInTheDocument())
  })
})
