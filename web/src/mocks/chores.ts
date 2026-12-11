// The mock "chores" module's tab: a document with every feature of CONTRACT.md "Tabs", in Polish or English as the
// request's `lang` asks (any other language gets English, as a module that knows two would), and the actions of its
// rows. What the people did lives in MChores, so the document follows the actions across page loads.

import type { TabAction, TabActionResult, TabDocument, TabRow, TabSection } from '@/lib/tabs'
import type { MChores } from './data'

interface Words {
  pl: string
  en: string
}
const w = (lang: string, x: Words) => (lang === 'pl' ? x.pl : x.en)

/** A row as the module keeps it, before the people's actions are applied. */
function rows(c: MChores, lang: string): { today: TabRow[]; ideas: TabRow[] } {
  const L = (pl: string, en: string) => w(lang, { pl, en })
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
      title: L('Naczynia', 'Dishes'),
      subtitle: L('Alice · do 19:00', 'Alice · by 7 pm'),
      detail: c.later.includes('dishes') ? L('jutro', 'tomorrow') : L('za 2 godz.', 'in 2 h'),
      badge: done('dishes') ? { text: L('Gotowe', 'Done'), tone: 'success' } : { text: L('Wkrótce', 'Soon'), tone: 'warning' },
      actions: done('dishes')
        ? []
        : [
            act('done', { pl: 'Gotowe', en: 'Done' }),
            act('later', { pl: 'Na jutro', en: 'Tomorrow' }),
            act('delete', { pl: 'Usuń', en: 'Delete' }, { style: 'destructive', confirm: L('Usunąć „Naczynia” z listy?', 'Delete "Dishes" from the list?') }),
          ],
    },
    {
      id: 'trash',
      emoji: '🗑️',
      title: L('Wynieść śmieci', 'Take out the trash'),
      subtitle: L('Bob', 'Bob'),
      detail: L('wczoraj', 'yesterday'),
      badge: done('trash') ? { text: L('Gotowe', 'Done'), tone: 'success' } : { text: L('Zaległe', 'Overdue'), tone: 'danger' },
      actions: done('trash') ? [] : [act('done', { pl: 'Gotowe', en: 'Done' }), act('handover', { pl: 'Przekaż', en: 'Hand over' })],
    },
    {
      id: 'plants',
      emoji: '🪴',
      title: L('Podlać kwiaty', 'Water the plants'),
      badge: { text: L('Gotowe', 'Done'), tone: 'success' },
    },
    {
      id: 'milk',
      title: L('Kupić mleko', 'Buy milk'),
      detail: L('w sklepie', 'at the shop'),
      badge: { text: L('Notatka', 'Note'), tone: 'neutral' },
    },
  ]
  const ideas: TabRow[] = [
    {
      id: 'recipe',
      emoji: '🥞',
      title: L('Naleśniki na śniadanie', 'Pancakes for breakfast'),
      subtitle: L('Przepis na stronie', 'The recipe is on a website'),
      badge: { text: L('Nowe', 'New'), tone: 'accent' },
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
    { id: 'today', title: w(lang, { pl: 'Dzisiaj', en: 'Today' }), footer: w(lang, { pl: 'Lista odświeża się co minutę.', en: 'The list updates every minute.' }), rows: today },
    { id: 'ideas', title: w(lang, { pl: 'Pomysły', en: 'Ideas' }), rows: ideas },
  ]
  return {
    version: 1,
    title: w(lang, { pl: 'Zadania na tydzień', en: 'Chores this week' }),
    sections,
    empty: { title: w(lang, { pl: 'Brak zadań', en: 'No chores' }), text: w(lang, { pl: 'Odpocznij.', en: 'Enjoy the rest.' }) },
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
  if (!found || !exists) return { refused: w(lang, { pl: 'Tego już nie ma na liście.', en: 'That is no longer in the list.' }) }
  switch (action) {
    case 'done':
      c.done.push(row)
      return { result: { document: choresDocument(c, lang), toast: w(lang, { pl: 'Zaznaczono', en: 'Marked done' }) } }
    case 'delete':
      c.gone.push(row)
      return { result: { document: choresDocument(c, lang), toast: w(lang, { pl: 'Usunięto', en: 'Deleted' }) } }
    case 'later':
      c.later.push(row)
      return { result: { toast: w(lang, { pl: 'Przeniesiono na jutro', en: 'Moved to tomorrow' }) } }
    default:
      return { refused: w(lang, { pl: 'Przekazać można tylko w poniedziałek.', en: 'Chores can be handed over on Mondays only.' }) }
  }
}
