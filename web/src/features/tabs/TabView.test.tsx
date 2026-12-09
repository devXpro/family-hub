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
  await i18n.changeLanguage('ru')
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
          title: 'Сегодня',
          footer: 'Раз в минуту.',
          rows: [{ id: 'r1', emoji: '🍽️', title: 'Посуда', subtitle: 'Алиса · до 19:00', detail: 'через 2 ч', badge: { text: 'Скоро', tone: 'warning' } }],
        },
        { id: 's2', rows: [{ id: 'r2', title: 'Без заголовка секции' }] },
      ],
    })
    const first = screen.getByRole('region', { name: 'Сегодня' })
    expect(within(first).getByText('Посуда')).toBeInTheDocument()
    expect(within(first).getByText('🍽️')).toBeInTheDocument()
    expect(within(first).getByText('Алиса · до 19:00')).toBeInTheDocument()
    expect(within(first).getByText('через 2 ч')).toBeInTheDocument()
    expect(screen.getByText('Раз в минуту.')).toBeInTheDocument()
    expect(screen.getByRole('region', { name: 'Список' })).toHaveTextContent('Без заголовка секции')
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
            { id: 'link', title: 'Рецепт', url: 'https://example.com/r' },
            { id: 'plain', title: 'Заметка' },
            // The hub refuses these; if one got here anyway it must not be a link.
            { id: 'http', title: 'Небезопасная', url: 'http://example.com' },
            { id: 'js', title: 'Скрипт', url: 'javascript:alert(1)' },
          ],
        },
      ],
    })
    expect(screen.getAllByRole('button')).toHaveLength(1)
    await user.click(screen.getByRole('button', { name: /Рецепт/ }))
    expect(onOpenUrl).toHaveBeenCalledOnce()
    expect(onOpenUrl.mock.calls[0][0]).toMatchObject({ id: 'link', url: 'https://example.com/r' })
  })

  it('puts a «…» beside a row that has actions, and hands the section and the row to the page', async () => {
    const user = userEvent.setup()
    const { onActions } = view({
      version: 1,
      sections: [
        {
          id: 'sec',
          rows: [
            { id: 'with', title: 'С действиями', actions: [{ id: 'a', title: 'Готово' }] },
            { id: 'empty', title: 'Пустой список', actions: [] },
            { id: 'without', title: 'Без' },
          ],
        },
      ],
    })
    expect(screen.getAllByRole('button')).toHaveLength(1)
    await user.click(screen.getByRole('button', { name: 'Действия: С действиями' }))
    expect(onActions).toHaveBeenCalledWith('sec', expect.objectContaining({ id: 'with' }))
  })

  it('skips a section without rows, also one Go sent as null', () => {
    view({ version: 1, sections: [{ id: 'a', title: 'Пустая', rows: [] }, { id: 'b', title: 'Тоже', rows: null }, { id: 'c', title: 'Есть', rows: [{ id: 'r', title: 'Строка' }] }] })
    expect(screen.queryByText('Пустая')).not.toBeInTheDocument()
    expect(screen.queryByText('Тоже')).not.toBeInTheDocument()
    expect(screen.getByText('Есть')).toBeInTheDocument()
  })

  it('shows the module’s empty state when no section has a row', () => {
    view({ version: 1, sections: [{ id: 'a', rows: [] }], empty: { title: 'Дел нет', text: 'Отдыхайте.' } })
    expect(screen.getByRole('heading', { name: 'Дел нет' })).toBeInTheDocument()
    expect(screen.getByText('Отдыхайте.')).toBeInTheDocument()
  })

  it('shows the hub’s own words when the module sent no empty state', () => {
    view({ version: 1, sections: null })
    expect(screen.getByRole('heading', { name: 'Пока ничего нет' })).toBeInTheDocument()
    expect(screen.getByText('Когда сервису будет что показать, это появится здесь.')).toBeInTheDocument()
  })
})
