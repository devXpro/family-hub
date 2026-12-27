// The mock "chores" module's tab: a document with every feature of CONTRACT.md "Tabs", in Polish or English as the
// request's `lang` asks (any other language gets English, as a module that knows two would), and the actions of its
// rows. What the people did lives in MChores, so the document follows the actions across page loads.

import type { FormDef, FormOpener } from '@/lib/forms'
import type { TabAction, TabActionResult, TabDocument, TabRow, TabSection } from '@/lib/tabs'
import type { MChores } from './data'
import { pagesAction, pagesDocument, pagesForm, pagesFormSend } from './pages'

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
      // A form this client does not know: "Colour" has a field of a type from the future.
      ...(c.forms && { actions: [act('colour', { pl: 'Kolor', en: 'Colour' }, { form: 'future' })] }),
    },
    {
      id: 'milk',
      title: c.forms?.renamed.milk ?? L('Kupić mleko', 'Buy milk'),
      detail: L('w sklepie', 'at the shop'),
      badge: { text: L('Notatka', 'Note'), tone: 'neutral' },
      ...(c.forms && { actions: [act('edit', { pl: 'Edytuj', en: 'Edit' }, { form: 'rename_chore' })] }),
    },
    // What "Add" made: the title, the due time as the person's browser sent it, and a note that a door code arrived sealed.
    ...(c.forms?.added ?? []).map(
      (a): TabRow => ({
        id: a.id,
        title: a.title,
        ...(a.due && { subtitle: `Due ${a.due}` }),
        ...(a.code && { detail: 'code received' }),
      }),
    ),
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
  if (c.pages) return pagesDocument(c.pages, lang)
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
    // The document's own buttons: one opens a form, the other is posted with an empty section and row.
    ...(c.forms && {
      actions: [
        { id: 'add', title: w(lang, { pl: 'Dodaj', en: 'Add' }), form: 'new_chore' },
        { id: 'clear', title: w(lang, { pl: 'Wyczyść gotowe', en: 'Clear done' }) },
        { id: 'code', title: w(lang, { pl: 'Kod do drzwi', en: 'Door code' }), form: 'door_code' },
      ],
    }),
  }
}

/**
 * choresAction runs an action of a row: `done` and `delete` answer with the new document and a toast, `later` with a
 * toast only (the hub loads the tab again), `handover` is refused with a sentence of the module's own.
 */
export function choresAction(c: MChores, lang: string, section: string, row: string, action: string): { result?: TabActionResult; refused?: string } {
  if (c.pages) return pagesAction(c.pages, lang, section, row, action)
  // A document action: no section, no row.
  if (section === '' && row === '' && c.forms && action === 'clear') {
    c.gone.push(...c.done.filter((id) => !c.gone.includes(id)))
    return { result: { document: choresDocument(c, lang), toast: w(lang, { pl: 'Wyczyszczono', en: 'Cleared' }) } }
  }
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

// ---------------------------------------------------------------- the forms of the scenario "tabs-forms"

/** The manifest's forms, as the hub merges them with the module's state (text per language, the field flags). */
function formDefs(lang: string, c: MChores, opener: FormOpener): Record<string, FormDef> {
  const t = (pl: string, en: string) => ({ pl, en })
  const rowTitle = c.forms?.renamed[opener.row] ?? (opener.row === 'milk' ? w(lang, { pl: 'Kupić mleko', en: 'Buy milk' }) : '')
  return {
    new_chore: {
      id: 'new_chore',
      title: t('Nowe zadanie', 'New chore'),
      description: t('Zadanie trafi na listę dla wszystkich.', 'The chore goes on the list for everyone.'),
      submit: t('Dodaj', 'Add'),
      fields: [
        { key: 'title', label: t('Tytuł', 'Title'), type: 'text', required: true },
        { key: 'due', label: t('Termin', 'Due'), type: 'datetime', required: false },
        { key: 'code', label: t('Kod do drzwi', 'Door code'), type: 'sealed', required: false, autocomplete: 'one-time-code' },
      ],
    },
    rename_chore: {
      id: 'rename_chore',
      title: t('Zmień nazwę', 'Rename'),
      fields: [{ key: 'title', label: t('Tytuł', 'Title'), type: 'text', required: true, value: rowTitle }],
      notice: w(lang, { pl: 'Zmiana dotyczy wszystkich urządzeń.', en: 'The change reaches every device.' }),
    },
    // A field sealed to the person's own iPhone: the web says so and sends nothing (the hub would refuse it anyway).
    door_code: {
      id: 'door_code',
      title: t('Kod do drzwi', 'Door code'),
      fields: [
        { key: 'label', label: t('Nazwa', 'Name'), type: 'text', required: true },
        { key: 'code', label: t('Kod', 'Code'), type: 'sealed', required: true, seal: 'device' },
      ],
    },
    // A field type this client has never heard of: it must say "Update needed" and send nothing.
    future: {
      id: 'future',
      title: t('Kolor', 'Colour'),
      fields: [{ key: 'colour', label: t('Kolor', 'Colour'), type: 'color', required: true }],
    },
  }
}

/** choresForm is the form `id` for the opener's row, or undefined when the module has no such form. */
export function choresForm(c: MChores, lang: string, id: string, opener: FormOpener): FormDef | undefined {
  if (c.pages) return pagesForm(c.pages, lang, id, opener)
  if (!c.forms) return undefined
  return formDefs(lang, c, opener)[id]
}

/** A refusal of the module: its own sentence, the field it is about, and the code that tells a client what to do. */
export interface FormRefusal {
  message: string
  field?: string
  code?: 'key_expired'
}

/**
 * choresFormSend applies a form the hub has already checked and opened. The title "refuse" is refused at its field;
 * "expire" replaces the module's key once (the handler does that and answers key_expired before it gets here).
 */
export function choresFormSend(
  c: MChores,
  lang: string,
  form: string,
  opener: FormOpener,
  values: Record<string, string>,
  codeReceived: boolean,
): { result?: TabActionResult; refused?: FormRefusal } {
  if (c.pages) return pagesFormSend(c.pages, lang, form, opener, values)
  const forms = c.forms
  if (!forms) return { refused: { message: 'No such form.' } }
  const title = values.title?.trim() ?? ''
  if (title === 'refuse') return { refused: { message: w(lang, { pl: 'Wybierz inną nazwę.', en: 'Pick another name.' }), field: 'title' } }
  if (form === 'rename_chore') {
    if (opener.row !== 'milk') return { refused: { message: w(lang, { pl: 'Tego już nie ma na liście.', en: 'That is no longer in the list.' }) } }
    forms.renamed.milk = title
    return { result: { document: choresDocument(c, lang), toast: w(lang, { pl: 'Zapisano', en: 'Saved' }) } }
  }
  if (form === 'new_chore') {
    forms.seq += 1
    forms.added.push({ id: `added${forms.seq}`, title, ...(values.due && { due: values.due }), ...(codeReceived && { code: true }) })
    return { result: { document: choresDocument(c, lang), toast: w(lang, { pl: 'Dodano', en: 'Added' }) } }
  }
  return { refused: { message: 'No such form.' } }
}
