// «Screen = one frame» for the module screens (SPEC.md): the person sees the old screen or the new one, whole.
// - hold(): a route's loader keeps the old screen until the new one's data is in the cache, at most HOLD_MS;
// - warm(): on a press (and on a tab's hover or focus) the screen's code and data are loaded ahead; warmCode() is its
//   code alone; ready() is both as a promise (after a sign-in);
// - holdServices(), warmServices(): the same for the services page, which draws several answers;
// - openForm(): a form's sheet opens once its fields are there;
// - prefetchPages(): right after a list, the pages of its visible rows come in one batch read (SPEC-API §2);
// - applyAnswer(): an action's or a form's answer carries the new list and the row's new page (SPEC-API §3), so a tap
//   is one request and one change on screen;
// - seedRow(): a row's page draws its header from the list's row while its body is on the way.

import { accountQuery, api, connectionsQuery, seg } from '@devxpro/mcp-gatekeeper-ui'
import type { QueryClient } from '@tanstack/react-query'
import { bundleQuery, docQuery, iconsQuery, PAGE_FRESH_MS, pageQuery, qk, tabDiscovery, tabDocKey, tabPageKey } from './queries'
import { formsPath, type FormDef, type FormOpener } from './forms'
import { revOfCopy, store } from './revs'
import { previewOf, sectionsOf, type TabActionResult, type TabDocument, type TabPage, type TabPagesEntry, type TabRow } from './tabs'

/** LIT is a pressed row's fill, kept while what the press opens is on its way. */
export const LIT = 'bg-[var(--row-pressed)]'

/** HOLD_MS: the longest the old screen stays after a tap; then the new one opens with its skeleton. */
export const HOLD_MS = 300
/** The batch route's limit of rows per read. */
export const BATCH_MAX = 20

const sleep = (ms: number) => new Promise<'late'>((r) => setTimeout(() => r('late'), ms))

let heldTooLongAt = -Infinity

/**
 * heldTooLong is true right after a hold ran out (the old screen stayed HOLD_MS and the data is still on its way): the
 * screen that opens shows its skeleton at once, since the person has already waited the skeleton's delay.
 */
export function heldTooLong() {
  return performance.now() - heldTooLongAt < 100
}

/** personOf is the person whose answers the cache holds: undefined after a sign-out or a lost session, which clear it. */
const personOf = (qc: QueryClient) => qc.getQueryData<{ person?: { id?: string } }>(qk.me)?.person?.id

/**
 * samePerson is taken before a request whose answer this app puts into the cache (or on screen) by hand. Afterwards it
 * says whether the person who asked is still the one signed in: a sign-out clears the cache without a reload, so an
 * answer that arrives after it would show one person's page to the next. A query needs none of this: its late answer
 * goes to a query the cache no longer has.
 */
export function samePerson(qc: QueryClient): () => boolean {
  const who = personOf(qc)
  return () => who !== undefined && personOf(qc) === who
}

type Query = Parameters<QueryClient['ensureQueryData']>[0]

/** hold waits for queries' data in the cache, at most HOLD_MS (cached copies answer at once). Never throws. */
export async function hold(qc: QueryClient, ...queries: Query[]): Promise<null> {
  const all = Promise.all(queries.map((q) => qc.ensureQueryData(q).catch(() => undefined))).then(() => 'in' as const)
  const got = await Promise.race([all, sleep(HOLD_MS)])
  if (got === 'late') heldTooLongAt = performance.now()
  return null
}

/** A screen's path, as the router has it: a module's screen or section, or a row's page. */
type Target = { kind: 'doc'; id: string } | { kind: 'page'; id: string; section: string; row: string }

const ROW = /^\/(?:tab|module)\/([^/]+)\/(?!section\/)([^/]+)\/([^/?#]+)$/
const DOC = /^\/(?:tab|module)\/([^/?#]+)(?:\/section\/[^/?#]+)?$/

/** isServices is true for the services page's path. */
const isServices = (to: string) => to.split(/[?#]/)[0] === '/connect'

/** targetOf reads which module screen a path opens (undefined: not one). */
export function targetOf(to: string): Target | undefined {
  const path = to.split(/[?#]/)[0]
  const row = ROW.exec(path)
  if (row) {
    const [id, section, r] = row.slice(1).map(decodeURIComponent)
    return { kind: 'page', id, section, row: r }
  }
  const doc = DOC.exec(path)
  return doc ? { kind: 'doc', id: decodeURIComponent(doc[1]) } : undefined
}

/** The code of a module's screens. */
const pageCode = () => import('@/features/tabs/RowPage')
const docCode = () => import('@/features/tabs/ModuleTab')

/**
 * warmCode loads the code of the screen at `to`, and reads nothing: for the pointer over a row or the keyboard on it.
 * Moving over a list must not spend the person's read limit, which all their devices share.
 */
export function warmCode(to: string) {
  const t = targetOf(to)
  if (t) void (t.kind === 'page' ? pageCode() : docCode())
}

/** What the services page draws besides the account: who is connected, the card «All in one», the tiles' icons. */
const SERVICES = [connectionsQuery, bundleQuery, iconsQuery] as const

/** holdServices keeps the old screen until the services page can be drawn whole, as hold(). */
export const holdServices = (qc: QueryClient) => hold(qc, ...(SERVICES as unknown as Query[]))

/** warmServices reads the services page ahead (what was read a moment ago is not read again). */
export function warmServices(qc: QueryClient) {
  for (const q of SERVICES as unknown as Query[]) void qc.prefetchQuery(q)
}

/** warmAhead is for a quiet moment after the first screen: the code of every module screen, and the services page. */
export function warmAhead(qc: QueryClient) {
  void pageCode()
  void docCode()
  warmServices(qc)
}

/** ready ends when the screen at `to` can be drawn whole: its code and its data are here, or cannot be had. */
export async function ready(qc: QueryClient, to: string, lang: string): Promise<void> {
  const t = targetOf(to)
  const reads: Query[] = [accountQuery as unknown as Query]
  if (t?.kind === 'page') reads.push(pageQuery(t.id, t.section, t.row, lang) as unknown as Query, tabDiscovery as unknown as Query)
  if (t?.kind === 'doc') reads.push(docQuery(t.id, lang) as unknown as Query, tabDiscovery as unknown as Query)
  if (isServices(to)) reads.push(...(SERVICES as unknown as Query[]))
  await Promise.allSettled([t && (t.kind === 'page' ? pageCode() : docCode()), ...reads.map((q) => qc.ensureQueryData(q))])
}

/**
 * warm loads what the screen at `to` needs before it opens: its code and its data (a copy read a moment ago is not
 * read again). For a press that starts, and for the few tabs of the bar also on hover and focus.
 */
export function warm(qc: QueryClient, to: string, lang: string) {
  if (isServices(to)) warmServices(qc)
  const t = targetOf(to)
  if (!t) return
  warmCode(to)
  // A read that just failed is not repeated behind the person's back: the screen shows its error and its Retry.
  const failed = (key: readonly unknown[], fresh: number) => {
    const st = qc.getQueryState(key)
    return st?.status === 'error' && Date.now() - st.errorUpdatedAt < fresh
  }
  if (t.kind === 'page') {
    const q = pageQuery(t.id, t.section, t.row, lang)
    if (!failed(q.queryKey, q.staleTime)) void qc.prefetchQuery(q)
  } else {
    const q = docQuery(t.id, lang)
    if (!failed(q.queryKey, q.staleTime)) void qc.prefetchQuery(q)
  }
}

const early = new Map<string, { at: number; read: Promise<FormDef> }>()
const EARLY_MS = 3_000
/** A form read early belongs to the person who pressed: the next one on this page never gets it, or its prefill. */
const earlyKey = (qc: QueryClient, id: string, form: string, o: FormOpener, lang: string) => JSON.stringify([personOf(qc), id, form, o.section, o.row, o.action, lang])

/**
 * readFormEarly starts reading a form on a press (never on hover: each opening is a fresh form with its own key). The
 * read stays outside the query cache, so a closed form is never shown again; openForm takes it, and a form nobody
 * opened is forgotten after EARLY_MS.
 */
export function readFormEarly(qc: QueryClient, id: string, form: string, opener: FormOpener, lang: string) {
  const key = earlyKey(qc, id, form, opener, lang)
  const held = early.get(key)
  if (held && performance.now() - held.at < EARLY_MS) return
  const read = api.get<FormDef>(formsPath(id, form), { query: { lang, ...opener } })
  read.catch(() => undefined)
  early.set(key, { at: performance.now(), read })
  setTimeout(() => {
    if (early.get(key)?.read === read) early.delete(key)
  }, EARLY_MS)
}

/** EarlyForm is what was read before the sheet opened: the form, or why it could not be read. */
export interface EarlyForm {
  data?: FormDef
  error?: unknown
}

/**
 * openForm is the read of a form about to open: the one a press started (if recent), else a new one. It ends with the
 * form or the failure, so the sheet opens whole either way: with its own title and fields, or with the reason and
 * «Retry». Meanwhile the screen stays, and the pressed control spins (features/tabs/useFormOpening.ts).
 */
export async function openForm(qc: QueryClient, id: string, form: string, opener: FormOpener, lang: string): Promise<EarlyForm> {
  const key = earlyKey(qc, id, form, opener, lang)
  readFormEarly(qc, id, form, opener, lang)
  const read = early.get(key)?.read
  early.delete(key)
  try {
    return { data: await read }
  } catch (error) {
    return { error }
  }
}

/** The rows of a list whose pages the person may open next: those drawn (the previews), in order, with a page. */
export function visibleRows(doc: TabDocument, section: string | undefined, hasPage: (row: TabRow) => boolean) {
  const out: { section: string; row: string }[] = []
  for (const s of sectionsOf(doc)) {
    if (section !== undefined && s.id !== section) continue
    // A section's own page draws every row; the list draws each section's preview.
    for (const r of section !== undefined ? (s.rows ?? []) : previewOf(s).rows) {
      if (hasPage(r)) out.push({ section: s.id, row: r.id })
      if (out.length === BATCH_MAX) return out
    }
  }
  return out
}

/**
 * prefetchPages reads the pages of `rows` of module id in one batch read (a hub with `tab_pages_batch`): a page the
 * cache holds fresh is skipped, one it holds goes with its rev (`same` keeps it, refreshed). Gone rows leave the cache;
 * an entry that failed is left as it is (no second read now). An answer that comes after the person signed out is
 * dropped, and so is the entry of a page that changed here meanwhile: this read began before that. Never throws.
 */
export async function prefetchPages(qc: QueryClient, id: string, lang: string, rows: { section: string; row: string }[]) {
  const discovery = qc.getQueryData<{ tab_pages_batch?: boolean }>(tabDiscovery.queryKey)
  if (!discovery?.tab_pages_batch) return
  const now = Date.now()
  const want = rows.filter(({ section, row }) => {
    const s = qc.getQueryState(tabPageKey(id, section, row, lang))
    if (s?.fetchStatus === 'fetching') return false
    return !s?.data || s.isInvalidated || now - s.dataUpdatedAt > PAGE_FRESH_MS
  })
  if (want.length === 0) return
  const still = samePerson(qc)
  const q = new URLSearchParams({ lang })
  const asked = new Map<string, unknown>()
  for (const { section, row } of want.slice(0, BATCH_MAX)) {
    const held = qc.getQueryData(tabPageKey(id, section, row, lang))
    asked.set(`${section}/${row}`, held)
    const rev = revOfCopy(held)
    q.append('row', rev ? `${section}/${row}/${rev}` : `${section}/${row}`)
  }
  let res: { pages?: TabPagesEntry[] } | undefined
  try {
    res = await api.get<{ pages?: TabPagesEntry[] }>(`/account/modules/${seg(id)}/tab/pages?${q}`)
  } catch {
    // A limit, an older module set-up, the module down: the pages are read when opened, as before.
    return
  }
  if (!still()) return
  for (const e of res?.pages ?? []) {
    const key = tabPageKey(id, e.section, e.row, lang)
    if (qc.getQueryData(key) !== asked.get(`${e.section}/${e.row}`)) continue
    if (e.status === 'page' && e.page) store(qc, key, e.page, e.rev)
    else if (e.status === 'same') {
      const held = qc.getQueryData<TabPage>(key)
      if (held !== undefined) store(qc, key, held, e.rev)
    } else if (e.status === 'gone') qc.removeQueries({ queryKey: key, exact: true })
  }
}

/**
 * applyAnswer puts an action's or a form's answer into the cache in one go: the new list (with its rev) and, for a row,
 * its new page (with its rev). It says what came for the row: its page, `gone`, or nothing (an older hub, or the hub's
 * read of the page failed: the caller reads it itself). The caller checks samePerson first: the answer may come after a
 * sign-out.
 */
export function applyAnswer(qc: QueryClient, id: string, lang: string, opener: { section: string; row: string }, res: TabActionResult | undefined): 'page' | 'gone' | 'none' {
  if (res?.document) store(qc, tabDocKey(id, lang), res.document, res.document_rev)
  if (opener.row === '') return 'none'
  const key = tabPageKey(id, opener.section, opener.row, lang)
  if (res?.page) {
    store(qc, key, res.page, res.page_rev)
    return 'page'
  }
  if (res?.page_gone) return 'gone'
  return 'none'
}

/** seedRow is the row of the cached list that a row's page opens from: its header can be drawn before the page arrives. */
export function seedRow(qc: QueryClient, id: string, lang: string, section: string, row: string): TabRow | undefined {
  const doc = qc.getQueryData<TabDocument>(tabDocKey(id, lang))
  return doc ? sectionsOf(doc).find((s) => s.id === section)?.rows?.find((r) => r.id === row) : undefined
}
