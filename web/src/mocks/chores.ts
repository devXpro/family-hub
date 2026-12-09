// The mock "chores" module's tab: a document with every feature of CONTRACT.md "Tabs", in Russian or English as the
// request's `lang` asks (any other language gets English, as a module that knows two would), and the actions of its
// rows. What the people did lives in MChores, so the document follows the actions across page loads.

import type { TabAction, TabActionResult, TabDocument, TabRow, TabSection } from '@/lib/tabs'
import type { MChores } from './data'

interface Words {
  ru: string
  en: string
}
const w = (lang: string, x: Words) => (lang === 'ru' ? x.ru : x.en)

/** A row as the module keeps it, before the people's actions are applied. */
function rows(c: MChores, lang: string): { today: TabRow[]; ideas: TabRow[] } {
  const L = (ru: string, en: string) => w(lang, { ru, en })
  const done = (id: string) => c.done.includes(id)
  const act = (id: string, title: Words, extra: Partial<TabAction> = {}): TabAction => ({
    id,
    title: w(lang, title),
    ...extra,
  })
  const today: TabRow[] = [
    {
      id: 'dishes',
      emoji: '🍽️',
      title: L('Посуда', 'Dishes'),
      subtitle: L('Алиса · до 19:00', 'Alice · by 7 pm'),
      detail: c.later.includes('dishes') ? L('завтра', 'tomorrow') : L('через 2 ч', 'in 2 h'),
      badge: done('dishes') ? { text: L('Готово', 'Done'), tone: 'success' } : { text: L('Скоро', 'Soon'), tone: 'warning' },
      actions: done('dishes')
        ? []
        : [
            act('done', { ru: 'Готово', en: 'Done' }),
            act('later', { ru: 'На завтра', en: 'Tomorrow' }),
            act('delete', { ru: 'Удалить', en: 'Delete' }, { style: 'destructive', confirm: L('Удалить «Посуда» из списка?', 'Delete "Dishes" from the list?') }),
          ],
    },
    {
      id: 'trash',
      emoji: '🗑️',
      title: L('Вынести мусор', 'Take out the trash'),
      subtitle: L('Боб', 'Bob'),
      detail: L('вчера', 'yesterday'),
      badge: done('trash') ? { text: L('Готово', 'Done'), tone: 'success' } : { text: L('Просрочено', 'Overdue'), tone: 'danger' },
      actions: done('trash') ? [] : [act('done', { ru: 'Готово', en: 'Done' }), act('handover', { ru: 'Передать', en: 'Hand over' })],
    },
    {
      id: 'plants',
      emoji: '🪴',
      title: L('Полить цветы', 'Water the plants'),
      badge: { text: L('Готово', 'Done'), tone: 'success' },
    },
    {
      id: 'milk',
      title: L('Купить молоко', 'Buy milk'),
      detail: L('в магазине', 'at the shop'),
      badge: { text: L('Заметка', 'Note'), tone: 'neutral' },
    },
  ]
  const ideas: TabRow[] = [
    {
      id: 'recipe',
      emoji: '🥞',
      title: L('Блины на завтрак', 'Pancakes for breakfast'),
      subtitle: L('Рецепт на сайте', 'The recipe is on a website'),
      badge: { text: L('Новое', 'New'), tone: 'accent' },
      url: 'https://example.com/recipes/pancakes',
    },
    {
      id: 'html',
      emoji: '📝',
      title: '<b>Bold?</b> & <script>alert(1)</script>',
      subtitle: '<img src=x onerror=alert(1)> is only text here',
    },
  ]
  const live = (r: TabRow) => !c.gone.includes(r.id)
  return { today: today.filter(live), ideas: ideas.filter(live) }
}

/** choresDocument is the module's document for a person who reads `lang`. */
export function choresDocument(c: MChores, lang: string): TabDocument {
  const { today, ideas } = rows(c, lang)
  const sections: TabSection[] = [
    { id: 'today', title: w(lang, { ru: 'Сегодня', en: 'Today' }), footer: w(lang, { ru: 'Список обновляется раз в минуту.', en: 'The list updates every minute.' }), rows: today },
    { id: 'ideas', title: w(lang, { ru: 'Идеи', en: 'Ideas' }), rows: ideas },
  ]
  return {
    version: 1,
    title: w(lang, { ru: 'Дела на неделю', en: 'Chores this week' }),
    sections,
    empty: { title: w(lang, { ru: 'Дел нет', en: 'No chores' }), text: w(lang, { ru: 'Отдыхайте.', en: 'Enjoy the rest.' }) },
    refresh_after: 60,
  }
}

/**
 * choresAction runs an action of a row: `done` and `delete` answer with the new document and a toast, `later` with a
 * toast only (the hub loads the tab again), `handover` is refused with a sentence of the module's own.
 */
export function choresAction(c: MChores, lang: string, section: string, row: string, action: string): { result?: TabActionResult; refused?: string } {
  const doc = choresDocument(c, lang)
  const found = doc.sections?.find((s) => s.id === section)?.rows?.find((r) => r.id === row)
  const exists = found?.actions?.some((a) => a.id === action)
  if (!found || !exists) return { refused: w(lang, { ru: 'Этого уже нет в списке.', en: 'That is no longer in the list.' }) }
  switch (action) {
    case 'done':
      c.done.push(row)
      return { result: { document: choresDocument(c, lang), toast: w(lang, { ru: 'Отмечено', en: 'Marked done' }) } }
    case 'delete':
      c.gone.push(row)
      return { result: { document: choresDocument(c, lang), toast: w(lang, { ru: 'Удалено', en: 'Deleted' }) } }
    case 'later':
      c.later.push(row)
      return { result: { toast: w(lang, { ru: 'Перенесено на завтра', en: 'Moved to tomorrow' }) } }
    default:
      return { refused: w(lang, { ru: 'Передать можно только в понедельник.', en: 'Chores can be handed over on Mondays only.' }) }
  }
}
