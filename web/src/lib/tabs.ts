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
  Clock,
  CreditCard,
  Dumbbell,
  FileText,
  Folder,
  Heart,
  House,
  Image as ImageIcon,
  Leaf,
  List,
  ListChecks,
  Mail,
  Map as MapIcon,
  MessageSquare,
  PawPrint,
  Phone,
  Plus,
  Pill,
  Plane,
  Settings,
  Star,
  ShoppingCart,
  User,
  Users,
  Utensils,
  Wallet,
  Zap,
  GraduationCap,
  LayoutList,
  type LucideIcon,
} from 'lucide-react'
import type { AccountModule } from './types'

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
  /** a name of docs/snippets/tab-icons.json: a document action with one is a round icon button in the header */
  icon?: string
}

/** A person a row (or a page) is about; the colour comes from the id (lib/people.ts). */
export interface TabPerson {
  id: string
  name: string
  /** one grapheme; empty: the first grapheme of the name */
  initial?: string
  /** the viewer */
  me?: boolean
}

export interface TabRow {
  id: string
  title: string
  subtitle?: string
  detail?: string
  emoji?: string
  badge?: TabBadge
  /** https only: a tap shows the host and opens it once the person confirms */
  url?: string
  actions?: TabAction[] | null
  /** at most 8 */
  people?: TabPerson[] | null
  /** the row has its own page (a tap opens it instead of the actions) */
  page?: boolean
}

export interface TabSection {
  id: string
  title?: string
  footer?: string
  rows: TabRow[] | null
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
}

export type TabBlockType = 'text' | 'facts' | 'people'

export interface TabFact {
  label: string
  value: string
}

/** One card of a page; a block of a type this app does not know is skipped. */
export interface TabBlock {
  type: TabBlockType | string
  title?: string
  text?: string
  facts?: TabFact[] | null
  people?: TabPerson[] | null
}

/** GET /api/account/modules/{id}/tab/page?section=&row=: one row's own screen. 404 `gone` when the row is gone. */
export interface TabPage {
  version: number
  emoji?: string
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
}

/** POST /api/account/modules/{id}/tab/action: the 200 answer. */
export interface TabActionResult {
  document?: TabDocument
  toast?: string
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
}

/** tabIcon is the icon of a manifest's icon name; a name this hub does not know (a newer contract) gets a plain list. */
export function tabIcon(name: string | undefined): LucideIcon {
  return (name && TAB_ICONS[name]) || LayoutList
}

// ---------------------------------------------------------------- the shell's tabs

/** tabLabelKey is the i18n key under which the module's tab label is registered. */
export const tabLabelKey = (id: string) => `moduletab.${id}`

/** tabLabel is the manifest's label in language lang, else English, else the first one there is. */
export function tabLabel(tab: ModuleTab, lang: string): string {
  const t = tab.title
  return t[lang] || t.en || Object.values(t).find(Boolean) || ''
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
    (b) => (b.type === 'text' && !!b.text) || (b.type === 'facts' && (b.facts ?? []).length > 0) || (b.type === 'people' && (b.people ?? []).length > 0),
  )
}
