// The scenario "tabs-pages": the mock "chores" module with the tab redesign: people on rows, rows with their own page,
// a page with every block type (and one of a type from the future), an edit form with the four new field types and
// people options sent per opening. English and Polish, like the module's other scenarios. Everything here is made up.
// "tabs-polish" adds the polish round on top: leads (a monogram, an object symbol, a bare status symbol), sections that
// preview their first rows, a row whose tap runs its action, pages with a lead and icons, help under form fields, and
// the hub's colour for every person.

import type { FormDef, FormOpener } from '@/lib/forms'
import { isOneEmoji } from '@/lib/forms'
import type { TabAction, TabActionResult, TabDocument, TabPage, TabPerson, TabRow, TabSection } from '@/lib/tabs'

/** What the people did on the pages of the mock module: per row, the edits and the state; plus the rows "Add" made. */
export interface MPages {
  done: string[]
  gone: string[]
  snoozed: string[]
  edits: Record<string, TaskEdit>
  added: (TaskEdit & { id: string })[]
  seq: number
  /** the scenario "tabs-polish": the polish round's rows, sections and pages come first (see polishSections) */
  polish?: boolean
}

interface TaskEdit {
  emoji?: string
  title?: string
  notes?: string
  who?: string
  alert?: string
}

const w = (lang: string, pl: string, en: string) => (lang === 'pl' ? pl : en)

// The hub gives every person of the family a palette index, in the order they joined: purple, teal, orange, pink.
const ALICE: TabPerson = { id: 'alice', name: 'Alice', me: true, color: 1 }
const BELLA: TabPerson = { id: 'bella', name: 'Bella', color: 4 }
const CARLOS: TabPerson = { id: 'carlos', name: 'Carlos', color: 2 }
const DANA: TabPerson = { id: 'dana', name: 'Dana', color: 3 }
const FAMILY = [ALICE, BELLA, CARLOS, DANA]

interface Task {
  id: string
  section: 'today' | 'soon' | 'later' | 'ideas'
  emoji?: string
  title: string
  notes: string
  detail?: string
  subtitle?: string
  when: string
  who: string[]
  alert: string
  page: boolean
}

function tasks(p: MPages, lang: string): Task[] {
  const base: Task[] = [
    { id: 'laundry', section: 'today', emoji: '🧺', title: w(lang, 'Posortować pranie', 'Sort the laundry'), notes: w(lang, 'Białe osobno, kolorowe osobno.', 'Whites apart from colours.'), detail: '20:57', when: w(lang, 'dziś, 20:57', 'today, 20:57'), who: ['alice'], alert: 'call', page: true },
    { id: 'homework', section: 'today', emoji: '👧', title: w(lang, 'Sprawdzić zadanie domowe Belli', "Check Bella's homework"), notes: w(lang, 'Zobaczyć, czy zadanie z matematyki jest zrobione.\nJeśli nie, usiąść razem na 20 minut.', 'See whether the maths homework is done and the bag is packed for tomorrow.\nIf not, sit down together for 20 minutes.'), detail: '21:15', when: w(lang, 'dziś, 21:15', 'today, 21:15'), who: ['alice', 'bella'], alert: 'call', page: true },
    { id: 'worktop', section: 'soon', emoji: '🪵', title: w(lang, 'Porównać obie oferty na blat kuchenny z dostawą i montażem przed wyborem wykonawcy', 'Compare both quotes for the kitchen worktop, with delivery and fitting, before choosing a supplier'), notes: w(lang, 'Zapytać o cenę z montażem i bez montażu.', 'Ask for the price with and without fitting.'), detail: '09:00', subtitle: w(lang, 'pon., 14 gru', 'Mon, 14 Dec'), when: w(lang, 'pon., 14 gru, 09:00', 'Mon, 14 Dec, 09:00'), who: ['alice'], alert: 'none', page: true },
    { id: 'ticket', section: 'later', emoji: '🎟️', title: w(lang, 'Kupić Dani bilet do parku', 'Buy Dana a ticket to the park'), notes: '', detail: '19:00', subtitle: w(lang, '1 mar 2027', '1 Mar 2027'), when: '1 Mar 2027, 19:00', who: ['bella'], alert: 'call', page: true },
    { id: 'trip', section: 'later', emoji: '🎢', title: w(lang, 'Jutro wyjazd do parku', 'Tomorrow is the trip to the park'), notes: '', detail: '19:00', subtitle: w(lang, '2 kwi 2027', '2 Apr 2027'), when: '2 Apr 2027, 19:00', who: ['alice', 'bella', 'dana'], alert: 'call', page: true },
  ]
  const added: Task[] = p.added.map((a) => ({
    id: a.id,
    section: 'today',
    emoji: a.emoji,
    title: a.title ?? '',
    notes: a.notes ?? '',
    when: w(lang, 'dziś', 'today'),
    who: (a.who ?? '').split(',').filter(Boolean),
    alert: a.alert ?? 'call',
    page: true,
  }))
  return [...base, ...added]
    .filter((t) => !p.gone.includes(t.id))
    .map((t) => ({ ...t, ...definedOnly(p.edits[t.id]) }))
}

const definedOnly = (e: TaskEdit | undefined): Partial<Task> => {
  const out: Partial<Task> = {}
  if (!e) return out
  if (e.emoji !== undefined) out.emoji = e.emoji
  if (e.title !== undefined) out.title = e.title
  if (e.notes !== undefined) out.notes = e.notes
  if (e.who !== undefined) out.who = e.who.split(',').filter(Boolean)
  if (e.alert !== undefined) out.alert = e.alert
  return out
}

const peopleOf = (who: string[]): TabPerson[] => FAMILY.filter((p) => who.includes(p.id))

function rowOf(p: MPages, t: Task, lang: string): TabRow {
  const done = p.done.includes(t.id)
  const snoozed = p.snoozed.includes(t.id)
  return {
    id: t.id,
    ...(t.emoji && { emoji: t.emoji }),
    title: t.title,
    ...(t.detail && { detail: t.detail }),
    ...(t.subtitle && { subtitle: t.subtitle }),
    ...(snoozed && { badge: { text: w(lang, 'odłożone', 'snoozed'), tone: 'warning' as const } }),
    ...(done && { badge: { text: w(lang, 'gotowe', 'done'), tone: 'success' as const } }),
    people: peopleOf(t.who),
    page: t.page,
  }
}

/** pagesDocument is the module's list: rows with people and pages, one row with actions and no page, a "+" in the header. */
export function pagesDocument(p: MPages, lang: string): TabDocument {
  const all = tasks(p, lang)
  const section = (id: Task['section'], title: string) => ({ id, title, rows: all.filter((t) => t.section === id).map((t) => rowOf(p, t, lang)) })
  const ideas: TabRow[] = p.gone.includes('milk')
    ? []
    : [{ id: 'milk', title: w(lang, 'Kupić mleko', 'Buy milk'), subtitle: w(lang, 'w sklepie', 'at the shop'), actions: [{ id: 'done', title: w(lang, 'Gotowe', 'Done') }] }]
  return {
    version: 1,
    title: w(lang, 'Przypomnienia', 'Reminders'),
    sections: [
      ...(p.polish ? polishSections(p, lang) : []),
      section('today', w(lang, 'Dzisiaj', 'Today')),
      section('soon', w(lang, 'Wkrótce', 'Soon')),
      section('later', w(lang, 'Później', 'Later')),
      { id: 'ideas', title: w(lang, 'Pomysły', 'Ideas'), rows: ideas },
    ],
    empty: { title: w(lang, 'Brak zadań', 'No tasks'), text: w(lang, 'Odpocznij.', 'Enjoy the rest.') },
    actions: [{ id: 'add', title: w(lang, 'Dodaj', 'Add'), icon: 'plus', form: 'new_task' }],
  }
}

// ---------------------------------------------------------------- the polish round ("tabs-polish")

/** The logins of the mock: a site, a short name and the key of its monogram's colour (the module's own). */
const LOGINS = [
  { id: 'login-shop', title: 'shop.example.com', sub: 'checkout.example.com', key: 'blue' },
  { id: 'login-mail', title: 'mail.example.org', sub: 'mail.example.org', key: 'purple' },
  { id: 'login-bank', title: 'bank.example.net', key: 'teal' },
  { id: 'login-tv', title: 'tv.example.com', sub: 'watch.example.com', key: 'orange' },
  { id: 'login-wiki', title: 'wiki.example.org', key: 'green' },
  { id: 'login-forum', title: 'forum.example.net', sub: 'forum.example.net', key: 'brown' },
  { id: 'login-game', title: 'game.example.com', key: 'indigo' },
]

const ACTIVITY = [
  { id: 'act-1', symbol: 'done', tone: 'success', detail: [16, 'min'], what: ['wejście udane', 'signed in'] },
  { id: 'act-2', symbol: 'skipped', tone: 'neutral', detail: [20, 'min'], what: ['czas minął', 'timed out'] },
  { id: 'act-3', symbol: 'done', tone: 'success', detail: [33, 'min'], what: ['wejście udane', 'signed in'] },
  { id: 'act-4', symbol: 'failed', tone: 'danger', detail: [2, 'h'], what: ['odmowa', 'refused'] },
  { id: 'act-5', symbol: 'attention', tone: 'warning', detail: [5, 'h'], what: ['wymaga uwagi', 'needs a look'] },
]

const DEVICE = { id: 'device-1', title: 'workstation-alice' }

/** polishSections are the rows of the round: a device and an action row, logins with monograms, and activity with status symbols. */
function polishSections(p: MPages, lang: string): TabSection[] {
  const alive = (id: string) => !p.gone.includes(id)
  const logins: TabRow[] = LOGINS.filter((l) => alive(l.id)).map((l) => ({
    id: l.id,
    title: l.title,
    ...(l.sub && { subtitle: l.sub }),
    lead: { monogram: l.title[0], key: l.key },
    page: true,
  }))
  const activity: TabRow[] = ACTIVITY.map((a) => ({
    id: a.id,
    title: LOGINS[0].title,
    detail: w(lang, `${a.detail[0]} ${a.detail[1] === 'h' ? 'godz.' : 'min'} temu`, `${a.detail[0]} ${a.detail[1]} ago`),
    subtitle: `${w(lang, a.what[0], a.what[1])} · ${w(lang, 'Asystent', 'Assistant')}`,
    lead: { symbol: a.symbol, tone: a.tone },
  }))
  return [
    {
      id: 'connections',
      title: w(lang, 'Połączenia', 'Connections'),
      rows: [
        { id: DEVICE.id, title: DEVICE.title, lead: { symbol: 'laptop' }, badge: { text: w(lang, 'online', 'online'), tone: 'success' }, page: true },
        {
          id: 'connect',
          title: w(lang, 'Połącz komputer', 'Connect a computer'),
          subtitle: w(lang, 'Przez niego asystenci wchodzą na strony', 'Through it the assistants sign in to sites'),
          lead: { symbol: 'link', tone: 'accent' },
          actions: [{ id: 'connect', title: w(lang, 'Połącz komputer', 'Connect a computer'), icon: 'link', form: 'new_task' }],
          tap: 'connect',
        },
      ],
    },
    { id: 'logins', title: w(lang, 'Loginy', 'Logins'), preview: 4, rows: logins },
    { id: 'activity', title: w(lang, 'Aktywność', 'Activity'), preview: 3, rows: activity },
  ]
}

/** polishPage is the page of a polish row: a login (monogram, tinted first button, facts, a destructive card) or the device. */
function polishPage(p: MPages, lang: string, id: string): TabPage | undefined {
  const act = (aid: string, pl: string, en: string, extra: Partial<TabAction> = {}): TabAction => ({ id: aid, title: w(lang, pl, en), ...extra })
  if (id === DEVICE.id) {
    return {
      version: 1,
      lead: { symbol: 'laptop' },
      title: DEVICE.title,
      badge: { text: 'online', tone: 'success' },
      blocks: [
        {
          type: 'facts',
          facts: [
            { label: w(lang, 'Połączony', 'Connected'), value: w(lang, '12 gru', '12 Dec') },
            { label: w(lang, 'Działa przez', 'Works through'), value: 'Assistant' },
            { label: w(lang, 'Ostatnie wejście', 'Last sign-in'), value: w(lang, '16 min temu · shop.example.com', '16 min ago · shop.example.com') },
          ],
        },
      ],
      actions: [
        act('reset', 'Zapomnij wybór loginów', 'Forget the login choices', { icon: 'reset' }),
        act('disconnect', 'Odłącz', 'Disconnect', { style: 'destructive', icon: 'disconnect', confirm: w(lang, 'Odłączyć ten komputer?', 'Disconnect this computer?') }),
      ],
    }
  }
  const l = LOGINS.find((x) => x.id === id && !p.gone.includes(x.id))
  if (!l) return undefined
  return {
    version: 1,
    lead: { monogram: l.title[0], key: l.key },
    title: l.title,
    ...(l.sub && { subtitle: l.sub }),
    blocks: [
      {
        type: 'facts',
        facts: [
          { label: w(lang, 'Ostatnie wejście', 'Last sign-in'), value: w(lang, '16 min temu · Asystent', '16 min ago · Assistant') },
          { label: w(lang, 'Asystenci wezmą następnym', 'Assistants take it next'), value: w(lang, 'Tak', 'Yes') },
        ],
      },
    ],
    actions: [
      act('reveal', 'Pokaż na iPhonie', 'Show on iPhone', { icon: 'faceid' }),
      act('rename', 'Zmień nazwę', 'Rename', { icon: 'pencil' }),
      act('delete-login', 'Usuń login', 'Delete login', { style: 'destructive', icon: 'trash', confirm: w(lang, 'Usunąć ten login?', 'Delete this login?') }),
    ],
    edit: act('edit', 'Edytuj', 'Edit', { form: 'edit_task' }),
  }
}

/** pagesPage is the page of one row, or undefined when the row is gone (the hub answers 404 `gone`). */
export function pagesPage(p: MPages, lang: string, id: string): TabPage | undefined {
  if (p.polish && (id === DEVICE.id || LOGINS.some((l) => l.id === id))) return polishPage(p, lang, id)
  const t = tasks(p, lang).find((x) => x.id === id && x.page)
  if (!t) return undefined
  const done = p.done.includes(id)
  const act = (aid: string, pl: string, en: string, extra: Partial<TabAction> = {}): TabAction => ({ id: aid, title: w(lang, pl, en), ...extra })
  return {
    version: 1,
    ...(t.emoji && { emoji: t.emoji }),
    title: t.title,
    subtitle: t.when,
    badge: t.alert === 'call' ? { text: w(lang, 'dzwonek', 'call'), tone: 'accent' } : undefined,
    blocks: [
      ...(t.notes ? [{ type: 'text', title: w(lang, 'Tekst', 'Text'), text: t.notes }] : []),
      { type: 'people', title: w(lang, 'Dla kogo', 'Who'), people: peopleOf(t.who) },
      {
        type: 'facts',
        title: w(lang, 'Kiedy', 'When'),
        facts: [
          { label: w(lang, 'Następne', 'Next'), value: t.when },
          { label: w(lang, 'Powtarzanie', 'Repeat'), value: w(lang, 'nie', 'none') },
          { label: 'Status', value: done ? w(lang, 'gotowe', 'done') : p.snoozed.includes(id) ? w(lang, 'odłożone', 'snoozed') : w(lang, 'czeka', 'waiting') },
        ],
      },
      // A block of a type from the future: every app skips it.
      { type: 'chart', title: 'Future', text: 'never shown' },
    ],
    actions: [
      act('done', 'Gotowe', 'Done'),
      act('snooze', 'Odłóż', 'Snooze'),
      act('delete', 'Usuń przypomnienie', 'Delete reminder', { style: 'destructive', confirm: w(lang, 'Usunąć to przypomnienie?', 'Delete this reminder?') }),
    ],
    edit: act('edit', 'Edytuj', 'Edit', { form: 'edit_task' }),
  }
}

/** pagesAction runs an action of a row's page. A row that is gone is refused with the module's sentence. */
export function pagesAction(p: MPages, lang: string, section: string, row: string, action: string): { result?: TabActionResult; refused?: string } {
  if (section === '' && row === '') return { refused: 'No such action.' }
  // The polish rows: a delete takes the login away, every other action only says so.
  if (p.polish && (row === DEVICE.id || LOGINS.some((l) => l.id === row))) {
    if (action === 'delete-login') p.gone.push(row)
    return { result: { document: pagesDocument(p, lang), toast: w(lang, 'Zrobione', 'Done') } }
  }
  if (action === 'done' && row === 'milk' && !p.gone.includes('milk')) {
    p.gone.push('milk')
    return { result: { document: pagesDocument(p, lang), toast: w(lang, 'Zaznaczono', 'Marked done') } }
  }
  if (!pagesPage(p, lang, row)) return { refused: w(lang, 'Tego już nie ma na liście.', 'That is no longer in the list.') }
  switch (action) {
    case 'done':
      p.done.push(row)
      return { result: { document: pagesDocument(p, lang), toast: w(lang, 'Zaznaczono', 'Marked done') } }
    case 'snooze':
      p.snoozed.push(row)
      return { result: { document: pagesDocument(p, lang), toast: w(lang, 'Odłożono', 'Snoozed') } }
    case 'delete':
      p.gone.push(row)
      return { result: { document: pagesDocument(p, lang), toast: w(lang, 'Usunięto', 'Deleted') } }
    default:
      return { refused: 'No such action.' }
  }
}

// ---------------------------------------------------------------- forms

// The hub resolves the labels: a field's options arrive as plain strings in the request's language.
const alerts = (lang: string) => [
  { id: 'call', label: w(lang, 'Dzwonek', 'Call'), emoji: '📞' },
  { id: 'none', label: w(lang, 'Tylko na liście', 'List only'), emoji: '🔕' },
]

const kinds = ['home', 'school', 'trip', 'other'].map((id) => ({ id, label: id[0].toUpperCase() + id.slice(1) }))

/**
 * The people of the family as the people field's options, sent per opening in the request's language ("You" for the
 * viewer, who keeps the initial of their own name, as a real module sends it).
 */
function whoOptions(lang: string) {
  return FAMILY.map((p) => ({ id: p.id, label: p.me ? w(lang, 'Ty', 'You') : p.name, ...(p.me && { me: true }), initial: p.name[0], color: p.color }))
}

/** pagesForm is `new_task` or `edit_task` (prefilled from the row being edited), or undefined for any other id. */
export function pagesForm(p: MPages, lang: string, id: string, opener: FormOpener): FormDef | undefined {
  const t = tasks(p, lang).find((x) => x.id === opener.row)
  const login = p.polish ? LOGINS.find((x) => x.id === opener.row) : undefined
  if (id === 'edit_task' && !t && !login) return undefined
  if (id !== 'edit_task' && id !== 'new_task') return undefined
  const editing = id === 'edit_task'
  const text = (pl: string, en: string) => ({ pl, en })
  return {
    id,
    title: editing ? text('Edytuj', 'Edit') : text('Nowe przypomnienie', 'New reminder'),
    submit: text('Zapisz', 'Save'),
    fields: [
      { key: 'emoji', label: text('Ikona', 'Icon'), type: 'emoji', required: false, ...(editing && t?.emoji && { value: t.emoji }) },
      {
        key: 'title',
        label: text('Tytuł', 'Title'),
        type: 'text',
        required: true,
        ...(editing && (t || login) && { value: t?.title ?? login?.title }),
        ...(p.polish && { help: text('Tak to widać na liście.', 'This is how it reads in the list.') }),
      },
      {
        key: 'notes',
        label: text('Tekst', 'Text'),
        type: 'textarea',
        required: false,
        ...(editing && t?.notes && { value: t.notes }),
        ...(p.polish && { help: text('Widoczne tylko dla Ciebie.', 'Only you see this.') }),
      },
      { key: 'who', label: text('Dla kogo', 'Who for'), type: 'people', required: true, options: whoOptions(lang), value: editing && t ? t.who.join(',') : 'alice' },
      { key: 'alert', label: text('Jak przypomnieć', 'How to remind'), type: 'choice', required: true, options: alerts(lang), value: editing && t ? t.alert : 'call' },
      ...(editing ? [] : [{ key: 'kind', label: text('Rodzaj', 'Kind'), type: 'choice', required: false, options: kinds }]),
    ],
  }
}

/** pagesCheck is the hub's check of the newer field types; a sentence when a value is refused. */
export function pagesCheck(def: FormDef, values: Record<string, string>): string | undefined {
  for (const f of def.fields ?? []) {
    const v = values[f.key] ?? ''
    if (f.type === 'textarea' && [...v].length > 4000) return 'too long'
    if (f.type === 'emoji' && v !== '' && !isOneEmoji(v)) return 'not one emoji'
    if (f.type === 'choice' && v !== '') {
      const ok = (f.options ?? []).some((o) => o.id === v)
      if (!ok) return 'not an offered option'
    }
    if (f.type === 'people' && v !== '') {
      const ids = v.split(',')
      const offered = (f.options ?? []).map((o) => o.id)
      if (new Set(ids).size !== ids.length || ids.some((i) => !offered.includes(i))) return 'not an offered person'
      if (ids.join(',') !== offered.filter((o) => ids.includes(o)).join(',')) return 'not in the options order'
    }
  }
  return undefined
}

/** pagesFormSend applies the form: an edit changes the row, "new" adds one. The title "refuse" is refused at its field. */
export function pagesFormSend(p: MPages, lang: string, form: string, opener: FormOpener, values: Record<string, string>): { result?: TabActionResult; refused?: { message: string; field?: string } } {
  const title = (values.title ?? '').trim()
  if (title === 'refuse') return { refused: { message: w(lang, 'Wybierz inną nazwę.', 'Pick another name.'), field: 'title' } }
  const edit: TaskEdit = { emoji: values.emoji ?? '', title, notes: values.notes ?? '', who: values.who ?? '', alert: values.alert ?? 'call' }
  if (form === 'edit_task') {
    if (!pagesPage(p, lang, opener.row)) return { refused: { message: w(lang, 'Tego już nie ma na liście.', 'That is no longer in the list.') } }
    p.edits[opener.row] = edit
    return { result: { document: pagesDocument(p, lang), toast: w(lang, 'Zapisano', 'Saved') } }
  }
  p.seq += 1
  p.added.push({ id: `new${p.seq}`, ...edit })
  return { result: { document: pagesDocument(p, lang), toast: w(lang, 'Dodano', 'Added') } }
}
