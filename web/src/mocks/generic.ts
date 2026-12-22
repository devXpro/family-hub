// The scenarios "generic" and "generic-calm": a mock module with a tab that uses every generic element of the UI
// build (docs/CONTRACT.md "Tabs"): the attention card, a section search, file-type leads with their tints, badges, the
// copy/url/live action kinds, a danger tap row, the qr and steps blocks with their phone variants and mono facts; and
// its workers for the superadmin's sessions admin. Russian and English, like the mock-ups. Everything is made up
// (example.net hosts, invented people); the hub's code knows nothing of this module.

import type { TabActionResult, TabBadge, TabDocument, TabPage, TabRow, TabSection } from '@/lib/tabs'
import type { AdminWorker, AdminWorkers, Manifest } from '@/lib/types'

/** MGeneric is the state of the generic module: the scenario's variant and its workers. */
export interface MGeneric {
  /** "generic": a hand-off waits, sessions run; "generic-calm": nothing waits, no sessions, the vault pairs */
  calm: boolean
  limit: number
  max: number
  workers: AdminWorker[]
}

export const GENERIC: Manifest = {
  contract: 1,
  id: 'browser',
  name: 'Browser',
  description: 'A browser for assistants: it signs in to sites and calls you for a captcha or a payment.',
  version: '0.1.0',
  http: { port: 8080, health: '/healthz', mcp: '/mcp' },
  tools: [
    { name: 'browser_status', title: 'Browser status', access: 'read' },
    { name: 'browser_navigate', title: 'Open an address', access: 'write' },
  ],
  storage: { volume: true },
  notify: ['alert'],
  tab: { title: { en: 'Browser', ru: 'Браузер' }, icon: 'globe' },
}

const MIN = 60_000
const H = 60 * MIN

/** LIVE is the mock live session: its screen is the hub's /live route. */
export const LIVE = 'l-0123456789abcdef'

/** seedGeneric is the module's workers at the scenario's start: Alice, Carlos and Dana (stopping), or none. */
export function seedGeneric(calm: boolean): MGeneric {
  const now = Date.now()
  const iso = (ms: number) => new Date(now + ms).toISOString()
  return {
    calm,
    limit: 3,
    max: 4,
    workers: calm
      ? []
      : [
          { id: 'w-0a1b2c3d4e5f6071', worker: 'browser', family: 'Наша семья', person: 'Alice', color: 1, since: iso(-10 * MIN - H), state: 'running', hold_until: iso(40 * MIN) },
          { id: 'w-1b2c3d4e5f607182', worker: 'browser', family: 'Брауны', person: 'Carlos', color: 1, since: iso(-4 * MIN), state: 'running', hold_until: null },
          { id: 'w-2c3d4e5f60718293', worker: 'browser', family: 'Брауны', person: 'Dana', color: 4, since: iso(-22 * MIN), state: 'stopping', hold_until: null },
        ],
  }
}

/** workersView is GET /api/admin/modules/browser/workers. */
export function workersView(g: MGeneric): AdminWorkers {
  const running = g.workers.filter((w) => w.state !== 'stopping').length
  return { limit: g.limit, max: g.max, workers: g.workers, kinds: [{ worker: 'browser', limit: g.limit, max: g.max, running }] }
}

const w = (lang: string, ru: string, en: string) => (lang === 'ru' ? ru : en)

/** clock is a Warsaw wall-clock time `ms` from now, «12:10». */
const clock = (ms: number) => new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit', hourCycle: 'h23', timeZone: 'Europe/Warsaw' }).format(new Date(Date.now() + ms))

const FILES: { id: string; name: string; type: string; size: [string, string]; when: [string, string]; badge?: (lang: string) => TabBadge; shared?: boolean }[] = [
  { id: 'f-1', name: 'Билеты Wrocław–Kraków.pdf', type: 'file-pdf', size: ['248 КБ', '248 KB'], when: ['2 ч назад', '2 h ago'], shared: true, badge: (l) => ({ text: w(l, 'по ссылке', 'shared'), tone: 'accent' }) },
  { id: 'f-2', name: 'Счёт 12-2026.pdf', type: 'file-pdf', size: ['96 КБ', '96 KB'], when: ['вчера', 'yesterday'] },
  { id: 'f-3', name: 'Витрина.png', type: 'file-image', size: ['1,4 МБ', '1.4 MB'], when: ['вчера', 'yesterday'] },
  { id: 'f-4', name: 'Выписка-ноябрь.csv', type: 'file-sheet', size: ['18 КБ', '18 KB'], when: ['3 дня назад', '3 days ago'] },
  { id: 'f-5', name: 'Заказы-2026.zip', type: 'file-archive', size: ['3,2 МБ', '3.2 MB'], when: ['27 дней назад', '27 days ago'], badge: (l) => ({ text: w(l, 'ещё 3 дня', '3 days left'), tone: 'warning' }) },
  { id: 'f-6', name: 'Договор аренды.docx', type: 'file-doc', size: ['41 КБ', '41 KB'], when: ['5 дней назад', '5 days ago'] },
  { id: 'f-7', name: 'Чек.txt', type: 'file-text', size: ['2 КБ', '2 KB'], when: ['6 дней назад', '6 days ago'] },
]

const SITES = ['shop', 'mail', 'tickets', 'bank', 'maps', 'news', 'forum', 'video', 'cloud', 'travel']

/** genericDocument is the module's tab for language lang. */
export function genericDocument(g: MGeneric, lang: string, origin: string): TabDocument {
  const i = lang === 'ru' ? 0 : 1
  const fileUrl = (f: (typeof FILES)[number]) => `${origin}/api/browser/public/f/T0k3n${f.id.slice(2)}/${encodeURIComponent(f.name)}`
  const files: TabRow[] = FILES.map((f) => ({
    id: f.id,
    title: f.name,
    subtitle: `${f.size[i]} · ${f.when[i]}`,
    lead: { symbol: f.type },
    ...(f.badge && { badge: f.badge(lang) }),
    actions: [
      { id: 'download', title: w(lang, 'Скачать', 'Download'), icon: 'download', url: fileUrl(f) },
      ...(f.shared ? [{ id: 'copy-link', title: w(lang, 'Скопировать ссылку', 'Copy link'), icon: 'copy', copy: fileUrl(f) }] : []),
      f.shared ? { id: 'unshare', title: w(lang, 'Закрыть доступ', 'Stop sharing'), icon: 'disconnect' } : { id: 'share', title: w(lang, 'Поделиться на 24 ч', 'Share for 24 h'), icon: 'share' },
      { id: 'delete', title: w(lang, 'Удалить', 'Delete'), icon: 'trash', style: 'destructive' as const, confirm: w(lang, 'Удалить файл? Ссылка на него тоже перестанет работать.', 'Delete the file? Its link stops working too.') },
    ],
  }))
  const sites: TabRow[] = SITES.map((s) => ({
    id: `site-${s}`,
    title: `${s}.example.net`,
    lead: { monogram: s.slice(0, 2), key: s },
    actions: [{ id: 'clear', title: w(lang, 'Очистить данные', 'Clear data'), icon: 'trash', style: 'destructive' as const, confirm: w(lang, 'Удалить cookies и данные этого сайта? Вы выйдете из аккаунта на нём.', 'Delete the cookies and data of this site? You are signed out of it.') }],
  }))
  const session: TabSection = g.calm
    ? {
        id: 'session',
        title: w(lang, 'Сессия', 'Session'),
        footer: w(lang, 'Ассистент запустит его, когда понадобится браузер.', 'The assistant starts it when it needs a browser.'),
        rows: [{ id: 'idle', title: w(lang, 'Не запущен', 'Not running'), lead: { symbol: 'moon' } }],
      }
    : {
        id: 'session',
        title: w(lang, 'Сессия', 'Session'),
        rows: [
          {
            id: 'run',
            title: w(lang, 'Работает · shop.example.net', 'Running · shop.example.net'),
            subtitle: w(lang, `с ${clock(-10 * MIN)} · не закроется до ${clock(40 * MIN)}`, `since ${clock(-10 * MIN)} · stays open until ${clock(40 * MIN)}`),
            lead: { symbol: 'play', tone: 'success' },
            actions: [
              { id: 'open', title: w(lang, 'Открыть экран браузера', 'Open browser screen'), icon: 'screen', live: LIVE },
              { id: 'end', title: w(lang, 'Завершить', 'End'), icon: 'power', style: 'destructive', confirm: w(lang, 'Завершить сессию? Профиль сохранится.', 'End the session? The profile is kept.') },
            ],
          },
        ],
      }
  return {
    version: 1,
    refresh_after: 15,
    ...(!g.calm && {
      attention: {
        title: w(lang, 'Решите капчу на shop.example.net и нажмите „Готово“', 'Solve the captcha on shop.example.net and tap “Done”'),
        subtitle: w(lang, `Просьба ассистента · с ${clock(-2 * MIN)}`, `Your assistant's request · since ${clock(-2 * MIN)}`),
        tone: 'warning',
        action: { id: 'screen', title: w(lang, 'Открыть экран браузера', 'Open browser screen'), icon: 'screen', live: LIVE },
      },
    }),
    sections: [
      session,
      {
        id: 'files',
        title: w(lang, 'Файлы', 'Files'),
        search: w(lang, 'Поиск по файлам', 'Search files'),
        preview: 5,
        footer: w(lang, '7 файлов · 5,0 МБ из 1 ГБ. Файлы без ссылки удаляются через 30 дней после загрузки.', '7 files · 5.0 MB of 1 GB. Files without a link are deleted 30 days after the download.'),
        rows: files,
      },
      ...(g.calm
        ? []
        : [
            {
              id: 'profile',
              title: w(lang, 'Профиль', 'Profile'),
              footer: w(lang, 'Последнее сохранение пропустило ads.example.net, cdn.example.net: слишком много данных.', 'The last save left out ads.example.net, cdn.example.net: too much data.'),
              rows: [{ id: 'partial', title: w(lang, 'Часть данных не сохранилась', "Some site data wasn't saved"), lead: { symbol: 'attention', tone: 'warning' } }],
            },
          ]),
      { id: 'sites', title: w(lang, 'Сайты', 'Sites'), preview: 3, rows: sites },
      {
        id: 'reset',
        footer: w(lang, 'Удалит все cookies, входы и данные сайтов браузера.', "Deletes all of the browser's cookies, sign-ins and site data."),
        rows: [
          {
            id: 'reset',
            title: w(lang, 'Сбросить профиль', 'Reset profile'),
            lead: { symbol: 'reset', tone: 'danger' },
            tap: 'reset',
            actions: [{ id: 'reset', title: w(lang, 'Сбросить', 'Reset'), style: 'destructive', confirm: w(lang, 'Сбросить весь профиль браузера? Вы выйдете со всех сайтов.', "Reset the browser's whole profile? You are signed out of every site.") }],
          },
        ],
      },
      g.calm
        ? {
            id: 'vault',
            title: w(lang, 'Сейф', 'Vault'),
            footer: w(lang, 'Откройте код и отсканируйте его в Сейфе на iPhone.', 'Open the code and scan it in Vault on the iPhone.'),
            phone: { footer: w(lang, 'Откройте код, скопируйте его и вставьте в Сейфе: «Новое подключение».', 'Open the code, copy it and paste it in Vault: “New connection”.') },
            rows: [{ id: 'pair', title: w(lang, 'Код для Сейфа', 'Code for Vault'), subtitle: w(lang, 'ещё 9 мин', '9 more min'), lead: { symbol: 'qrcode', tone: 'accent' }, page: true }],
          }
        : {
            id: 'vault',
            title: w(lang, 'Сейф', 'Vault'),
            rows: [
              {
                id: 'connected',
                title: w(lang, 'Подключён к Сейфу', 'Connected to Vault'),
                subtitle: w(lang, 'Проверено 2 мин назад', 'Checked 2 min ago'),
                lead: { symbol: 'done', tone: 'success' },
                badge: { text: w(lang, 'на связи', 'connected'), tone: 'success' },
                page: true,
              },
            ],
          },
    ],
  }
}

/** genericPage is a row's page: the vault pairing (qr and steps) or the connection (mono facts). */
export function genericPage(lang: string, row: string): TabPage | undefined {
  if (row === 'pair') {
    return {
      version: 1,
      lead: { symbol: 'qrcode', tone: 'accent' },
      title: w(lang, 'Подключение к Сейфу', 'Connecting to Vault'),
      subtitle: w(lang, 'Код действует ещё 9 мин', 'The code works 9 more min'),
      blocks: [
        { type: 'qr', title: w(lang, 'Введите или отсканируйте в Сейфе', 'Type or scan it in Vault'), text: 'K7QXM2PAR9TDW4HE', caption: 'K7QX M2PA R9TD W4HE' },
        {
          type: 'steps',
          title: w(lang, 'Как подключить', 'How to connect'),
          steps: [
            w(lang, 'На iPhone откройте Сейф в приложении Family Hub.', 'On the iPhone, open Vault in the Family Hub app.'),
            w(lang, 'Нажмите «Новое подключение» и отсканируйте код или введите его.', 'Tap “New connection” and scan the code or type it.'),
            w(lang, 'Подтвердите через Face ID: браузер подключится сам.', 'Confirm with Face ID: the browser connects by itself.'),
          ],
          phone: {
            steps: [
              w(lang, 'Скопируйте код.', 'Copy the code.'),
              w(lang, 'Откройте Сейф и нажмите «Новое подключение».', 'Open Vault and tap “New connection”.'),
              w(lang, 'Вставьте код и подтвердите через Face ID: браузер подключится сам.', 'Paste the code and confirm with Face ID: the browser connects by itself.'),
            ],
          },
        },
      ],
      actions: [{ id: 'cancel', title: w(lang, 'Отменить', 'Cancel'), style: 'destructive' }],
    }
  }
  if (row === 'connected') {
    return {
      version: 1,
      lead: { symbol: 'done', tone: 'success' },
      title: w(lang, 'Подключён к Сейфу', 'Connected to Vault'),
      blocks: [
        {
          type: 'facts',
          facts: [
            { label: w(lang, 'Подключение', 'Connection'), value: w(lang, 'Браузер (Alice)', 'Browser (Alice)') },
            { label: w(lang, 'Ключ браузера', 'Browser key'), value: 'YWKM KTLR HZN7 PWC2', mono: true },
            { label: w(lang, 'Ваш телефон', 'Your phone'), value: 'B3DF 6SAX B3X2 OPHT', mono: true },
            { label: w(lang, 'Проверено', 'Checked'), value: w(lang, '2 мин назад', '2 min ago') },
          ],
        },
        {
          type: 'text',
          text: w(
            lang,
            'Ассистент просит вход, ваш iPhone спрашивает подтверждение через Face ID, и пароль идёт с телефона прямо в браузер. Подтвердить может только этот телефон.',
            'The assistant asks to sign in, your iPhone asks you to confirm with Face ID, and the password goes from the phone straight to the browser. Only this phone can confirm.',
          ),
        },
      ],
      actions: [{ id: 'disconnect', title: w(lang, 'Отключить', 'Disconnect'), style: 'destructive' }],
    }
  }
  return undefined
}

/** genericAction answers a posted action: a toast in the module's words. */
export function genericAction(lang: string, action: string): TabActionResult {
  return { toast: action === 'end' ? w(lang, 'Сессия завершена', 'Session ended') : w(lang, 'Готово', 'Done') }
}

