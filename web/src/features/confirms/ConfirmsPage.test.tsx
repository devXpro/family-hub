import { configure, dismissToast, i18n, Screen, StepUpProvider, Toaster, toastStore } from '@devxpro/mcp-gatekeeper-ui'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { HouseHeart } from 'lucide-react'
import type * as WebAuthn from '@simplewebauthn/browser'
import type { ComponentType } from 'react'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import type { Confirm, ConfirmList } from '@/lib/confirms'
import { confirmsQuery, qk } from '@/lib/queries'
import { ConfirmsPage } from './ConfirmsPage'
import { ConfirmsSection } from './ConfirmsSection'

// The browser's passkey prompt is answered by the test: jsdom has no authenticator.
vi.mock('@simplewebauthn/browser', async (original) => ({
  ...(await original<typeof WebAuthn>()),
  browserSupportsWebAuthn: () => true,
  startAuthentication: vi.fn(async () => ({ id: 'cred', rawId: 'cred', type: 'public-key', response: {}, clientExtensionResults: {} })),
}))

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })
beforeAll(async () => {
  await i18n.changeLanguage('en')
})
afterEach(() => {
  vi.restoreAllMocks()
  for (const t of toastStore.getSnapshot()) dismissToast(t.id)
})

const MIN = 60_000
const at = (ms: number) => new Date(Date.now() + ms).toISOString()

const forWeb: Confirm = {
  id: 'ntf_web',
  module: 'chores',
  module_name: 'Chores',
  title: 'Hand over the chores?',
  lines: ['To: Bob', 'Until: Sunday'],
  code: '4821',
  requires: 'any',
  created_at: at(-30_000),
  expires_at: at(5 * MIN),
  web: true,
}
const forPhone: Confirm = {
  id: 'ntf_phone',
  module: 'vault',
  module_name: 'Vault',
  title: 'Log in to example.com?',
  lines: ['Site: https://login.example.com'],
  code: 'K7QX',
  requires: 'device',
  created_at: at(-20_000),
  expires_at: at(2 * MIN),
  web: false,
  receiver: { name: 'Mac (Agent)', fingerprint: 'YWKM KTLR HZN7 PWC2' },
}

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })
}

/** A hub that holds the confirmations, answers the list from them and every write by `post`. */
function hub(start: Confirm[], post: (id: string, decision: string, n: number) => Response = () => new Response(null, { status: 204 })) {
  let list = start
  const calls: string[] = []
  let posts = 0
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const method = init?.method ?? 'GET'
    const url = String(input)
    calls.push(`${method} ${url}${init?.body ? ` ${String(init.body)}` : ''}`)
    if (method === 'GET' && url === '/api/me/confirms') return json({ confirms: list.length > 0 ? list : null } satisfies ConfirmList)
    const m = /^\/api\/me\/confirms\/([^/]+)$/.exec(url)
    if (method === 'POST' && m) {
      const { decision } = JSON.parse(String(init?.body)) as { decision: string }
      const res = post(m[1], decision, ++posts)
      if (res.status === 204) list = list.filter((c) => c.id !== m[1])
      return res
    }
    if (method === 'POST' && url === '/api/auth/stepup/begin') return json({ options: { publicKey: { challenge: 'c' } } })
    if (method === 'POST' && url === '/api/auth/stepup/finish') return json({ step_up_until: at(5 * MIN) })
    return json({ error: 'not_found', message: 'not found' }, 404)
  })
  return { calls, writes: () => calls.filter((c) => c.startsWith('POST')) }
}

function show(Ui: ComponentType, initial?: Confirm[]) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  if (initial) qc.setQueryData<ConfirmList>(qk.confirms, { confirms: initial })
  render(
    <QueryClientProvider client={qc}>
      <MemoryRouter>
        <StepUpProvider>
          <Ui />
        </StepUpProvider>
        <Toaster />
      </MemoryRouter>
    </QueryClientProvider>,
  )
  return qc
}

const toasts = () => toastStore.getSnapshot().map((t) => t.text)

describe('the list', () => {
  it('shows each question with its service, title, lines, code and when it ends', async () => {
    hub([forWeb, forPhone])
    show(ConfirmsPage)
    const card = await screen.findByRole('region', { name: 'Chores' })
    expect(within(card).getByText('Hand over the chores?')).toBeInTheDocument()
    expect(within(card).getByText('To: Bob')).toBeInTheDocument()
    expect(within(card).getByText('Until: Sunday')).toBeInTheDocument()
    expect(within(card).getByText('4821')).toBeInTheDocument()
    expect(within(card).getByText('It must match the code the service shows you.')).toBeInTheDocument()
    expect(card.textContent).toMatch(/Expires in 5 min/)
    const other = screen.getByRole('region', { name: 'Vault' })
    expect(within(other).getByText('K7QX')).toBeInTheDocument()
    expect(other.textContent).toMatch(/Expires in 2 min/)
  })

  it('names the receiver and its fingerprint', async () => {
    hub([forPhone])
    show(ConfirmsPage)
    const card = await screen.findByRole('region', { name: 'Vault' })
    expect(within(card).getByText('Receiver: Mac (Agent)')).toBeInTheDocument()
    expect(within(card).getByText('Fingerprint: YWKM KTLR HZN7 PWC2')).toBeInTheDocument()
  })

  it('offers Approve only on what the web may approve; the rest says to use the iPhone', async () => {
    hub([forWeb, forPhone])
    show(ConfirmsPage)
    const web = await screen.findByRole('region', { name: 'Chores' })
    expect(within(web).getByRole('button', { name: /^Approve/ })).toBeInTheDocument()
    expect(within(web).getByRole('button', { name: /^Deny/ })).toBeInTheDocument()
    expect(within(web).queryByText('Approve on your iPhone in the Family Hub app.')).toBeNull()
    const phone = screen.getByRole('region', { name: 'Vault' })
    expect(within(phone).queryByRole('button', { name: /^Approve/ })).toBeNull()
    expect(within(phone).getByText('Approve on your iPhone in the Family Hub app.')).toBeInTheDocument()
    expect(within(phone).getByRole('button', { name: /^Deny/ })).toBeInTheDocument()
  })

  it('a pairing (a trust confirmation) is the iPhone’s, with the receiver it pairs; the web may only deny it', async () => {
    const pairing: Confirm = {
      ...forPhone,
      id: 'ntf_pair',
      title: 'Pair macbook-pro?',
      lines: ['Code: YWKM KTLR HZN7 PWC2', 'For: Paseo'],
      code: 'YWKM',
      receiver: { name: 'macbook-pro', fingerprint: 'YWKM KTLR HZN7 PWC2' },
    }
    hub([pairing])
    show(ConfirmsPage)
    const card = await screen.findByRole('region', { name: 'Vault' })
    expect(within(card).getByText('Pair macbook-pro?')).toBeInTheDocument()
    expect(within(card).getByText('Receiver: macbook-pro')).toBeInTheDocument()
    expect(within(card).getByText('Fingerprint: YWKM KTLR HZN7 PWC2')).toBeInTheDocument()
    expect(within(card).queryByRole('button', { name: /^Approve/ })).toBeNull()
    expect(within(card).getByText('Approve on your iPhone in the Family Hub app.')).toBeInTheDocument()
    expect(within(card).getByRole('button', { name: /^Deny/ })).toBeInTheDocument()
  })

  it('never offers Approve for a device confirmation, even when the hub says web', async () => {
    hub([{ ...forPhone, web: true }])
    show(ConfirmsPage)
    const card = await screen.findByRole('region', { name: 'Vault' })
    expect(within(card).queryByRole('button', { name: /^Approve/ })).toBeNull()
  })

  it('hides a question that has run out and says so when none is left', async () => {
    hub([{ ...forWeb, expires_at: at(-1000) }])
    show(ConfirmsPage)
    expect(await screen.findByText('Nothing to confirm')).toBeInTheDocument()
    expect(screen.queryByText('Hand over the chores?')).toBeNull()
  })

  it('shows an empty state for no confirmations (the hub sends null)', async () => {
    hub([])
    show(ConfirmsPage)
    expect(await screen.findByText('Nothing to confirm')).toBeInTheDocument()
  })

  it('shows a retry when the hub does not answer', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(json({ error: 'internal', message: 'boom' }, 500))
    show(ConfirmsPage)
    expect(await screen.findByRole('button', { name: /try again|retry/i })).toBeInTheDocument()
  })
})

describe('deny', () => {
  it('goes straight to the hub, without a passkey, and the question leaves the list', async () => {
    const user = userEvent.setup()
    const h = hub([forWeb, forPhone])
    show(ConfirmsPage)
    const card = await screen.findByRole('region', { name: 'Vault' })
    await user.click(within(card).getByRole('button', { name: /^Deny/ }))
    await waitFor(() => expect(screen.queryByRole('region', { name: 'Vault' })).toBeNull())
    expect(h.writes()).toEqual(['POST /api/me/confirms/ntf_phone {"decision":"denied"}'])
    expect(toasts()).toContain('Denied')
    expect(screen.getByRole('region', { name: 'Chores' })).toBeInTheDocument()
  })

  it('the question leaves the list also when the list cannot be read again', async () => {
    const user = userEvent.setup()
    hub([forWeb, forPhone])
    show(() => <Screen handle={{ page: 'confirms', depth: 1, reads: () => [confirmsQuery] }}><ConfirmsPage /></Screen>)
    const card = await screen.findByRole('region', { name: 'Vault' })
    const good = vi.mocked(globalThis.fetch).getMockImplementation()
    vi.spyOn(globalThis, 'fetch').mockImplementation((input, init) => (init?.method === 'POST' && good ? good(input, init) : Promise.reject(new TypeError('network'))))
    await user.click(within(card).getByRole('button', { name: /^Deny/ }))
    await waitFor(() => expect(screen.queryByRole('region', { name: 'Vault' })).toBeNull())
    expect(screen.getByRole('region', { name: 'Chores' })).toBeInTheDocument()
  })

  it('an answer that came first (409) says so and reads the list again', async () => {
    const user = userEvent.setup()
    const h = hub([forWeb], () => json({ error: 'decided', message: 'already decided', state: 'approved' }, 409))
    show(ConfirmsPage)
    await user.click(await screen.findByRole('button', { name: /^Deny/ }))
    await waitFor(() => expect(toasts()).toContain('This was already answered.'))
    await waitFor(() => expect(h.calls.filter((c) => c === 'GET /api/me/confirms').length).toBeGreaterThan(1))
  })

  it('a question that ended (410) says so', async () => {
    const user = userEvent.setup()
    hub([forWeb], () => json({ error: 'expired', message: 'expired' }, 410))
    show(ConfirmsPage)
    await user.click(await screen.findByRole('button', { name: /^Deny/ }))
    await waitFor(() => expect(toasts()).toContain('This request has expired.'))
  })
})

describe('approve', () => {
  it('asks for the passkey only when the hub says so, then sends the same answer again', async () => {
    const user = userEvent.setup()
    const h = hub([forWeb], (_id, _d, n) => (n === 1 ? json({ error: 'step_up_required', message: 'confirm it is you' }, 403) : new Response(null, { status: 204 })))
    show(ConfirmsPage)
    await user.click(await screen.findByRole('button', { name: /^Approve/ }))
    const dialog = await screen.findByRole('dialog', { name: "Confirm it's you" })
    expect(dialog).toHaveTextContent('To approve a request from Chores, confirm with your passkey.')
    await user.click(within(dialog).getByRole('button', { name: 'Confirm' }))
    await waitFor(() => expect(toasts()).toContain('Approved'))
    expect(h.writes()).toEqual([
      'POST /api/me/confirms/ntf_web {"decision":"approved"}',
      'POST /api/auth/stepup/begin {}',
      expect.stringMatching(/^POST \/api\/auth\/stepup\/finish /),
      'POST /api/me/confirms/ntf_web {"decision":"approved"}',
    ])
    await waitFor(() => expect(screen.queryByRole('region', { name: 'Chores' })).toBeNull())
  })

  it('with a fresh passkey there is no sheet', async () => {
    const user = userEvent.setup()
    const h = hub([forWeb])
    show(ConfirmsPage)
    await user.click(await screen.findByRole('button', { name: /^Approve/ }))
    await waitFor(() => expect(toasts()).toContain('Approved'))
    expect(h.writes()).toEqual(['POST /api/me/confirms/ntf_web {"decision":"approved"}'])
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('a cancelled passkey sends nothing more and keeps the question', async () => {
    const user = userEvent.setup()
    const h = hub([forWeb], () => json({ error: 'step_up_required', message: 'confirm it is you' }, 403))
    show(ConfirmsPage)
    await user.click(await screen.findByRole('button', { name: /^Approve/ }))
    const dialog = await screen.findByRole('dialog', { name: "Confirm it's you" })
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(h.writes()).toEqual(['POST /api/me/confirms/ntf_web {"decision":"approved"}'])
    expect(screen.getByRole('region', { name: 'Chores' })).toBeInTheDocument()
    expect(toasts()).not.toContain('Approved')
  })

  it('a hub that wants the phone (403 device_required) says so', async () => {
    const user = userEvent.setup()
    hub([forWeb], () => json({ error: 'device_required', message: 'approve on the phone' }, 403))
    show(ConfirmsPage)
    await user.click(await screen.findByRole('button', { name: /^Approve/ }))
    await waitFor(() => expect(toasts()).toContain('Approve on your iPhone in the Family Hub app.'))
  })
})

describe('the entry on "Family"', () => {
  it('is a row with the number of open questions', async () => {
    hub([forWeb, forPhone])
    show(ConfirmsSection)
    const row = await screen.findByRole('link', { name: /Confirmations/ })
    expect(row).toHaveAttribute('href', '/account/confirmations')
    expect(row).toHaveTextContent('2')
  })

  it('is not there without an open question', async () => {
    const h = hub([])
    show(ConfirmsSection)
    await waitFor(() => expect(h.calls).toContain('GET /api/me/confirms'))
    expect(screen.queryByRole('link')).toBeNull()
  })

  it('is not there on a hub that has no such route (404)', async () => {
    const fetch = vi.spyOn(globalThis, 'fetch').mockResolvedValue(json({ error: 'not_found', message: 'not found' }, 404))
    show(ConfirmsSection)
    await waitFor(() => expect(fetch).toHaveBeenCalled())
    expect(screen.queryByRole('link')).toBeNull()
  })

  it('does not count a question that has run out', async () => {
    const h = hub([{ ...forWeb, expires_at: at(-5000) }])
    show(ConfirmsSection)
    await waitFor(() => expect(h.calls).toContain('GET /api/me/confirms'))
    expect(screen.queryByRole('link', { name: /Confirmations/ })).toBeNull()
  })
})
