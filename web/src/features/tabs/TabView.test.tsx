import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { configure, i18n } from '@devxpro/mcp-gatekeeper-ui'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { HouseHeart } from 'lucide-react'
import { MemoryRouter } from 'react-router'
import { beforeAll, describe, expect, it, vi } from 'vitest'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import type { TabDocument } from '@/lib/tabs'
import type { TabPerson } from '@/lib/tabs'
import { TabView, type TabViewProps } from './TabView'

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })
beforeAll(async () => {
  await i18n.changeLanguage('en')
})

function view(doc: TabDocument, pageTo?: TabViewProps['pageTo']) {
  const onOpenUrl = vi.fn()
  const onActions = vi.fn()
  const onTap = vi.fn()
  const { container } = render(
    <QueryClientProvider client={new QueryClient()}><MemoryRouter>
      <TabView doc={doc} onOpenUrl={onOpenUrl} onActions={onActions} onTap={onTap} pageTo={pageTo} sectionTo={(s) => `/tab/x/section/${s}`} />
    </MemoryRouter></QueryClientProvider>,
  )
  return { container, onOpenUrl, onActions, onTap }
}

describe('the document renderer', () => {
  it('draws sections with their header and footer, and rows with every part', () => {
    view({
      version: 1,
      sections: [
        {
          id: 's1',
          title: 'Today',
          footer: 'Once a minute.',
          rows: [{ id: 'r1', emoji: '🍽️', title: 'Dishes', subtitle: 'Alice · by 7 pm', detail: 'in 2 h', badge: { text: 'Soon', tone: 'warning' } }],
        },
        { id: 's2', rows: [{ id: 'r2', title: 'A section without a title' }] },
      ],
    })
    const first = screen.getByRole('region', { name: 'Today' })
    expect(within(first).getByText('Dishes')).toBeInTheDocument()
    expect(within(first).getByText('🍽️')).toBeInTheDocument()
    // The subtitle's parts are parts of the meta line: its «·» are drawn by CSS, never at a line's start (R3).
    expect(within(first).getByText('Alice')).toBeInTheDocument()
    expect(within(first).getByText('by 7 pm')).toBeInTheDocument()
    expect(within(first).getByText('in 2 h')).toBeInTheDocument()
    expect(screen.getByText('Once a minute.')).toBeInTheDocument()
    expect(screen.getByRole('region', { name: 'List' })).toHaveTextContent('A section without a title')
  })

  it.each([
    ['neutral', 'bg-fill'],
    ['accent', 'bg-accent-tint'],
    ['success', 'text-success-text'],
    ['warning', 'text-warning-text'],
    ['danger', 'text-danger-text'],
    [undefined, 'bg-fill'],
  ] as const)('colours a %s badge', (tone, cls) => {
    view({ version: 1, sections: [{ id: 's', rows: [{ id: 'r', title: 'Row', badge: { text: 'Label', tone } }] }] })
    expect(screen.getByText('Label').className).toContain(cls)
  })

  it('draws every string as text: markup in a module’s words is shown as it is, never parsed', () => {
    const { container } = view({
      version: 1,
      title: '<h1>big</h1>',
      sections: [
        {
          id: 's',
          title: '<u>Section</u>',
          footer: '<a href="https://example.com">footer</a>',
          rows: [{ id: 'r', title: '<b>Bold?</b> <script>alert(1)</script>', subtitle: '<img src=x onerror=alert(1)>', detail: '<i>d</i>', badge: { text: '<em>b</em>' } }],
        },
      ],
    })
    expect(screen.getByText('<u>Section</u>')).toBeInTheDocument()
    expect(screen.getByText('<b>Bold?</b> <script>alert(1)</script>', { exact: false })).toBeInTheDocument()
    expect(screen.getByText('<img src=x onerror=alert(1)>')).toBeInTheDocument()
    expect(screen.getByText('<a href="https://example.com">footer</a>')).toBeInTheDocument()
    expect(container.querySelector('img, script, b, u, a, i, em')).toBeNull()
  })

  it('makes a row with an https URL a button that asks the page, and a row without one plain', async () => {
    const user = userEvent.setup()
    const { onOpenUrl } = view({
      version: 1,
      sections: [
        {
          id: 's',
          rows: [
            { id: 'link', title: 'Recipe', url: 'https://example.com/r' },
            { id: 'plain', title: 'Note' },
            // The hub refuses these; if one got here anyway it must not be a link.
            { id: 'http', title: 'Insecure', url: 'http://example.com' },
            { id: 'js', title: 'Script', url: 'javascript:alert(1)' },
          ],
        },
      ],
    })
    expect(screen.getAllByRole('button')).toHaveLength(1)
    await user.click(screen.getByRole('button', { name: /Recipe/ }))
    expect(onOpenUrl).toHaveBeenCalledOnce()
    expect(onOpenUrl.mock.calls[0][0]).toMatchObject({ id: 'link', url: 'https://example.com/r' })
  })

  it('puts a "…" beside a row that has actions, and hands the section and the row to the page', async () => {
    const user = userEvent.setup()
    const { onActions } = view({
      version: 1,
      sections: [
        {
          id: 'sec',
          rows: [
            { id: 'with', title: 'With actions', actions: [{ id: 'a', title: 'Done' }] },
            { id: 'empty', title: 'Empty list', actions: [] },
            { id: 'without', title: 'Without' },
          ],
        },
      ],
    })
    expect(screen.getAllByRole('button')).toHaveLength(1)
    await user.click(screen.getByRole('button', { name: 'Actions for With actions' }))
    expect(onActions).toHaveBeenCalledWith('sec', expect.objectContaining({ id: 'with' }))
  })

  it('skips a section without rows, also one Go sent as null', () => {
    view({ version: 1, sections: [{ id: 'a', title: 'Empty', rows: [] }, { id: 'b', title: 'Also', rows: null }, { id: 'c', title: 'Present', rows: [{ id: 'r', title: 'Row' }] }] })
    expect(screen.queryByText('Empty')).not.toBeInTheDocument()
    expect(screen.queryByText('Also')).not.toBeInTheDocument()
    expect(screen.getByText('Present')).toBeInTheDocument()
  })

  it('shows the module’s empty state when no section has a row', () => {
    view({ version: 1, sections: [{ id: 'a', rows: [] }], empty: { title: 'No chores', text: 'Enjoy the rest.' } })
    expect(screen.getByRole('heading', { name: 'No chores' })).toBeInTheDocument()
    expect(screen.getByText('Enjoy the rest.')).toBeInTheDocument()
  })

  it('shows the hub’s own words when the module sent no empty state', () => {
    view({ version: 1, sections: null })
    expect(screen.getByRole('heading', { name: 'Nothing here yet' })).toBeInTheDocument()
    expect(screen.getByText('When the service has something to show, it will appear here.')).toBeInTheDocument()
  })
})

const ALICE: TabPerson = { id: 'alice', name: 'Alice', me: true }
const BELLA: TabPerson = { id: 'bella', name: 'Bella' }
const CARLOS: TabPerson = { id: 'carlos', name: 'Carlos' }
const DANA: TabPerson = { id: 'dana', name: 'Dana' }

describe('the A3 row', () => {
  it('draws the title, then the meta line: detail, subtitle after a dot, badge, people', () => {
    view({
      version: 1,
      sections: [{ id: 's', rows: [{ id: 'r', emoji: '🔧', title: 'Check the reply', detail: '09:00', subtitle: 'Mon, 14 Dec', badge: { text: 'snoozed', tone: 'warning' }, people: [ALICE] }] }],
    })
    const row = screen.getByText('Check the reply').closest('.fh-row') as HTMLElement
    // The «·» between the parts is the part's ::before (R3), so it is no text.
    expect(row.textContent).toBe('🔧Check the reply09:00Mon, 14 Decsnoozed' + 'AAlice')
    // The detail is medium and tabular in the secondary colour; the badge is a full capsule.
    expect(within(row).getByText('09:00').className).toContain('font-medium')
    expect(within(row).getByText('09:00').className).toContain('tabular-nums')
    expect(within(row).getByText('snoozed').className).toContain('rounded-full')
  })

  it('clamps a long title to two lines', () => {
    view({ version: 1, sections: [{ id: 's', rows: [{ id: 'r', title: 'A very long title '.repeat(20) }] }] })
    expect(screen.getByText(/A very long title/).className).toContain('line-clamp-2')
  })

  it('shows the emoji column when any row of the section has an emoji, so titles line up', () => {
    const { container } = view({
      version: 1,
      sections: [
        { id: 'a', title: 'With', rows: [{ id: 'r1', emoji: '🍽️', title: 'One' }, { id: 'r2', title: 'Two' }] },
        { id: 'b', title: 'Without', rows: [{ id: 'r3', title: 'Three' }] },
      ],
    })
    const rows = container.querySelectorAll<HTMLElement>('.fh-row')
    // 20 px padding + the 42 px emoji tile + 12 px; a section with nothing leading starts at the padding.
    expect(rows[0].className).toContain('--row-inset:74px')
    expect(rows[1].className).toContain('--row-inset:74px')
    expect(rows[1].querySelector('.w-\\[42px\\]')).not.toBeNull()
    expect(rows[2].className).toContain('--row-inset:20px')
    expect(rows[2].querySelector('.w-\\[42px\\]')).toBeNull()
  })

  it('draws one or two people as named chips with their colour, three and more as stacked circles and a count', () => {
    const { container } = view({
      version: 1,
      sections: [
        {
          id: 's',
          rows: [
            { id: 'one', title: 'One', people: [ALICE] },
            { id: 'two', title: 'Two', people: [BELLA, ALICE] },
            { id: 'many', title: 'Many', people: [ALICE, BELLA, CARLOS, DANA] },
          ],
        },
      ],
    })
    const [one, two, many] = Array.from(container.querySelectorAll<HTMLElement>('.fh-row'))
    expect(within(one).getByText('Alice')).toBeInTheDocument()
    // The viewer comes first.
    expect(Array.from(two.querySelectorAll('[data-person-circle]')).map((c) => c.getAttribute('data-person-circle'))).toEqual(['alice', 'bella'])
    expect(within(two).getByText('Bella')).toBeInTheDocument()
    expect(many.querySelectorAll('[data-person-circle]')).toHaveLength(4)
    expect(within(many).getByText('4 people')).toBeInTheDocument()
    expect(within(many).queryByText('Alice')).toBeNull()
    // alice → palette index 7 (brown), bella → 3 (pink): the circle carries both themes' colours.
    const alice = one.querySelector<HTMLElement>('[data-person-circle="alice"]')
    expect(alice?.style.getPropertyValue('--person-light')).toBe('#A2845E')
    expect(alice?.style.getPropertyValue('--person-dark')).toBe('#AC8E68')
    expect(alice?.textContent).toBe('A')
  })

  it('a row with a page is a link to it, with no "…" even when it has actions', async () => {
    const { onActions } = view(
      { version: 1, sections: [{ id: 'sec', rows: [{ id: 'r', title: 'Paged', page: true, actions: [{ id: 'a', title: 'Done' }] }] }] },
      (section, row) => `/tab/chores/${section}/${row.id}`,
    )
    expect(screen.getByRole('link', { name: /Paged/ })).toHaveAttribute('href', '/tab/chores/sec/r')
    expect(screen.queryByRole('button')).toBeNull()
    expect(onActions).not.toHaveBeenCalled()
  })

  it('a row with a page and a URL opens the page, not the link', () => {
    view({ version: 1, sections: [{ id: 'sec', rows: [{ id: 'r', title: 'Both', page: true, url: 'https://example.com/x' }] }] }, () => '/p')
    expect(screen.getByRole('link', { name: /Both/ })).toBeInTheDocument()
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('without a page route a row that claims a page is a plain row', () => {
    view({ version: 1, sections: [{ id: 'sec', rows: [{ id: 'r', title: 'Paged', page: true }] }] })
    expect(screen.queryByRole('link')).toBeNull()
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('opens the actions with the context menu (long press) of a row, with a page or not', async () => {
    const user = userEvent.setup()
    const { onActions } = view(
      { version: 1, sections: [{ id: 'sec', rows: [{ id: 'r', title: 'Paged', page: true, actions: [{ id: 'a', title: 'Done' }] }, { id: 'n', title: 'Nothing' }] }] },
      () => '/p',
    )
    await user.pointer({ keys: '[MouseRight]', target: screen.getByText('Nothing') })
    expect(onActions).not.toHaveBeenCalled()
    await user.pointer({ keys: '[MouseRight]', target: screen.getByText('Paged') })
    expect(onActions).toHaveBeenCalledWith('sec', expect.objectContaining({ id: 'r' }))
  })

  it('the quiet "…" is there for a row with actions and no page', () => {
    view({ version: 1, sections: [{ id: 'sec', rows: [{ id: 'r', title: 'Milk', actions: [{ id: 'a', title: 'Done' }] }] }] })
    expect(screen.getByRole('button', { name: 'Actions for Milk' }).className).toContain('text-label-2')
  })
})

describe('the polish round', () => {
  it('draws a monogram tile tinted with its colour, upper-cased, and an object symbol on the neutral tile', () => {
    const { container } = view({
      version: 1,
      sections: [
        {
          id: 's',
          rows: [
            { id: 'a', title: 'Mail', lead: { monogram: 'm', key: 'alice' } },
            { id: 'b', title: 'Laptop', lead: { symbol: 'laptop' } },
          ],
        },
      ],
    })
    const mono = container.querySelector('[data-lead="monogram"]') as HTMLElement
    expect(mono).toHaveTextContent('M')
    expect(mono.className).toContain('size-[30px]')
    expect(mono.className).toContain('var(--person-light)_16%')
    expect(mono.className).toContain('var(--person-dark)_22%')
    // alice hashes to brown: the key's colour, not a person's.
    expect(mono.style.getPropertyValue('--person-light')).toBe('#A2845E')
    const sym = container.querySelector('[data-lead="symbol"]') as HTMLElement
    expect(sym.className).toContain('bg-fill')
    expect(sym.className).toContain('text-label-2')
    // The titles line up: a 30 px column and the separator after it.
    expect(container.querySelector('.fh-row')?.className).toContain('--row-inset:62px')
  })

  it('draws a status symbol bare, with no tile, in its tone', () => {
    const { container } = view({ version: 1, sections: [{ id: 's', rows: [{ id: 'a', title: 'Signed in', lead: { symbol: 'done', tone: 'success' } }] }] })
    const status = container.querySelector('[data-lead="status"]') as HTMLElement
    expect(status.className).toContain('text-success')
    expect(status.className).not.toContain('bg-fill')
    expect(container.querySelector('[data-lead="symbol"]')).toBeNull()
  })

  it('draws the emoji when the lead is one this app does not know', () => {
    view({ version: 1, sections: [{ id: 's', rows: [{ id: 'a', title: 'Old', emoji: '🍽️', lead: { symbol: 'from-the-future' } }] }] })
    expect(screen.getByText('🍽️')).toBeInTheDocument()
  })

  it('previews the first rows, then «Show all (N)» opens the section page; fewer rows than that show all of them', () => {
    const rows = (n: number) => Array.from({ length: n }, (_, i) => ({ id: `r${i}`, title: `Login ${i}` }))
    view({ version: 1, sections: [{ id: 'logins', title: 'Logins', preview: 3, rows: rows(8) }, { id: 'few', title: 'Few', preview: 3, rows: rows(4) }] })
    const logins = screen.getByRole('region', { name: 'Logins' })
    expect(within(logins).getAllByText(/^Login /)).toHaveLength(3)
    const all = within(logins).getByRole('link', { name: 'Show all (8)' })
    expect(all).toHaveAttribute('href', '/tab/x/section/logins')
    expect(all.className).toContain('min-h-[52px]')
    const few = screen.getByRole('region', { name: 'Few' })
    expect(within(few).getAllByText(/^Login /)).toHaveLength(4)
    expect(within(few).queryByRole('link')).toBeNull()
  })

  it('runs the tap action on a tap, with no "…" when it is the row’s only action', async () => {
    const user = userEvent.setup()
    const { onTap, onActions } = view({
      version: 1,
      sections: [{ id: 's', rows: [{ id: 'r', title: 'Connect', tap: 'go', lead: { symbol: 'link', tone: 'accent' }, actions: [{ id: 'go', title: 'Connect' }] }] }],
    })
    expect(screen.queryByRole('button', { name: /^Actions for/ })).toBeNull()
    // An action row: its title is in the accent colour.
    expect(screen.getByText('Connect', { selector: 'span.line-clamp-2' }).className).toContain('text-accent-text')
    await user.click(screen.getByRole('button', { name: /Connect/ }))
    expect(onTap).toHaveBeenCalledWith('s', expect.objectContaining({ id: 'r' }), expect.objectContaining({ id: 'go' }))
    expect(onActions).not.toHaveBeenCalled()
  })

  it('keeps the "…" for a row whose tap is one of several actions, and the tap still runs', async () => {
    const user = userEvent.setup()
    const { onTap } = view({
      version: 1,
      sections: [{ id: 's', rows: [{ id: 'r', title: 'Task', tap: 'go', actions: [{ id: 'go', title: 'Go' }, { id: 'x', title: 'X' }] }] }],
    })
    expect(screen.getByRole('button', { name: 'Actions for Task' })).toBeInTheDocument()
    await user.click(screen.getByText('Task'))
    expect(onTap).toHaveBeenCalledOnce()
  })

  it('opens the menu on a tap anywhere on a row with actions, and the "…" does the same once', async () => {
    const user = userEvent.setup()
    const { onActions } = view({ version: 1, sections: [{ id: 's', rows: [{ id: 'r', title: 'Milk', subtitle: 'at the shop', actions: [{ id: 'a', title: 'Done' }] }] }] })
    await user.click(screen.getByText('at the shop'))
    expect(onActions).toHaveBeenCalledTimes(1)
    await user.click(screen.getByRole('button', { name: 'Actions for Milk' }))
    expect(onActions).toHaveBeenCalledTimes(2)
  })

  it('draws people as pills with the hub’s colour, and falls back to the id’s', () => {
    const { container } = view({
      version: 1,
      sections: [{ id: 's', rows: [{ id: 'r', title: 'Task', detail: '09:00', people: [{ id: 'alice', name: 'Alice', color: 1 }, { id: 'bella', name: 'Bella' }] }] }],
    })
    const circles = container.querySelectorAll<HTMLElement>('[data-person-circle]')
    // Alice: the hub says purple; Bella: no colour, her id hashes to pink.
    expect(circles[0].style.getPropertyValue('--person-light')).toBe('#AF52DE')
    expect(circles[0].style.getPropertyValue('--person-dark-solid')).toBe('#7F57AD')
    expect(circles[1].style.getPropertyValue('--person-light')).toBe('#FF2D55')
    // Light mode `light`, dark mode `dark_solid`, a white initial.
    expect(circles[0].className).toContain('bg-[var(--person-light)]')
    expect(circles[0].className).toContain('dark:bg-[var(--person-dark-solid)]')
    expect(circles[0].className).toContain('text-white')
    // The meta row is 24 px tall and 12 px under the title.
    const meta = screen.getByTestId('people-chips').parentElement as HTMLElement
    expect(meta.className).toContain('mt-3')
    expect(meta.className).toContain('min-h-6')
  })
})
