import { configure, dismissToast, i18n, StepUpProvider, toastStore, useAccount, type CardSlotProps, type Member, type Me } from '@devxpro/mcp-gatekeeper-ui'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { HouseHeart } from 'lucide-react'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import { accessValue } from '@/lib/access'
import { qk } from '@/lib/queries'
import type { AccountModule, FHAccount, ModuleAccess } from '@/lib/types'
import accessSheetSource from './AccessSheet.tsx?raw'
import slotsSource from './slots.tsx?raw'
import { ServiceEnd } from './slots'

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })
beforeAll(async () => {
  await i18n.changeLanguage('en')
})
afterEach(() => {
  for (const t of toastStore.getSnapshot()) dismissToast(t.id)
})

// The owner's "Who can use it": the row at the end of a service's card and its sheet, against a hub played by a fake
// fetch. People: Alice (the owner, the viewer), Bob, Dana and Eve (members).

const person = (id: string, name: string, role: 'owner' | 'member', you = false): Member => ({ id, name, role, joined_at: '2026-01-01T00:00:00Z', you })
const members: Member[] = [person('p_alice', 'Alice', 'owner', true), person('p_bob', 'Bob', 'member'), person('p_dana', 'Dana', 'member'), person('p_eve', 'Eve', 'member')]

const diary = (access?: ModuleAccess, over: Partial<AccountModule> = {}): AccountModule => ({
  id: 'diary',
  name: 'Diary',
  description: 'The school diary.',
  enabled: true,
  configured: true,
  healthy: true,
  mcp_url: 'https://hub.example.test/m/diary/mcp',
  ...(access ? { access } : {}),
  ...over,
})

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })
}
const toasts = () => toastStore.getSnapshot().map((t) => t.text)

interface Put {
  url: string
  body: unknown
}

/** What the hub holds: card() puts the account there, an accepted PUT of access changes it. */
let held: FHAccount | undefined

/** hub answers the PUTs of access, in turn (the last answer repeats), and the account; every PUT is kept. */
function hub(...answers: ((body: unknown) => Response)[]) {
  const puts: Put[] = []
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    if (init?.method === 'PUT' && String(input).endsWith('/access')) {
      const body: unknown = JSON.parse(String(init.body))
      puts.push({ url: String(input), body })
      const res = (answers[Math.min(puts.length, answers.length) - 1] ?? ((b) => json(b)))(body)
      const access = (await res.clone().json()) as ModuleAccess
      if (res.ok && held) held = { ...held, modules: (held.modules ?? []).map((m) => ({ ...m, access })) }
      return res
    }
    if (String(input) === '/api/account') return json(held)
    return json({ error: 'not_found', message: 'not found' }, 404)
  })
  return puts
}

/** Card is the end of a service's card as the page draws it: its resource is read from the account in the cache. */
function Card({ owner, bare }: { owner: boolean; bare?: boolean }) {
  const m = useAccount<FHAccount>().data?.modules?.[0]
  if (!m) return null
  const resource = (bare ? { ...m, bare: true, leaving: { id: m.id, name: m.name, hidden: false } } : m) as CardSlotProps['resource']
  return <ServiceEnd resource={resource} owner={owner} />
}

function card(m: AccountModule, { owner = true, bare = false } = {}) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  const you = owner ? 'p_alice' : 'p_bob'
  qc.setQueryData<Me>(qk.me, { person: { id: you, name: owner ? 'Alice' : 'Bob', role: owner ? 'owner' : 'member', superadmin: false }, account: { id: 'acc_1', name: 'Example family' } })
  held = {
    id: 'acc_1',
    name: 'Example family',
    members: members.map((p) => ({ ...p, you: p.id === you })),
    invites: [],
    modules: [m],
  } as FHAccount
  qc.setQueryData<FHAccount>(qk.account, held)
  render(
    <QueryClientProvider client={qc}>
      <MemoryRouter>
        <StepUpProvider>
          <Card owner={owner} bare={bare} />
        </StepUpProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  )
  return qc
}

const row = () => screen.getByRole('button', { name: /^Who can use it/ })
const sheet = () => screen.findByRole('dialog', { name: 'Who can use it' })
const stored = (qc: QueryClient) => qc.getQueryData<FHAccount>(qk.account)?.modules?.[0]?.access

describe('accessValue', () => {
  const t = i18n.t.bind(i18n)
  it.each<[string, ModuleAccess, string]>([
    ['the whole family', { mode: 'all' }, 'Whole family'],
    ['nobody else', { mode: 'selected', people: [] }, 'Only you'],
    ['no list at all', { mode: 'selected' }, 'Only you'],
    ['one person', { mode: 'selected', people: ['p_bob'] }, 'You, Bob'],
    ['two, in the order of the members', { mode: 'selected', people: ['p_dana', 'p_bob'] }, 'You, Bob, Dana'],
    ['three', { mode: 'selected', people: ['p_bob', 'p_dana', 'p_eve'] }, 'You and 3 more'],
    ['a person who is gone', { mode: 'selected', people: ['p_gone', 'p_bob'] }, 'You, Bob'],
    ['only people who are gone', { mode: 'selected', people: ['p_gone'] }, 'Only you'],
  ])('reads %s', (_name, access, words) => {
    expect(accessValue(t, access, members)).toBe(words)
  })

  it('draws a stored name with nothing visible as "Unnamed"', () => {
    const blank = [...members, person('p_blank', '​⁠', 'member')]
    expect(accessValue(t, { mode: 'selected', people: ['p_blank', 'p_bob'] }, blank)).toBe('You, Bob, Unnamed')
  })

  it('says the count in the language of the person, with the number in it', async () => {
    await i18n.changeLanguage('ru')
    try {
      const words = accessValue(i18n.t.bind(i18n), { mode: 'selected', people: ['p_bob', 'p_dana', 'p_eve'] }, members)
      expect(words).toContain('3')
      expect(words).not.toBe('You and 3 more')
      expect(words).toBe(ru['access.value.count_few'].replace('{{count}}', '3'))
    } finally {
      await i18n.changeLanguage('en')
    }
  })
})

describe('the owner’s "Who can use it" row', () => {
  it.each<[string, ModuleAccess, string]>([
    ['the whole family', { mode: 'all' }, 'Whole family'],
    ['nobody else', { mode: 'selected', people: [] }, 'Only you'],
    ['two people', { mode: 'selected', people: ['p_bob', 'p_eve'] }, 'You, Bob, Eve'],
    ['three people', { mode: 'selected', people: ['p_bob', 'p_dana', 'p_eve'] }, 'You and 3 more'],
  ])('shows the value for %s', (_name, access, words) => {
    card(diary(access))
    expect(row()).toHaveTextContent(words)
  })

  it('comes after the switch, and stays while the service is off', () => {
    card(diary({ mode: 'all' }, { enabled: false }))
    const buttons = screen.getAllByRole('switch')
    expect(buttons).toHaveLength(1)
    expect(buttons[0].compareDocumentPosition(row()) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(buttons[0]).not.toBeChecked()
  })

  it('the switch keeps what the hub took, also when the account cannot be read again', async () => {
    card(diary({ mode: 'all' }, { enabled: false }))
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (_, init) => {
      if (init?.method === 'POST') return new Response(null, { status: 204 })
      throw new TypeError('network')
    })
    await userEvent.setup().click(screen.getByRole('switch'))
    await waitFor(() => expect(screen.getByRole('switch')).toBeEnabled())
    expect(screen.getByRole('switch')).toBeChecked()
  })

  it('is not shown to a member, even if a payload carried access', () => {
    card(diary({ mode: 'selected', people: ['p_bob'] }), { owner: false })
    expect(screen.queryByRole('button', { name: /^Who can use it/ })).not.toBeInTheDocument()
  })

  it('is not shown for a module without access (an older hub, or a member’s payload)', () => {
    card(diary())
    expect(screen.queryByRole('button', { name: /^Who can use it/ })).not.toBeInTheDocument()
    expect(screen.getByRole('switch')).toBeInTheDocument()
  })

  it('is not on a bare card', () => {
    card(diary({ mode: 'all' }), { bare: true })
    expect(screen.queryByRole('button', { name: /^Who can use it/ })).not.toBeInTheDocument()
    expect(screen.queryByRole('switch')).not.toBeInTheDocument()
  })
})

describe('the access sheet', () => {
  it('opens on the whole family with no list of people', async () => {
    const user = userEvent.setup()
    card(diary({ mode: 'all' }))
    await user.click(row())
    const dialog = await sheet()
    expect(within(dialog).getByRole('radio', { name: 'Whole family' })).toBeChecked()
    expect(within(dialog).getByRole('radio', { name: 'Selected people' })).not.toBeChecked()
    expect(within(dialog).queryByText('People')).not.toBeInTheDocument()
  })

  it('opens on the chosen people with the owner locked and ticked, and the footnote', async () => {
    const user = userEvent.setup()
    card(diary({ mode: 'selected', people: ['p_bob'] }))
    await user.click(row())
    const dialog = await sheet()
    expect(within(dialog).getByRole('radio', { name: 'Selected people' })).toBeChecked()
    expect(within(dialog).getByText('People')).toBeInTheDocument()
    // The owner: a checkbox that is ticked and disabled, not a button, with its subtitle.
    const owner = within(dialog).getByRole('checkbox', { name: /^Alice/ })
    expect(owner).toHaveAttribute('aria-checked', 'true')
    expect(owner).toHaveAttribute('aria-disabled', 'true')
    expect(owner.tagName).not.toBe('BUTTON')
    expect(owner).not.toHaveAttribute('tabindex')
    expect(owner).toHaveTextContent('Owner · always has access')
    // The others, one tick each.
    expect(within(dialog).getByRole('checkbox', { name: 'Bob' })).toBeChecked()
    expect(within(dialog).getByRole('checkbox', { name: 'Dana' })).not.toBeChecked()
    expect(within(dialog).getByRole('checkbox', { name: 'Eve' })).not.toBeChecked()
    expect(dialog).toHaveTextContent('People you leave out lose their connections to this service at once. Their data in it stays.')
  })

  it('keeps the owner locked: a click on the owner changes nothing', async () => {
    const user = userEvent.setup()
    const puts = hub()
    card(diary({ mode: 'selected', people: [] }))
    await user.click(row())
    const dialog = await sheet()
    await user.click(within(dialog).getByRole('checkbox', { name: /^Alice/ }))
    expect(within(dialog).getByRole('checkbox', { name: /^Alice/ })).toHaveAttribute('aria-checked', 'true')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(puts).toHaveLength(1))
    expect(puts[0].body).toEqual({ mode: 'selected', people: [] })
  })

  it('shows the people when "Selected people" is picked, and hides them again', async () => {
    const user = userEvent.setup()
    card(diary({ mode: 'all' }))
    await user.click(row())
    const dialog = await sheet()
    await user.click(within(dialog).getByRole('radio', { name: 'Selected people' }))
    expect(within(dialog).getByRole('radio', { name: 'Selected people' })).toBeChecked()
    expect(await within(dialog).findByRole('checkbox', { name: 'Bob' })).not.toBeChecked()
    await user.click(within(dialog).getByRole('radio', { name: 'Whole family' }))
    await waitFor(() => expect(within(dialog).queryByRole('checkbox', { name: 'Bob' })).not.toBeInTheDocument())
  })

  it('sends the chosen members only, never the owner, and puts the answer in the account', async () => {
    const user = userEvent.setup()
    const puts = hub()
    const qc = card(diary({ mode: 'all' }))
    await user.click(row())
    const dialog = await sheet()
    await user.click(within(dialog).getByRole('radio', { name: 'Selected people' }))
    await user.click(await within(dialog).findByRole('checkbox', { name: 'Eve' }))
    await user.click(within(dialog).getByRole('checkbox', { name: 'Bob' }))
    await user.click(within(dialog).getByRole('checkbox', { name: 'Eve' })) // ticked and unticked again
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(puts).toHaveLength(1))
    expect(puts[0]).toEqual({ url: '/api/account/modules/diary/access', body: { mode: 'selected', people: ['p_bob'] } })
    await waitFor(() => expect(toasts()).toContain('Saved'))
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Who can use it' })).not.toBeInTheDocument())
    expect(stored(qc)).toEqual({ mode: 'selected', people: ['p_bob'] })
    expect(row()).toHaveTextContent('You, Bob')
  })

  it('sends only the mode for the whole family, without the list kept from before', async () => {
    const user = userEvent.setup()
    const puts = hub()
    const qc = card(diary({ mode: 'selected', people: ['p_bob', 'p_dana'] }))
    await user.click(row())
    const dialog = await sheet()
    await user.click(within(dialog).getByRole('radio', { name: 'Whole family' }))
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(puts).toHaveLength(1))
    expect(puts[0].body).toEqual({ mode: 'all' })
    await waitFor(() => expect(stored(qc)).toEqual({ mode: 'all' }))
    expect(row()).toHaveTextContent('Whole family')
  })

  it('takes the stored answer of the hub, not what was sent', async () => {
    const user = userEvent.setup()
    hub(() => json({ mode: 'selected', people: ['p_dana'] }))
    const qc = card(diary({ mode: 'all' }))
    await user.click(row())
    const dialog = await sheet()
    await user.click(within(dialog).getByRole('radio', { name: 'Selected people' }))
    await user.click(await within(dialog).findByRole('checkbox', { name: 'Bob' }))
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(stored(qc)).toEqual({ mode: 'selected', people: ['p_dana'] }))
  })

  it('asks for step-up in its own words (the retry after the passkey is the Playwright test’s)', async () => {
    const user = userEvent.setup()
    const puts = hub(() => json({ error: 'step_up_required', message: 'confirm it is you' }, 403))
    const qc = card(diary({ mode: 'all' }))
    await user.click(row())
    const dialog = await sheet()
    await user.click(within(dialog).getByRole('radio', { name: 'Selected people' }))
    await user.click(await within(dialog).findByRole('checkbox', { name: 'Bob' }))
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    const confirm = await screen.findByRole('dialog', { name: "Confirm it's you" })
    expect(confirm).toHaveTextContent('To change who can use “Diary”, confirm with your passkey.')
    expect(puts).toHaveLength(1)
    expect(stored(qc)).toEqual({ mode: 'all' })
  })

  it('a cancelled step-up sends nothing more and keeps the sheet', async () => {
    const user = userEvent.setup()
    const puts = hub(() => json({ error: 'step_up_required', message: 'confirm it is you' }, 403))
    const qc = card(diary({ mode: 'all' }))
    await user.click(row())
    const dialog = await sheet()
    await user.click(within(dialog).getByRole('radio', { name: 'Selected people' }))
    await user.click(await within(dialog).findByRole('checkbox', { name: 'Bob' }))
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    const confirm = await screen.findByRole('dialog', { name: "Confirm it's you" })
    await user.click(within(confirm).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByRole('dialog', { name: "Confirm it's you" })).not.toBeInTheDocument())
    expect(puts).toHaveLength(1)
    expect(stored(qc)).toEqual({ mode: 'all' })
    expect(toasts()).toEqual([])
    // The sheet is still there, with the choice made.
    expect(screen.getByRole('dialog', { name: 'Who can use it' })).toBeInTheDocument()
    expect(within(screen.getByRole('dialog', { name: 'Who can use it' })).getByRole('checkbox', { name: 'Bob' })).toBeChecked()
  })

  it.each([
    [400, 'invalid', 'Check what you entered.'],
    [404, 'not_found', undefined],
    [403, 'forbidden', undefined],
    [429, 'rate_limited', undefined],
  ])('says why in a toast when the hub refuses with %s %s, and keeps the sheet', async (status, code, words) => {
    const user = userEvent.setup()
    hub(() => json({ error: code, message: 'refused' }, status))
    const qc = card(diary({ mode: 'all' }))
    await user.click(row())
    const dialog = await sheet()
    await user.click(within(dialog).getByRole('radio', { name: 'Selected people' }))
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(toasts()).toHaveLength(1))
    expect(toasts()[0]).not.toBe('Saved')
    expect(toasts()[0].length).toBeGreaterThan(0)
    if (words) expect(toasts()).toContain(words)
    expect(screen.getByRole('dialog', { name: 'Who can use it' })).toBeInTheDocument()
    expect(stored(qc)).toEqual({ mode: 'all' })
  })
})

// Right-to-left: the row and the sheet are laid out with logical utilities only (start/end), so Arabic mirrors them
// (the Playwright test looks at the result).
const physical = (source: string) =>
  (source.match(/["'`\s](?:(?:-?[mp][lr]|left|right|rounded-[lr]|border-[lr]|scroll-[mp][lr])-[\w[\]./%-]+|text-(?:left|right)|float-(?:left|right))(?=["'`\s])/g) ?? []).map((m) => m.slice(1))

describe('right to left', () => {
  it('the check knows a physical utility when it sees one', () => {
    expect(physical('className="ml-2 text-left px-4 start-0"')).toEqual(['ml-2', 'text-left'])
  })

  it.each([
    ['AccessSheet.tsx', accessSheetSource],
    ['slots.tsx', slotsSource],
  ])('%s uses no physical left/right utilities', (_file, source) => {
    expect(physical(source)).toEqual([])
  })
})
