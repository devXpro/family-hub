// Module tabs (docs/CONTRACT.md, "Tabs"): the wire types of a tab's document, the icon map, the shell's tab definitions
// and the small rules the document's renderer follows. The hub draws a document with its own components; a module
// describes it in plain text only.

import { i18n, type Lang, type TabDef } from '@devxpro/mcp-gatekeeper-ui'
import {
  AlarmClock,
  Banknote,
  Bell,
  BookOpen,
  Calendar,
  Car,
  ChartColumn,
  Check,
  CircleCheck,
  CircleMinus,
  CircleX,
  Clock,
  Copy,
  CreditCard,
  Download,
  Dumbbell,
  Eye,
  File,
  FileArchive,
  FileAudio,
  FileImage,
  FileSpreadsheet,
  FileText,
  FileVideo,
  Folder,
  Globe,
  Heart,
  Hourglass,
  House,
  Image as ImageIcon,
  KeyRound,
  Laptop,
  Leaf,
  Link as LinkIcon,
  List,
  ListChecks,
  Mail,
  Map as MapIcon,
  MessageSquare,
  Monitor,
  Moon,
  PawPrint,
  Pause,
  Pencil,
  Phone,
  Pin,
  Plus,
  Pill,
  Plane,
  Play,
  Power,
  RotateCcw,
  ScanFace,
  ScanQrCode,
  Server,
  Settings,
  Share,
  Star,
  ShoppingCart,
  Trash2,
  TriangleAlert,
  User,
  Users,
  Utensils,
  Wallet,
  Zap,
  GraduationCap,
  LayoutList,
  type LucideIcon,
} from 'lucide-react'
import type { AccountModule, AdminModule } from './types'

// ---------------------------------------------------------------- wire types (pkg/contract/tab.go)

export type TabTone = 'neutral' | 'accent' | 'success' | 'warning' | 'danger'

export interface TabBadge {
  text: string
  tone?: TabTone
}

export interface TabAction {
  id: string
  title: string
  style?: 'default' | 'destructive'
  /** a question asked first */
  confirm?: string
  /** the id of a form of the module's manifest: the action opens it in a sheet instead of being posted (lib/forms.ts) */
  form?: string
  /** a name of docs/snippets/tab-icons.json: a document action with one is a round icon button in the header; every action shows it in menus and on pages */
  icon?: string
  /** the hub copies this text to the clipboard and says so; nothing is posted to the module */
  copy?: string
  /** an https link the hub opens (R9); nothing is posted to the module */
  url?: string
  /** a live session of this module (`l-` and 16 hex): the hub opens its screen; nothing is posted to the module */
  live?: string
}

/**
 * The leading symbol or monogram of a row or a page (CONTRACT.md "Tabs", `lead`): a TabIcons symbol in a tone, or a
 * monogram. Exactly one of `symbol` and `monogram`.
 */
export interface TabLead {
  /** a name of docs/snippets/tab-icons.json */
  symbol?: string
  /** a TabTone; empty: neutral */
  tone?: string
  /** 1 or 2 graphemes; drawn upper-cased */
  monogram?: string
  /** the monogram's colour key: palette[personColorIndex(key)]; empty: the row id */
  key?: string
}

/** A person a row (or a page) is about; the colour comes from the id (lib/people.ts). */
export interface TabPerson {
  id: string
  name: string
  /** one grapheme; empty: the first grapheme of the name */
  initial?: string
  /** the viewer */
  me?: boolean
  /** the palette index (0-7) the hub gave this person, the same on every screen; absent: the colour comes from the id */
  color?: number
}

export interface TabRow {
  id: string
  title: string
  subtitle?: string
  detail?: string
  emoji?: string
  /** drawn in place of the emoji by an app that knows it */
  lead?: TabLead
  badge?: TabBadge
  /** https only: a tap shows the host and opens it once the person confirms */
  url?: string
  actions?: TabAction[] | null
  /** at most 8 */
  people?: TabPerson[] | null
  /** the row has its own page (a tap opens it instead of the actions) */
  page?: boolean
  /** the id of one of the row's actions: a tap on the row runs it (never together with `page` or `url`) */
  tap?: string
}

export interface TabSection {
  id: string
  title?: string
  footer?: string
  /** 0 or absent: every row is drawn; else the first `preview` rows, then "Show all (N)" opens the section's page */
  preview?: number
  rows: TabRow[] | null
  /** a search over the section's rows on its own page: true, or the field's placeholder */
  search?: boolean | string
  /** what a phone shows instead (the app, or the web below 600 px) */
  phone?: { footer?: string }
}

/** Something of the module that waits for the person (at most one per document), drawn above the sections under «Waiting for you». */
export interface TabAttention {
  title: string
  subtitle?: string
  /** "warning" (also when empty) or "danger" */
  tone?: string
  /** any kind of action; its title is the button's label */
  action: TabAction
}

export interface TabEmpty {
  title: string
  text?: string
}

export interface TabDocument {
  version: number
  title?: string
  sections: TabSection[] | null
  empty?: TabEmpty
  /** seconds, 15..3600, or 0/absent: only when the person opens the tab */
  refresh_after?: number
  /** at most 2 buttons of the whole document, posted with an empty section and row */
  actions?: TabAction[] | null
  /** the attention card above the sections */
  attention?: TabAttention
}

export type TabBlockType = 'text' | 'facts' | 'people' | 'qr' | 'steps'

export interface TabFact {
  label: string
  value: string
  /** the value in the monospaced face (a key, a code), selectable; on a phone under its label */
  mono?: boolean
}

/** One card of a page; a block of a type this app does not know is skipped. */
export interface TabBlock {
  type: TabBlockType | string
  title?: string
  text?: string
  facts?: TabFact[] | null
  people?: TabPerson[] | null
  /** qr: the code a person reads and types, in mono (without it, `text` is shown) */
  caption?: string
  /** steps: the numbered steps */
  steps?: string[] | null
  /** steps: what a phone shows instead */
  phone?: { steps?: string[] | null }
}

/** GET /api/account/modules/{id}/tab/page?section=&row=: one row's own screen. 404 `gone` when the row is gone. */
export interface TabPage {
  version: number
  emoji?: string
  lead?: TabLead
  title: string
  subtitle?: string
  badge?: TabBadge
  blocks?: TabBlock[] | null
  actions?: TabAction[] | null
  /** shown as "Edit" (or its title) at the top right; has a form */
  edit?: TabAction
}

/** The part of GET /.well-known/family-hub the module tabs read. A hub that predates a key sends none of it. */
export interface TabDiscovery {
  tab_pages?: boolean
  /** the field types the hub validates beyond the first ones */
  form_fields?: string[]
  /** the hub serves the screen viewer of live sessions (/live/<module>/<session>) */
  live?: boolean
  /** ETag / If-None-Match → 304 on the tab, a row's page and a form */
  tab_etag?: boolean
  /** GET …/tab/pages: the pages of up to 20 rows in one read */
  tab_pages_batch?: boolean
  /** `page=1` on an action or a form attaches the row's page after it */
  tab_action_page?: boolean
}

/** POST /api/account/modules/{id}/tab/action: the 200 answer. */
export interface TabActionResult {
  document?: TabDocument
  toast?: string
  /** the id of a confirmation the action just opened: the iPhone app opens it in place, the web has its own list and ignores it */
  confirm?: string
  /** a live session the action just made: its screen opens instead of the toast */
  live?: string
  /** the rev of `document` (a hub with revisions) */
  document_rev?: string
  /** with `page=1`: the row's page right after the action, and its rev */
  page?: TabPage
  page_rev?: string
  /** with `page=1`: the row is gone after the action */
  page_gone?: boolean
}

/** One entry of GET …/tab/pages, in the request's order. */
export interface TabPagesEntry {
  section: string
  row: string
  status: 'page' | 'same' | 'gone' | 'error'
  rev?: string
  page?: TabPage
  error?: string
}

/** The manifest's tab, as GET /api/account sends it for a module that declares one. */
export interface ModuleTab {
  /** language code → the tab's label; "en" is always there */
  title: Record<string, string>
  /** a name of docs/snippets/tab-icons.json */
  icon: string
  /**
   * the viewer's own "Show in tab bar" switch (PUT /api/me/tabs/{module}); a pin never set is off. Absent on a hub
   * without tab pins: every module with a tab is in the tab bar then.
   */
  pinned?: boolean
}

/** GET /api/me/tabs: the modules the viewer sees among the family's services that declare a tab, with their pins. */
export interface TabPins {
  modules: { id: string; name: string; pinned: boolean }[] | null
}

// ---------------------------------------------------------------- icons

/** TAB_ICONS maps the icon names of contract.TabIcons to lucide components; a test checks it against tab-icons.json. */
export const TAB_ICONS: Record<string, LucideIcon> = {
  airplane: Plane,
  alarm: AlarmClock,
  banknote: Banknote,
  bell: Bell,
  bolt: Zap,
  book: BookOpen,
  calendar: Calendar,
  car: Car,
  cart: ShoppingCart,
  chart: ChartColumn,
  checklist: ListChecks,
  clock: Clock,
  creditcard: CreditCard,
  doc: FileText,
  dumbbell: Dumbbell,
  folder: Folder,
  fork: Utensils,
  gear: Settings,
  heart: Heart,
  house: House,
  leaf: Leaf,
  list: List,
  mail: Mail,
  map: MapIcon,
  message: MessageSquare,
  pawprint: PawPrint,
  people: Users,
  person: User,
  phone: Phone,
  photo: ImageIcon,
  pill: Pill,
  plus: Plus,
  school: GraduationCap,
  star: Star,
  wallet: Wallet,
  // Statuses: drawn bare and filled in a row's lead slot (STATUS_ICONS), outline elsewhere.
  done: CircleCheck,
  failed: CircleX,
  skipped: CircleMinus,
  attention: TriangleAlert,
  waiting: Hourglass,
  // Objects and verbs, for leads and for action icons in menus, swipes and page buttons.
  laptop: Laptop,
  server: Server,
  link: LinkIcon,
  key: KeyRound,
  faceid: ScanFace,
  pencil: Pencil,
  trash: Trash2,
  eye: Eye,
  checkmark: Check,
  pause: Pause,
  play: Play,
  pin: Pin,
  qrcode: ScanQrCode,
  reset: RotateCcw,
  disconnect: CircleX,
  globe: Globe,
  screen: Monitor,
  power: Power,
  moon: Moon,
  download: Download,
  share: Share,
  copy: Copy,
  // File types: drawn in their own tint as a lead (TAB_TINTS).
  file: File,
  'file-pdf': FileText,
  'file-image': FileImage,
  'file-archive': FileArchive,
  'file-sheet': FileSpreadsheet,
  'file-doc': FileText,
  'file-text': FileText,
  'file-audio': FileAudio,
  'file-video': FileVideo,
}

/** A symbol's own colour, light and dark (docs/snippets/tab-icons.json `tint`). */
export interface TabTint {
  light: string
  dark: string
}

/**
 * TAB_TINTS are the symbols with their own colour (contract.TabIcons' `tint`; a test checks them against the snippet):
 * as a lead they are drawn in it on the neutral tile, whatever the lead's tone; in menus and on buttons they take the
 * menu's or the button's colour, as every icon does.
 */
export const TAB_TINTS: Record<string, TabTint> = {
  file: { light: '#8E8E93', dark: '#8E8E93' },
  'file-pdf': { light: '#FF3B30', dark: '#FF453A' },
  'file-image': { light: '#BF5AF2', dark: '#BF5AF2' },
  'file-archive': { light: '#A2845E', dark: '#AC8E68' },
  'file-sheet': { light: '#30D158', dark: '#30D158' },
  'file-doc': { light: '#0A84FF', dark: '#0A84FF' },
  'file-text': { light: '#8E8E93', dark: '#8E8E93' },
  'file-audio': { light: '#FF375F', dark: '#FF375F' },
  'file-video': { light: '#5E5CE6', dark: '#5E5CE6' },
}

/** STATUS_ICONS are the TabIcons entries marked `status: true`: a lead of one is drawn bare (no tile), filled, in its tone. */
export const STATUS_ICONS: readonly string[] = ['done', 'failed', 'skipped', 'attention', 'waiting']

/** isStatusIcon: the icon name is a status. */
export const isStatusIcon = (name: string | undefined): boolean => !!name && STATUS_ICONS.includes(name)

/** The icon of a name this hub does not know (a newer contract): a plain list. */
export const DEFAULT_TAB_ICON: LucideIcon = LayoutList

/** tabIcon is the icon of a manifest's icon name; a name this hub does not know (a newer contract) gets a plain list. */
export function tabIcon(name: string | undefined): LucideIcon {
  return (name && TAB_ICONS[name]) || DEFAULT_TAB_ICON
}

// ---------------------------------------------------------------- the shell's tabs

/** tabLabelKey is the i18n key under which the module's tab label is registered. */
export const tabLabelKey = (id: string) => `moduletab.${id}`

/** tabLabel is the manifest's label in language lang, else English, else the first one there is. */
export function tabLabel(tab: ModuleTab, lang: string): string {
  const t = tab.title
  return t[lang] || t.en || Object.values(t).find(Boolean) || ''
}

/** adminName is an admin module's name as its tab shows it (the tab title in language lang), else the manifest's name. */
export function adminName(m: Pick<AdminModule, 'name' | 'title'>, lang: string): string {
  return (m.title && tabLabel({ title: m.title, icon: '' }, lang)) || m.name
}

/** hasTab: a module that is on for the family and declares a tab gets one in the shell. */
export function hasTab(m: AccountModule): m is AccountModule & { tab: ModuleTab } {
  return m.enabled && !!m.tab
}

/**
 * registerTabLabels adds the tabs' labels to i18next as `moduletab.<id>`, in language lang: the language the person
 * reads, else English. A language i18next has not loaded yet gets nothing (the shell asks again once it has).
 */
export function registerTabLabels(modules: readonly AccountModule[], lang: Lang) {
  for (const m of modules) {
    if (hasTab(m)) i18n.addResource(lang, 'translation', tabLabelKey(m.id), tabLabel(m.tab, lang))
  }
}

/** canPin: the hub knows tab pins, so the module's tab is in the tab bar only while the viewer pins it. */
export const canPin = (tab: ModuleTab): boolean => tab.pinned !== undefined

/** isPinned: the module's tab is in the tab bar; every tab is, on a hub without pins. */
export const isPinned = (tab: ModuleTab): boolean => tab.pinned !== false

/**
 * moduleScreenPath is where a link to the module's screen goes: its tab while it is in the tab bar (the tab lights),
 * else the screen without a tab, which shows the same document under "Services".
 */
export function moduleScreenPath(m: Pick<AccountModule, 'id' | 'tab'>): string {
  return m.tab && !isPinned(m.tab) ? `/module/${m.id}` : `/tab/${m.id}`
}

/** withPinned is the modules with the viewer's pin of one module changed (the optimistic update). */
export function withPinned(modules: readonly AccountModule[] | null | undefined, id: string, pinned: boolean): AccountModule[] {
  return (modules ?? []).map((m) => (m.id === id && m.tab ? { ...m, tab: { ...m.tab, pinned } } : m))
}

/** tabDefs is the shell's tab of every module that has one and that the viewer pins, in the order of the account's modules. */
export function tabDefs(modules: readonly AccountModule[] | null | undefined): TabDef[] {
  return (modules ?? [])
    .filter(hasTab)
    .filter((m) => isPinned(m.tab))
    .map((m) => ({ id: `tab:${m.id}`, root: `/tab/${m.id}`, icon: tabIcon(m.tab.icon), label: tabLabelKey(m.id) }))
}

// ---------------------------------------------------------------- the document

/** rowsOf is the rows of a section, which Go may send as null. */
export const rowsOf = (s: TabSection): TabRow[] => s.rows ?? []

/** sectionsOf is the sections of a document, which Go may send as null. */
export const sectionsOf = (d: TabDocument): TabSection[] => d.sections ?? []

/** isEmptyDocument: no section has a row, so the empty state shows. */
export const isEmptyDocument = (d: TabDocument): boolean => sectionsOf(d).every((s) => rowsOf(s).length === 0)

/** refreshMs is how often the tab loads again while on screen: refresh_after seconds, or never. */
export function refreshMs(d: TabDocument | undefined): number | false {
  const s = d?.refresh_after
  return s && s >= 15 && s <= 3600 ? s * 1000 : false
}

/** hostOf is the host of an https URL for the confirmation sheet; undefined for anything else (never opened then). */
export function hostOf(url: string | undefined): string | undefined {
  if (!url) return undefined
  try {
    const u = new URL(url)
    return u.protocol === 'https:' && u.hostname ? u.host : undefined
  } catch {
    return undefined
  }
}

/** The classes of a badge tone: the status colours of the design, with the --*-text variants for the words. */
export const BADGE_TONE: Record<TabTone, string> = {
  neutral: 'bg-fill text-label-2',
  accent: 'bg-accent-tint text-accent-tinted',
  success: 'bg-success/15 text-success-text',
  warning: 'bg-warning/15 text-warning-text',
  danger: 'bg-danger/15 text-danger-text',
}

/** badgeClass is the tone's classes; an unknown tone reads as neutral, as the contract says of an empty one. */
export const badgeClass = (tone: string | undefined): string => BADGE_TONE[(tone as TabTone) ?? 'neutral'] ?? BADGE_TONE.neutral

/** rowPagePath is the route of a row's page, under the module's own screen (its tab, or "/module" when unpinned). */
export function rowPagePath(m: Pick<AccountModule, 'id' | 'tab'>, section: string, row: string): string {
  return `${moduleScreenPath(m)}/${encodeURIComponent(section)}/${encodeURIComponent(row)}`
}

/** sectionPagePath is the route of a section's own page ("Show all"), under the module's own screen. */
export function sectionPagePath(m: Pick<AccountModule, 'id' | 'tab'>, section: string): string {
  return `${moduleScreenPath(m)}/section/${encodeURIComponent(section)}`
}

/**
 * previewOf splits a section's rows for the list: with `preview` > 0 and more than preview + 1 rows, the first
 * `preview` rows and the count for "Show all (N)"; else every row and no count (one hidden row would be a worse
 * row than the row itself).
 */
export function previewOf(s: TabSection): { rows: TabRow[]; total?: number } {
  const all = rowsOf(s)
  const n = s.preview ?? 0
  if (n > 0 && all.length > n + 1) return { rows: all.slice(0, n), total: all.length }
  return { rows: all }
}

/** tapActionOf is the action a tap on the row runs (`tap`), when the row has no page or URL that wins and the action exists. */
export function tapActionOf(row: TabRow, to: string | undefined): TabAction | undefined {
  if (!row.tap || to || hostOf(row.url)) return undefined
  return (row.actions ?? []).find((a) => a.id === row.tap)
}

/** filterRows keeps the rows whose title, subtitle or detail holds the query (case-insensitive); an empty query keeps all. */
export function filterRows(rows: readonly TabRow[], query: string): TabRow[] {
  const q = query.trim().toLocaleLowerCase()
  if (!q) return [...rows]
  return rows.filter((r) => [r.title, r.subtitle, r.detail].some((x) => x?.toLocaleLowerCase().includes(q)))
}

/** menuActions are a row's actions in the order of its menu: the others first, the destructive ones last. */
export function menuActions(actions: readonly TabAction[] | null | undefined): { normal: TabAction[]; destructive: TabAction[] } {
  const all = actions ?? []
  return { normal: all.filter((a) => a.style !== 'destructive'), destructive: all.filter((a) => a.style === 'destructive') }
}

/**
 * tintsFirstAction: a page's first button is tinted only when the page's first action is a plain one, not destructive
 * and with no `confirm` question; when it is a careful one, every button is neutral (SPEC §2.2: a reset never looks
 * primary).
 */
export function tintsFirstAction(actions: readonly TabAction[] | null | undefined): boolean {
  const first = actions?.[0]
  return !!first && first.style !== 'destructive' && !first.confirm
}

/** hasPage: the row opens its own page, and this hub serves pages (discovery says `tab_pages`). */
export const hasPage = (row: Pick<TabRow, 'page'>, discovery: TabDiscovery | undefined): boolean => !!row.page && discovery?.tab_pages === true

/** hasAnyPage: some row of the document has a page. */
export const hasAnyPage = (d: TabDocument | undefined): boolean => !!d && sectionsOf(d).some((s) => rowsOf(s).some((r) => r.page))

/** The document actions drawn as round icon buttons in the header (an action with an `icon`), and the others as before. */
export function splitHeaderActions(actions: readonly TabAction[] | null | undefined): { icons: TabAction[]; buttons: TabAction[] } {
  const all = actions ?? []
  return { icons: all.filter((a) => !!a.icon), buttons: all.filter((a) => !a.icon) }
}

/** The blocks of a page this app draws, in order; one of an unknown type, or without its content, is skipped. */
export function knownBlocks(blocks: readonly TabBlock[] | null | undefined): TabBlock[] {
  return (blocks ?? []).filter(
    (b) =>
      (b.type === 'text' && !!b.text) ||
      (b.type === 'facts' && (b.facts ?? []).length > 0) ||
      (b.type === 'people' && (b.people ?? []).length > 0) ||
      (b.type === 'qr' && !!b.text) ||
      (b.type === 'steps' && (b.steps ?? []).length > 0),
  )
}

// ---------------------------------------------------------------- the elements of the UI build (docs/CONTRACT.md "Tabs")

/** LIVE_SESSION is a live session id's shape (contract.LiveSessionPattern). */
export const LIVE_SESSION = /^l-[0-9a-f]{16}$/

/** livePath is the hub's own route of a live session's viewer of module `id`; undefined for an id of another shape (R12). */
export function livePath(id: string, session: string | undefined): string | undefined {
  if (!session || !LIVE_SESSION.test(session)) return undefined
  return `/live/${encodeURIComponent(id)}/${session}`
}

/** What a tap on an action does: the hub runs `copy`, `url` and `live` itself; a `form` opens; anything else is posted. */
export type ActionKind = 'copy' | 'url' | 'live' | 'form' | 'post'

/** actionKind is the action's kind; the contract allows at most one of form, copy, url and live. */
export function actionKind(a: TabAction): ActionKind {
  if (a.copy) return 'copy'
  if (a.url) return 'url'
  if (a.live) return 'live'
  if (a.form) return 'form'
  return 'post'
}

/**
 * opensDirectly (R9): a link to the hub's own origin under `/api/<module>/public/` (the module's public sub-path,
 * whose risky types the hub serves as downloads) opens at once; any other link asks first with its host. The check is
 * exact: this origin, https (or the page's own scheme), no credentials, and this module's prefix only.
 */
export function opensDirectly(url: string | undefined, module: string, origin: string): boolean {
  if (!url) return false
  try {
    const u = new URL(url)
    const own = new URL(origin)
    if (u.origin !== own.origin || u.username || u.password) return false
    const prefix = `/api/${encodeURIComponent(module)}/public/`
    // The path as the server sees it: no dot segments survive URL parsing, and an encoded slash stays encoded.
    return u.pathname.startsWith(prefix) && u.pathname.length > prefix.length
  } catch {
    return false
  }
}

/** searchOf is a section's search: off, or on with the placeholder (the module's string, else `fallback`). */
export function searchOf(s: Pick<TabSection, 'search'>, fallback: string): string | undefined {
  if (s.search === true) return fallback
  if (typeof s.search === 'string' && s.search.trim()) return s.search
  return undefined
}

/** footerOf is a section's footer for the device: the phone's own on a phone, else the section's. */
export function footerOf(s: Pick<TabSection, 'footer' | 'phone'>, phone: boolean): string | undefined {
  return (phone && s.phone?.footer) || s.footer || undefined
}

/** stepsOf is a steps block's steps for the device: the phone's own on a phone, else the block's. */
export function stepsOf(b: Pick<TabBlock, 'steps' | 'phone'>, phone: boolean): string[] {
  const own = phone ? (b.phone?.steps ?? []) : []
  return own.length > 0 ? own : (b.steps ?? [])
}

/** META_SEPARATOR is the separator of a subtitle's parts: a space, U+00B7, a space. */
export const META_SEPARATOR = ' \u00B7 '

/** metaParts are a subtitle's parts (R3): it is split at every « · »; empty parts go. */
export function metaParts(subtitle: string | undefined): string[] {
  return (subtitle ?? '').split(META_SEPARATOR).filter((p) => p.trim() !== '')
}

/** STATUS_TONES are the tones whose lines are status or error lines (R5): they wrap and are never cut. */
const STATUS_TONES = ['warning', 'danger']

/**
 * isStatusRow (R5): the row's meta line is a status or error line, never cut: its lead is a status symbol, or its lead's
 * or badge's tone is warning or danger.
 */
export function isStatusRow(row: Pick<TabRow, 'lead' | 'badge'>): boolean {
  const lead = row.lead
  return isStatusIcon(lead?.symbol) || STATUS_TONES.includes(lead?.tone ?? '') || STATUS_TONES.includes(row.badge?.tone ?? '')
}

/** attentionTone is the attention card's tone: danger, else warning (an empty or unknown tone). */
export const attentionTone = (a: Pick<TabAttention, 'tone'>): 'warning' | 'danger' => (a.tone === 'danger' ? 'danger' : 'warning')

// ---------------------------------------------------------------- leads

/** leadOf is the row's (or the page's) lead when this app can draw it: a monogram, or a symbol of the icon map; else none (the emoji shows). */
export function leadOf(x: { lead?: TabLead }): TabLead | undefined {
  const l = x.lead
  if (!l) return undefined
  if (l.monogram?.trim()) return l
  if (l.symbol && l.symbol in TAB_ICONS) return l
  return undefined
}

const graphemes = (s: string): string[] => Array.from(new Intl.Segmenter(undefined, { granularity: 'grapheme' }).segment(s), (x) => x.segment)

/** monogramOf is a monogram as drawn: at most 2 graphemes, upper-cased. */
export const monogramOf = (m: string): string => graphemes(m.trim()).slice(0, 2).join('').toLocaleUpperCase()

/** The width of a section's leading column: 42 px for an emoji tile, 30 px for a lead, none when no row has either (every row then lines up). */
export function leadColumn(rows: readonly TabRow[]): 0 | 30 | 42 {
  if (rows.some((r) => !leadOf(r) && r.emoji)) return 42
  return rows.some((r) => leadOf(r)) ? 30 : 0
}

/** The text colour of a tone, for a symbol: neutral is the secondary label, accent the accent colour. */
export const TONE_TEXT: Record<TabTone, string> = {
  neutral: 'text-label-2',
  accent: 'text-accent-text',
  success: 'text-success',
  warning: 'text-warning',
  danger: 'text-danger',
}

/** toneText is the tone's text colour; an unknown tone reads as neutral. */
export const toneText = (tone: string | undefined): string => TONE_TEXT[(tone || 'neutral') as TabTone] ?? TONE_TEXT.neutral
