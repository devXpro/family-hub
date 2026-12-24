import { configure, i18n, StepUpProvider, Toaster } from '@devxpro/mcp-gatekeeper-ui'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { HouseHeart } from 'lucide-react'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import type { TunnelModule, TunnelState } from '@/lib/tunnel'
import { TunnelCard } from './TunnelCard'

// The family's tunnel card against the API of docs/DESIGN.md §8.12: a module's home network opens in its own sheet
// with step-up and closes without it, ends no session and so asks nothing; a kill-switch change that ends sessions
// asks first (T17); the general settings carry the kill switch only.

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })
beforeAll(async () => {
  await i18n.changeLanguage('en')
})
afterEach(() => vi.restoreAllMocks())

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })
const at = new Date(Date.now() - 10 * 60_000).toISOString()
const route = { state: 'tunnel' as const, since: at, error: '', error_code: '' }

const BROWSER: TunnelModule = {
  id: 'browser',
  name: 'Browser',
  eligible: true,
  on: true,
  kill_switch: null,
  lan: false,
  effective: { kill_switch: { value: true, source: 'module' } },
  defaults: { kill_switch: { value: true, source: 'module' } },
  route: null,
  sessions: [
    { person: 'per_alice', name: 'Alice', color: 1, route },
    { person: 'per_bob', name: 'Bob', color: 4, route },
  ],
}

function tunnel(m: Partial<TunnelModule> = {}, over: Partial<TunnelState> = {}): TunnelState {
  return {
    scope: 'family',
    available: true,
    reason: '',
    profile: {
      type: 'wireguard',
      address: '10.66.0.2/32',
      endpoint_host: 'vpn.example.net',
      endpoint_port: 51820,
      peer_fingerprint: 'xTIBA5rb',
      preshared_key: true,
      keepalive: 25,
      mtu: 0,
      warnings: [],
      uploaded_at: at,
    },
    kill_switch: false,
    modules: [{ ...BROWSER, ...m }],
    check: { ok: true, exit_ip: '203.0.113.7', country: 'PL', colo: 'WAW', error: '', at },
    route_counts: { tunnel: 2, pending: 0, blocked: 0, direct: 0, error: 0 },
    status: { state: 'up', latest_handshake: at, down_since: null, rx_bytes: 0, tx_bytes: 0, error: '', error_code: '' },
    status_at: at,
    applied: true,
    incident: null,
    events: [],
    updated_at: at,
    updated_by: 'per_alice',
    ...over,
  }
}

type Answer = (url: string, init?: RequestInit) => Response

function card(answer: Answer) {
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => answer(String(input), init))
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  render(
    <QueryClientProvider client={qc}>
      <MemoryRouter>
        <StepUpProvider>
          <TunnelCard scope="family" />
          <Toaster />
        </StepUpProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  )
  const writes = () =>
    fetch.mock.calls.filter(([, init]) => init?.method && init.method !== 'GET').map(([u, init]) => ({ url: String(u), body: JSON.parse(String(init?.body ?? '{}')) as unknown }))
  return { fetch, writes }
}

async function openSheet() {
  await userEvent.click(await screen.findByRole('button', { name: 'Settings: Browser' }))
  return screen.findByRole('dialog', { name: 'Browser in the tunnel' })
}

describe('a module’s home network', () => {
  it('opens with step-up, names the service, and ends no session', async () => {
    const { writes } = card((_url, init) => {
      if (init?.method === 'PUT') return json({ error: 'step_up_required', message: 'step up' }, 403)
      return json(tunnel())
    })
    const sheet = await openSheet()
    await userEvent.click(within(sheet).getByRole('switch', { name: /Home network/ }))
    expect(await screen.findByText(/open your home network to the service “Browser”/)).toBeInTheDocument()
    expect(writes()).toEqual([{ url: '/api/account/tunnel/modules/browser', body: { on: true, kill_switch: null, lan: true } }])
    // The home network keeps the exit address: no «End 2 sessions?».
    expect(screen.queryByRole('alertdialog')).toBeNull()
  })

  it('closes at once, without step-up', async () => {
    let lan = true
    const { writes } = card((_url, init) => {
      if (init?.method === 'PUT') lan = false
      return json(tunnel({ lan }))
    })
    const sheet = await openSheet()
    const sw = within(sheet).getByRole('switch', { name: /Home network/ })
    expect(sw).toBeChecked()
    await userEvent.click(sw)
    await waitFor(() => expect(within(sheet).getByRole('switch', { name: /Home network/ })).not.toBeChecked())
    expect(writes()).toEqual([{ url: '/api/account/tunnel/modules/browser', body: { on: true, kill_switch: null, lan: false } }])
    expect(screen.queryByText(/confirm with your passkey/)).toBeNull()
    expect(screen.queryByRole('alertdialog')).toBeNull()
  })
})

describe('the kill switch', () => {
  it('asks before a module’s change ends its sessions (T17), then writes the row whole', async () => {
    const { writes } = card(() => json(tunnel()))
    const sheet = await openSheet()
    await userEvent.click(within(sheet).getByRole('radio', { name: /^Direct/ }))
    const ask = await screen.findByRole('alertdialog')
    expect(ask).toHaveTextContent('End 2 sessions?')
    expect(ask).toHaveTextContent('Alice and Bob')
    expect(writes()).toEqual([])
    await userEvent.click(within(ask).getByRole('button', { name: 'End' }))
    await waitFor(() => expect(writes()).toEqual([{ url: '/api/account/tunnel/modules/browser', body: { on: true, kill_switch: false, lan: false } }]))
  })

  it('does not ask when the value in effect stays: «Block» over a default that blocks', async () => {
    const { writes } = card(() => json(tunnel()))
    const sheet = await openSheet()
    await userEvent.click(within(sheet).getByRole('radio', { name: /^Block/ }))
    await waitFor(() => expect(writes()).toEqual([{ url: '/api/account/tunnel/modules/browser', body: { on: true, kill_switch: true, lan: false } }]))
    expect(screen.queryByRole('alertdialog')).toBeNull()
  })

  it('sends the general settings as the kill switch alone, asking first when sessions follow it', async () => {
    const follows = { effective: { kill_switch: { value: false, source: 'tunnel' as const } }, defaults: { kill_switch: { value: false, source: 'tunnel' as const } } }
    const { writes } = card(() => json(tunnel(follows)))
    await userEvent.click(await screen.findByRole('switch', { name: /Block if it drops/ }))
    const ask = await screen.findByRole('alertdialog')
    expect(ask).toHaveTextContent('End 2 sessions?')
    await userEvent.click(within(ask).getByRole('button', { name: 'End' }))
    await waitFor(() => expect(writes()).toEqual([{ url: '/api/account/tunnel/settings', body: { kill_switch: true } }]))
  })
})

describe('a module’s tick', () => {
  it('asks before turning a module off ends its 2 running sessions, and writes nothing on cancel', async () => {
    const { writes } = card(() => json(tunnel()))
    const row = await screen.findByTestId('tunnel-module-browser')
    await userEvent.click(within(row).getByRole('switch', { name: 'Browser' }))
    const ask = await screen.findByRole('alertdialog')
    expect(ask).toHaveTextContent('End 2 sessions?')
    expect(ask).toHaveTextContent('Alice and Bob')
    await userEvent.click(within(ask).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    expect(writes()).toEqual([])
    await userEvent.click(within(row).getByRole('switch', { name: 'Browser' }))
    await userEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'End' }))
    await waitFor(() => expect(writes()).toEqual([{ url: '/api/account/tunnel/modules/browser', body: { on: false, kill_switch: null, lan: false } }]))
  })

  it('does not ask when no session runs', async () => {
    const { writes } = card(() => json(tunnel({ sessions: [] })))
    const row = await screen.findByTestId('tunnel-module-browser')
    await userEvent.click(within(row).getByRole('switch', { name: 'Browser' }))
    await waitFor(() => expect(writes()).toEqual([{ url: '/api/account/tunnel/modules/browser', body: { on: false, kill_switch: null, lan: false } }]))
    expect(screen.queryByRole('alertdialog')).toBeNull()
  })
})

describe('a module’s tick on', () => {
  it('asks before it ends the 2 sessions running the other way, and writes nothing on cancel', async () => {
    const away = { on: false, sessions: (BROWSER.sessions ?? []).map((x) => ({ ...x, route: null })) }
    const { writes } = card(() => json(tunnel(away)))
    const row = await screen.findByTestId('tunnel-module-browser')
    expect(screen.queryByTestId('tunnel-session-per_alice')).toBeNull()
    await userEvent.click(within(row).getByRole('switch', { name: 'Browser' }))
    const ask = await screen.findByRole('alertdialog')
    expect(ask).toHaveTextContent('End 2 sessions?')
    expect(ask).toHaveTextContent('Alice and Bob')
    await userEvent.click(within(ask).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    expect(writes()).toEqual([])
  })
})

describe('a module’s name', () => {
  afterEach(async () => {
    await i18n.changeLanguage('en')
  })

  it('is its tab’s title in the person’s language: the row, its switch, its sheet and the step-up', async () => {
    await i18n.changeLanguage('ru')
    card((_url, init) => (init?.method === 'PUT' ? json({ error: 'step_up_required', message: 'step up' }, 403) : json(tunnel({ title: { en: 'Browser', ru: 'Браузер' } }))))
    const row = await screen.findByTestId('tunnel-module-browser')
    expect(row).toHaveTextContent('Браузер')
    expect(row).not.toHaveTextContent('Browser')
    expect(within(row).getByRole('switch', { name: 'Браузер' })).toBeInTheDocument()
    await userEvent.click(within(row).getByRole('button', { name: 'Настройки: Браузер' }))
    const sheet = await screen.findByRole('dialog', { name: 'Браузер в туннеле' })
    await userEvent.click(within(sheet).getByRole('switch', { name: /Домашняя сеть/ }))
    expect(await screen.findByText(/домашнюю сеть сервису «Браузер»/)).toBeInTheDocument()
  })
})
