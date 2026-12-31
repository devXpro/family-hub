// «Screen = one frame» for the module screens (SPEC.md): the person sees the old screen or the new one, whole.
// - hold(): a route's loader keeps the old screen until the new one's data is in the cache, at most HOLD_MS;
// - warm(): on intent (hover, press, focus) the screen's code and data are loaded ahead;
// - prefetchPages(): right after a list, the pages of its visible rows come in one batch read (SPEC-API §2);
// - applyAnswer(): an action's or a form's answer carries the new list and the row's new page (SPEC-API §3), so a tap
//   is one request and one change on screen;
// - seedRow(): a row's page draws its header from the list's row while its body is on the way.

import { api, seg } from '@devxpro/mcp-gatekeeper-ui'
import type { QueryClient } from '@tanstack/react-query'
import { docQuery, PAGE_FRESH_MS, pageQuery, tabDiscovery, tabDocKey, tabPageKey } from './queries'
import { formsPath, type FormDef, type FormOpener } from './forms'
import { revOfCopy, store } from './revs'
import { previewOf, sectionsOf, type TabActionResult, type TabDocument, type TabPage, type TabPagesEntry, type TabRow } from './tabs'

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

/**
 * warm loads what the screen at `to` needs before it opens: its code and its data (a copy read a moment ago is not
 * read again). For intent: the pointer over a link, a press starting, the keyboard on it.
 */
export function warm(qc: QueryClient, to: string, lang: string) {
  const t = targetOf(to)
  if (!t) return
  void (t.kind === 'page' ? import('@/features/tabs/RowPage') : import('@/features/tabs/ModuleTab'))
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

/**
 * readFormEarly starts reading a form on a press (never on hover: each opening is a fresh form with its own key). The
 * read stays outside the query cache, so a closed form is never shown again; openForm takes it.
 */
export function readFormEarly(id: string, form: string, opener: FormOpener, lang: string) {
  const key = JSON.stringify([id, form, opener.section, opener.row, opener.action, lang])
  const held = early.get(key)
  if (held && performance.now() - held.at < EARLY_MS) return
  const read = api.get<FormDef>(formsPath(id, form), { query: { lang, ...opener } })
  read.catch(() => undefined)
  early.set(key, { at: performance.now(), read })
}

/** EarlyForm is what openForm hands the sheet: the form itself when it came in time, else the read still on its way. */
export interface EarlyForm {
  data?: FormDef
  /** the read on its way, for the sheet's first read only (undefined after) */
  take: () => Promise<FormDef> | undefined
}

/**
 * openForm is the read of a form about to open: the one a press started (if recent), else a new one. It waits for it at
 * most HOLD_MS (the screen stays meanwhile): the sheet then opens with its fields and its ✓ from its first frame, and
 * nothing is read twice.
 */
export async function openForm(id: string, form: string, opener: FormOpener, lang: string): Promise<EarlyForm> {
  const key = JSON.stringify([id, form, opener.section, opener.row, opener.action, lang])
  readFormEarly(id, form, opener, lang)
  const read = early.get(key)?.read
  early.delete(key)
  let data: FormDef | undefined
  if (read) {
    const got = await Promise.race([read.then((d) => d, () => 'failed' as const), sleep(HOLD_MS)])
    if (got === 'late') heldTooLongAt = performance.now()
    else if (got !== 'failed') data = got
  }
  let once = data ? undefined : read
  return {
    data,
    take: () => {
      const r = once
      once = undefined
      return r
    },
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
 * an entry that failed is left as it is (no second read now). Never throws.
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
  const q = new URLSearchParams({ lang })
  for (const { section, row } of want.slice(0, BATCH_MAX)) {
    const rev = revOfCopy(qc.getQueryData(tabPageKey(id, section, row, lang)))
    q.append('row', rev ? `${section}/${row}/${rev}` : `${section}/${row}`)
  }
  let res: { pages?: TabPagesEntry[] } | undefined
  try {
    res = await api.get<{ pages?: TabPagesEntry[] }>(`/account/modules/${seg(id)}/tab/pages?${q}`)
  } catch {
    // A limit, an older module set-up, the module down: the pages are read when opened, as before.
    return
  }
  for (const e of res?.pages ?? []) {
    const key = tabPageKey(id, e.section, e.row, lang)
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
 * read of the page failed: the caller reads it itself).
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
