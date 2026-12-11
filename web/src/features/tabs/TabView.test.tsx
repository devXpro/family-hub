import { configure, i18n } from '@devxpro/mcp-gatekeeper-ui'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { HouseHeart } from 'lucide-react'
import { MemoryRouter } from 'react-router'
import { beforeAll, describe, expect, it, vi } from 'vitest'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import type { TabDocument } from '@/lib/tabs'
import { TabView } from './TabView'

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })
beforeAll(async () => {
  await i18n.changeLanguage('en')
})

function view(doc: TabDocument) {
  const onOpenUrl = vi.fn()
  const onActions = vi.fn()
  const { container } = render(
    <MemoryRouter>
      <TabView doc={doc} onOpenUrl={onOpenUrl} onActions={onActions} />
    </MemoryRouter>,
  )
  return { container, onOpenUrl, onActions }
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
    expect(within(first).getByText('Alice · by 7 pm')).toBeInTheDocument()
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
