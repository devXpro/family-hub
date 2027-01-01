// TanStack Query hooks for Family Hub's own GETs (DESIGN.md §7): a module's setup and status and the deployer's. The
// gatekeeper's hooks (me, account, connections, …) and the query client come from @devxpro/mcp-gatekeeper-ui; `qk`
// adds Family Hub's keys to its keys.

import { api, qk as gatekeeperKeys, seg } from '@devxpro/mcp-gatekeeper-ui'
import { useQuery, type QueryClient } from '@tanstack/react-query'
import type { ConfirmList } from './confirms'
import { keepRev, readRevised } from './revs'
import type { EarlyForm } from './screen'
import { jobDone } from './status'
import type { NotifyState } from './notify'
import { formsPath, type FormDef, type FormOpener } from './forms'
import { refreshMs, type TabDiscovery, type TabDocument, type TabPage } from './tabs'
import type { Disk, ModuleResources, Resources } from './resources'
import type { AccountBundle, AdminAlert, AdminModule, Allowlist, Job, ModuleRelease, ModuleStatus, PlanResponse, SetupState, TelegramSettings } from './types'

export const qk = {
  ...gatekeeperKeys,
  setup: (id: string) => ['setup', id] as const,
  status: (id: string) => ['status', id] as const,
  adminModules: ['admin', 'modules'] as const,
  /** under adminModules, so whatever refreshes the modules (a finished job) asks for their releases again too */
  release: (id: string) => ['admin', 'modules', id, 'release'] as const,
  allowlist: ['admin', 'allowlist'] as const,
  alerts: ['admin', 'alerts'] as const,
  telegram: ['admin', 'alerts', 'telegram'] as const,
  resources: ['admin', 'resources'] as const,
  resourcesHistory: ['admin', 'resources', 'history'] as const,
  disk: ['admin', 'resources', 'disk'] as const,
  moduleResources: (id: string) => ['admin', 'modules', id, 'resources'] as const,
  job:(id: string) => ['job', id] as const,
  plan: (repo: string, ref: string) => ['plan', repo, ref] as const,
  icons: ['icons'] as const,
  bundle: ['bundle'] as const,
  notify: ['me', 'notify'] as const,
  confirms: ['me', 'confirms'] as const,
  tab: (id: string) => ['tab', id] as const,
  /** one open form: the same form read again is a fresh one (its key, its prefill), never kept */
  form: (id: string, form: string, opener: FormOpener, lang: string) => ['form', id, form, opener.section, opener.row, opener.action, lang] as const,
}

/**
 * useSetup is a module's setup state; with `every` (ms for a state, or false) it reads it again on that beat while the
 * page is in view (the open waiting step of a setup sheet).
 */
export function useSetup(id: string, enabled = true, every?: (state: SetupState | undefined, error: Error | null) => number | false) {
  return useQuery({
    queryKey: qk.setup(id),
    queryFn: () => api.get<SetupState>(`/account/modules/${seg(id)}/setup`),
    enabled,
    staleTime: 0,
    ...(every && { refetchInterval: (q: { state: { data: SetupState | undefined; error: Error | null } }) => every(q.state.data, q.state.error) }),
  })
}

export function useModuleStatus(id: string, enabled = true) {
  return useQuery({ queryKey: qk.status(id), queryFn: () => api.get<ModuleStatus>(`/account/modules/${seg(id)}/status`), enabled })
}

/** The short content hash of GET /api/account/icons, which the icon's URL carries. */
const ICON_HASH = /^[0-9a-f]{16}$/
/** ICONS_MS: the longest the list of icons waits for its pictures; the late ones then show when they come. */
const ICONS_MS = 4_000

/** iconUrl is the address of a module's icon; undefined for a hash of another shape. Its hash is in it, so the browser keeps the picture. */
export const iconUrl = (id: string, hash: string | undefined) => (hash && ICON_HASH.test(hash) ? `/api/account/icons/${seg(id)}?v=${hash}` : undefined)

/** The pictures loaded so far, kept decoded: a tile drawn later has its picture in its first frame. */
const pictures = new Map<string, HTMLImageElement>()

/** loadPicture ends when the picture at url can be drawn at once, or cannot be had (its tile falls back to the letter block). */
async function loadPicture(url: string) {
  if (pictures.has(url)) return
  const img = new Image()
  pictures.set(url, img)
  img.src = url
  // jsdom has no decode().
  await img.decode?.().catch(() => undefined)
}

/**
 * iconsQuery is the hash of every module icon whose tile the viewer sees, by module id, once their pictures are there:
 * the tiles of a screen show them together, never one by one.
 */
export const iconsQuery = {
  queryKey: qk.icons,
  queryFn: async () => {
    const icons = (await api.get<Record<string, string> | null>('/account/icons')) ?? {}
    const urls = Object.entries(icons).flatMap(([id, hash]) => iconUrl(id, hash) ?? [])
    await Promise.race([Promise.all(urls.map(loadPicture)), new Promise((r) => setTimeout(r, ICONS_MS))])
    return icons
  },
  staleTime: 60_000,
}

/** useModuleIcons is iconsQuery: one query for every tile. */
export function useModuleIcons() {
  return useQuery(iconsQuery)
}

/**
 * useBundle is the person's card of the one connector (GET /api/account/bundle). Only the services page asks for it
 * (`fetch`, from lib/bundle.ts's useBundleExtra, and lib/screen.ts ahead of it): the server asks each service whether it
 * is set up, so nothing else does. Without `fetch` it follows the cache. A hub without the bundle answers 404 (an error,
 * and no card, with no second try before the next visit).
 */
export function useBundle({ fetch = false }: { fetch?: boolean } = {}) {
  return useQuery({ ...bundleQuery, enabled: fetch })
}

/** fetchBundle reads the person's card (the server asks each service whether it is set up). */
export function fetchBundle() {
  return api.get<AccountBundle>('/account/bundle')
}

/**
 * bundleQuery is the card as the services page reads it: on every visit, ahead of it (the route's loader, and once after
 * the sign-in), and its answer, a refusal too, is the one that visit shows.
 */
export const bundleQuery = { queryKey: qk.bundle, queryFn: fetchBundle, staleTime: 5_000, retry: false, retryOnMount: false }

export function useAdminModules() {
  return useQuery({ queryKey: qk.adminModules, queryFn: async () => (await api.get<AdminModule[] | null>('/admin/modules')) ?? [] })
}

/** fetchRelease asks the deployer whether module id has an update; refresh reads the repo again. */
export function fetchRelease(id: string, refresh = false) {
  return api.get<ModuleRelease>(`/admin/modules/${seg(id)}/release`, refresh ? { query: { refresh: 1 } } : undefined)
}

/** useRelease is fetchRelease of module id; the deployer keeps its read of the repo for about a minute. */
export function useRelease(id: string, enabled = true) {
  return useQuery({ queryKey: qk.release(id), queryFn: () => fetchRelease(id), enabled, staleTime: 30_000, retry: false, refetchOnWindowFocus: false })
}

/** useAlerts is the active admin alerts of every kind (`?kinds=all`: the modules' and the resources'); the hub checks every minute, so it asks again as often. */
export function useAlerts(enabled = true) {
  return useQuery({
    queryKey: qk.alerts,
    queryFn: async () => (await api.get<AdminAlert[] | null>('/admin/alerts', { query: { kinds: 'all' } })) ?? [],
    enabled,
    refetchInterval: 60_000,
  })
}

export function useTelegram() {
  return useQuery({ queryKey: qk.telegram, queryFn: () => api.get<TelegramSettings>('/admin/alerts/telegram') })
}

export function useAllowlist() {
  return useQuery({ queryKey: qk.allowlist, queryFn: () => api.get<Allowlist>('/admin/allowlist') })
}

/**
 * useResources is the server's and the hub's memory and CPU (GET /api/admin/resources): every 2 s while `live` (the
 * «Обзор» and «Модули» sections are on screen; never in a hidden tab), with `?watch=1` so the deployer samples fast,
 * else read once without it and kept 10 s (the admin row). No retries: 503 `deployer_unavailable` is an answer, not a
 * hiccup.
 */
export function useResources(live: boolean) {
  return useQuery({
    queryKey: qk.resources,
    queryFn: () => api.get<Resources>('/admin/resources', live ? { query: { watch: '1' } } : undefined),
    refetchInterval: live ? 2000 : false,
    staleTime: live ? 0 : 10_000,
    retry: false,
  })
}

/** useResourceHistory is the containers' last hour (`?history=1`), for the sparklines of «Модули»: every 30 s. */
export function useResourceHistory(enabled: boolean) {
  return useQuery({
    queryKey: qk.resourcesHistory,
    queryFn: () => api.get<Resources>('/admin/resources', { query: { history: '1' } }),
    enabled,
    refetchInterval: enabled ? 30_000 : false,
    retry: false,
  })
}

/** useDisk is the disk (GET /api/admin/resources/disk): measured every few minutes, so read on open and every 60 s. */
export function useDisk(enabled = true) {
  return useQuery({
    queryKey: qk.disk,
    queryFn: () => api.get<Disk>('/admin/resources/disk'),
    enabled,
    refetchInterval: enabled ? 60_000 : false,
    staleTime: 0,
    retry: false,
  })
}

/** useModuleResources is one module's memory, CPU, disk and containers, for the block on its admin page (every 5 s). */
export function useModuleResources(id: string) {
  return useQuery({
    queryKey: qk.moduleResources(id),
    queryFn: () => api.get<ModuleResources>(`/admin/modules/${seg(id)}/resources`),
    refetchInterval: 5000,
    retry: false,
  })
}

/** useJob polls a deployer job every second until it ends. */
export function useJob(id: string | undefined) {
  return useQuery({
    queryKey: qk.job(id ?? ''),
    queryFn: () => api.get<Job>(`/admin/jobs/${seg(id ?? '')}`),
    enabled: !!id,
    staleTime: 0,
    refetchInterval: (q) => (jobDone(q.state.data) ? false : 1000),
  })
}

/** usePlan asks the deployer to resolve and check a module, the repo's root, without building it (cached per repo and ref). */
export function usePlan(repo: string, ref: string, enabled: boolean) {
  return useQuery({
    queryKey: qk.plan(repo, ref),
    queryFn: () => api.post<PlanResponse>('/admin/modules/plan', { repo, ref }),
    enabled,
    staleTime: 60_000,
    refetchOnWindowFocus: false,
  })
}

/** useNotify is the viewer's switches and devices (GET /api/me/notify); it also says whether the hub can send pushes. */
export function useNotify() {
  return useQuery({ queryKey: qk.notify, queryFn: () => api.get<NotifyState>('/me/notify') })
}

/**
 * useConfirms is the viewer's open confirmations (GET /api/me/confirms), read again every 15 s while the page is on
 * screen: they live for minutes. A hub older than the route answers 404, which reads as "none" (no retry, no row).
 */
export function useConfirms(enabled = true) {
  return useQuery({
    queryKey: qk.confirms,
    queryFn: () => api.get<ConfirmList>('/me/confirms'),
    enabled,
    retry: false,
    staleTime: 0,
    refetchInterval: 15_000,
  })
}

/** How long a tab document or a row's page just read (or read ahead) is taken as it is, before a screen reads it again. */
export const DOC_FRESH_MS = 5_000
export const PAGE_FRESH_MS = 10_000

/** tabDocKey is a module's tab document in a language. */
export const tabDocKey = (id: string, lang: string) => [...qk.tab(id), lang] as const

/**
 * docQuery is a module's tab document: read with the rev of the copy held (a 304 keeps it, the same object), kept
 * fresh for a moment so a read ahead (a tab hovered or pressed) is not read twice.
 */
export function docQuery(id: string, lang: string) {
  const queryKey = tabDocKey(id, lang)
  return {
    queryKey,
    queryFn: ({ client }: { client: QueryClient }) => readRevised<TabDocument>(client, queryKey, `/account/modules/${seg(id)}/tab`, { query: { lang } }),
    staleTime: DOC_FRESH_MS,
    // The route's loader made the screen's read (lib/screen.ts hold): its answer, an error too, is the one the screen shows.
    retryOnMount: false,
    structuralSharing: keepRev,
  }
}

/**
 * useModuleTab is a module's tab document in the language the person reads. It loads again on focus and every
 * refresh_after seconds of the document while it is on screen (a hidden page does not poll).
 */
export function useModuleTab(id: string, lang: string) {
  return useQuery({ ...docQuery(id, lang), refetchInterval: (q) => refreshMs(q.state.data) })
}

/** qk.tabPage is one row's page; under the module's tab key, so whatever reads the tab again reads its pages too. */
export const tabPageKey = (id: string, section: string, row: string, lang: string) => [...qk.tab(id), 'page', section, row, lang] as const

/** pageQuery is a row's own page (GET .../tab/page), read with the rev of the copy held, like docQuery. */
export function pageQuery(id: string, section: string, row: string, lang: string) {
  const queryKey = tabPageKey(id, section, row, lang)
  return {
    queryKey,
    queryFn: ({ client }: { client: QueryClient }) =>
      readRevised<TabPage>(client, queryKey, `/account/modules/${seg(id)}/tab/page`, { query: { lang, section, row } }),
    staleTime: PAGE_FRESH_MS,
    retryOnMount: false,
    structuralSharing: keepRev,
  }
}

/** useTabPage is a row's own page: read again on focus once stale (the app's query client retries no API error, so a 404 `gone` is answered at once). */
export function useTabPage(id: string, section: string, row: string, lang: string, enabled = true) {
  return useQuery({ ...pageQuery(id, section, row, lang), enabled })
}

/**
 * tabDiscovery is the query of what the hub says about module tabs in its discovery document (`tab_pages`,
 * `form_fields`, `live`). A hub that predates a key, or a document that cannot be read, means "none of it": rows show
 * no pages then, and a live session opens the module's tab instead of its viewer.
 */
export const tabDiscovery = {
  queryKey: ['discovery', 'tabs'] as const,
  queryFn: async (): Promise<TabDiscovery> => {
    try {
      const res = await fetch('/.well-known/family-hub', { headers: { Accept: 'application/json' } })
      if (!res.ok) return {}
      const d = (await res.json()) as TabDiscovery
      return {
        tab_pages: d.tab_pages === true,
        form_fields: Array.isArray(d.form_fields) ? d.form_fields : [],
        live: d.live === true,
        tab_etag: d.tab_etag === true,
        tab_pages_batch: d.tab_pages_batch === true,
        tab_action_page: d.tab_action_page === true,
      }
    } catch {
      return {}
    }
  },
  staleTime: Infinity,
  gcTime: Infinity,
  retry: false,
}

/** useTabDiscovery reads tabDiscovery; `enabled` is false for a list that has no row with a page, which needs no answer. */
export function useTabDiscovery(enabled = true) {
  return useQuery({ ...tabDiscovery, enabled })
}

/** formQuery reads a form of module id with the ids of its opener (the hub passes them to the module), in language lang. */
export function formQuery(id: string, form: string, opener: FormOpener, lang: string) {
  return {
    queryKey: qk.form(id, form, opener, lang),
    queryFn: () => api.get<FormDef>(formsPath(id, form), { query: { lang, ...opener } }),
    staleTime: 0,
  }
}

/**
 * useForm is the form on screen. Nothing is kept once it closes, and it is not read again behind the person's back
 * (on focus, reconnecting or a remount): a new key must not arrive while they type, only when the form asks for one.
 * `early` is what lib/screen.ts openForm read before the sheet opened: the form, or why it could not be read.
 */
export function useForm(id: string, form: string | undefined, opener: FormOpener | undefined, lang: string, early?: EarlyForm) {
  const q = formQuery(id, form ?? '', opener ?? { section: '', row: '', action: '' }, lang)
  return useQuery({
    ...q,
    initialData: early?.data,
    // A read that failed before the sheet opened is what the sheet shows; the person reads again with «Retry».
    enabled: !!form && !!opener && early?.error === undefined,
    staleTime: Infinity,
    gcTime: 0,
    retry: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  })
}
