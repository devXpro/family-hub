// Family Hub's own reads (DESIGN.md §4.1, §7), each named once: a module's setup and status, the deployer's, the tabs'
// documents. A route names those its page draws from (App.tsx), and the gatekeeper's gate reads them; the hooks here
// only look at the answers. The gatekeeper's own (me, account, connections, …) come from @devxpro/mcp-gatekeeper-ui;
// `qk` adds Family Hub's keys to its keys.

import { api, later, optional, qk as gatekeeperKeys, seg, type Read } from '@devxpro/mcp-gatekeeper-ui'
import { useQuery, type QueryClient } from '@tanstack/react-query'
import type { ConfirmList } from './confirms'
import { keepRev, readRevised } from './revs'
import type { EarlyForm } from './screen'
import { jobDone } from './status'
import type { NotifyState } from './notify'
import { formsPath, type FormDef, type FormOpener } from './forms'
import { refreshMs, type TabDiscovery, type TabDocument, type TabPage } from './tabs'
import type { Disk, ModuleResources, Resources } from './resources'
import type { AccountBundle, AdminAlert, AdminModule, AdminWorkers, Allowlist, Job, ModuleRelease, ModuleStatus, PlanResponse, SetupState, TelegramSettings } from './types'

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
  workers: (id: string) => ['admin', 'modules', id, 'workers'] as const,
  /** under adminModules, so whatever refreshes the modules refreshes this list too */
  kept: ['admin', 'modules', 'kept'] as const,
  moduleResources: (id: string) => ['admin', 'modules', id, 'resources'] as const,
  job: (id: string) => ['job', id] as const,
  plan: (repo: string, ref: string) => ['plan', repo, ref] as const,
  icons: ['icons'] as const,
  bundle: ['bundle'] as const,
  notify: ['me', 'notify'] as const,
  confirms: ['me', 'confirms'] as const,
  tab: (id: string) => ['tab', id] as const,
  /** one open form: the same form read again is a fresh one (its key, its prefill), never kept */
  form: (id: string, form: string, opener: FormOpener, lang: string) => ['form', id, form, opener.section, opener.row, opener.action, lang] as const,
}

export const setupQuery = (id: string) => ({ queryKey: qk.setup(id), queryFn: () => api.get<SetupState>(`/account/modules/${seg(id)}/setup`) })

/**
 * useSetup is a module's setup state; with `every` (ms for a state, or false) it reads it again on that beat while the
 * page is in view (the open waiting step of a setup sheet).
 */
export function useSetup(id: string, enabled = true, every?: (state: SetupState | undefined, error: Error | null) => number | false) {
  return useQuery({
    ...setupQuery(id),
    enabled,
    ...(every && { refetchInterval: (q: { state: { data: SetupState | undefined; error: Error | null } }) => every(q.state.data, q.state.error) }),
  })
}

/** statusQuery is why a module is unwell; its card is whole without it. */
export const statusQuery = (id: string) => optional({ queryKey: qk.status(id), queryFn: () => api.get<ModuleStatus>(`/account/modules/${seg(id)}/status`) })

export const useModuleStatus = (id: string, enabled = true) => useQuery({ ...statusQuery(id), enabled })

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
 * iconsQuery is the hash of every module icon whose tile the viewer sees, by module id, once their pictures are there.
 * The frame waits for it (App.tsx), so a tile has its picture from its first frame.
 */
export const iconsQuery = optional({
  queryKey: qk.icons,
  queryFn: async () => {
    const icons = (await api.get<Record<string, string> | null>('/account/icons')) ?? {}
    const urls = Object.entries(icons).flatMap(([id, hash]) => iconUrl(id, hash) ?? [])
    await Promise.race([Promise.all(urls.map(loadPicture)), new Promise((r) => setTimeout(r, ICONS_MS))])
    return icons
  },
  staleTime: 60_000,
})

/** useModuleIcons is iconsQuery: one query for every tile. */
export function useModuleIcons() {
  return useQuery(iconsQuery)
}

/**
 * bundleQuery is the person's card of the one connector (GET /api/account/bundle). Only the services page names it: the
 * server asks each service whether it is set up. A hub without the bundle has no such route: no card.
 */
export const bundleQuery = optional({ queryKey: qk.bundle, queryFn: () => api.get<AccountBundle>('/account/bundle') })

export const useBundle = () => useQuery(bundleQuery)

export const adminModulesQuery = { queryKey: qk.adminModules, queryFn: async () => (await api.get<AdminModule[] | null>('/admin/modules')) ?? [] }

export const useAdminModules = (enabled = true) => useQuery({ ...adminModulesQuery, enabled })

/** KeptModule is a module that is not installed, whose families' data is kept (GET /api/admin/modules/kept). */
export interface KeptModule {
  id: string
  kept_in: number
}

export const keptQuery = optional({ queryKey: qk.kept, queryFn: async () => (await api.get<KeptModule[] | null>('/admin/modules/kept')) ?? [] })

/** workersQuery is a module's workers; null for a module that declares none. */
export const workersQuery = (id: string) => optional({ queryKey: qk.workers(id), queryFn: () => api.get<AdminWorkers>(`/admin/modules/${seg(id)}/workers`) })

/** fetchRelease asks the deployer whether module id has an update; refresh reads the repo again. It may take GitHub 45 s. */
export function fetchRelease(id: string, refresh = false) {
  return api.get<ModuleRelease>(`/admin/modules/${seg(id)}/release`, { signal: AbortSignal.timeout(60_000), ...(refresh && { query: { refresh: 1 } }) })
}

/**
 * useRelease is fetchRelease of module id; the deployer keeps its read of the repo for about a minute. It asks GitHub, so
 * no page waits for it: what it says has its place from the first frame.
 */
export function useRelease(id: string, enabled = true) {
  return useQuery({ queryKey: qk.release(id), queryFn: () => fetchRelease(id), enabled, staleTime: 30_000, retry: false, refetchOnMount: true, retryOnMount: true, ...later })
}

/** alertsQuery is the active admin alerts of every kind (`?kinds=all`: the modules' and the resources'); the hub checks every minute, so it is asked as often. */
export const alertsQuery: Read<AdminAlert[]> = {
  queryKey: qk.alerts,
  queryFn: async () => (await api.get<AdminAlert[] | null>('/admin/alerts', { query: { kinds: 'all' } })) ?? [],
  every: () => 60_000,
}

export const useAlerts = (enabled = true) => useQuery({ ...alertsQuery, enabled })

export const telegramQuery = { queryKey: qk.telegram, queryFn: () => api.get<TelegramSettings>('/admin/alerts/telegram') }

export const useTelegram = () => useQuery(telegramQuery)

export const allowlistQuery = { queryKey: qk.allowlist, queryFn: () => api.get<Allowlist>('/admin/allowlist') }

export const useAllowlist = () => useQuery(allowlistQuery)

/** Live numbers: their hook reads them again in place, from its first moment on. */
const live = (every: number) => ({ refetchInterval: every, staleTime: every, refetchOnMount: true, retry: false as const })

/**
 * resourcesQuery is the server's and the hub's memory and CPU (GET /api/admin/resources), with `watch` as «Обзор» and
 * «Модули» show it: every 2 s (never in a hidden tab), `?watch=1` so the deployer samples fast. No retries: 503
 * `deployer_unavailable` is an answer, not a hiccup.
 */
export const resourcesQuery = (watch: boolean): Read<Resources> => ({
  queryKey: qk.resources,
  queryFn: () => api.get<Resources>('/admin/resources', watch ? { query: { watch: '1' } } : undefined),
  live: watch,
})

export const useResources = (watch: boolean) => useQuery({ ...resourcesQuery(watch), ...(watch ? live(2_000) : { retry: false }) })

/** historyQuery is the containers' last hour (`?history=1`), for the sparklines of «Модули»: every 30 s. */
export const historyQuery: Read<Resources | null> = {
  ...optional({ queryKey: qk.resourcesHistory, queryFn: () => api.get<Resources>('/admin/resources', { query: { history: '1' } }) }),
  live: true,
}

export const useResourceHistory = () => useQuery({ ...historyQuery, ...live(30_000) })

/** diskQuery is the disk (GET /api/admin/resources/disk): the hub measures it every few minutes. */
export const diskQuery: Read<Disk> = { queryKey: qk.disk, queryFn: () => api.get<Disk>('/admin/resources/disk'), every: () => 60_000 }

export const useDisk = () => useQuery({ ...diskQuery, retry: false })

/** moduleResourcesQuery is one module's memory, CPU, disk and containers, for the block on its admin page (every 5 s). */
export const moduleResourcesQuery = (id: string): Read<ModuleResources | null> => ({
  ...optional({ queryKey: qk.moduleResources(id), queryFn: () => api.get<ModuleResources>(`/admin/modules/${seg(id)}/resources`) }),
  live: true,
})

export const useModuleResources = (id: string) => useQuery({ ...moduleResourcesQuery(id), ...live(5_000) })

/** jobQuery is a deployer job: its steps, which it has from its start, and how far it is. */
export const jobQuery = (id: string) => ({ queryKey: qk.job(id), queryFn: () => api.get<Job>(`/admin/jobs/${seg(id)}`) })

/** useJob polls a deployer job every second until it ends. */
export function useJob(id: string | undefined) {
  return useQuery({
    ...jobQuery(id ?? ''),
    enabled: !!id,
    staleTime: 0,
    refetchInterval: (q) => (jobDone(q.state.data) ? false : 1000),
    ...later,
  })
}

/** usePlan asks the deployer to resolve and check a module, the repo's root, without building it (cached per repo and ref). */
export function usePlan(repo: string, ref: string, enabled: boolean) {
  return useQuery({
    queryKey: qk.plan(repo, ref),
    queryFn: () => api.post<PlanResponse>('/admin/modules/plan', { repo, ref }),
    enabled,
    staleTime: 60_000,
    retryOnMount: true,
    ...later,
  })
}

/** notifyQuery is the viewer's switches and devices (GET /api/me/notify); it also says whether the hub can send pushes. */
export const notifyQuery = { queryKey: qk.notify, queryFn: () => api.get<NotifyState>('/me/notify') }

export const useNotify = () => useQuery(notifyQuery)

/**
 * confirmsQuery is the viewer's open confirmations (GET /api/me/confirms), asked every 15 s while a page is on screen:
 * they live for minutes. A hub older than the route has none.
 */
export const confirmsQuery = optional<ConfirmList>({ queryKey: qk.confirms, queryFn: () => api.get<ConfirmList>('/me/confirms'), every: () => 15_000 })

export const useConfirms = () => useQuery(confirmsQuery)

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
    retryOnMount: false,
    structuralSharing: keepRev,
    /** the document says how often it wants to be read (refresh_after) */
    every: refreshMs,
  }
}

/** useModuleTab is a module's tab document in the language the person reads. */
export const useModuleTab = (id: string, lang: string) => useQuery(docQuery(id, lang))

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

/** useTabPage is a row's own page. */
export const useTabPage = (id: string, section: string, row: string, lang: string) => useQuery(pageQuery(id, section, row, lang))

/**
 * tabDiscovery is the query of what the hub says about module tabs in its discovery document (`tab_pages`,
 * `form_fields`, `live`). A hub that predates a key, or the document, means "none of it": rows show no pages then, and a
 * live session opens the module's tab instead of its viewer. One that could not be read is asked for again.
 */
export const tabDiscovery = {
  queryKey: ['discovery', 'tabs'] as const,
  queryFn: async (): Promise<TabDiscovery> => {
    const res = await fetch('/.well-known/family-hub', { headers: { Accept: 'application/json' }, signal: AbortSignal.timeout(10_000) })
    if (res.status >= 500) throw new Error('the discovery document could not be read')
    // An older hub answers its own page, or 404.
    if (!res.ok || !(res.headers.get('content-type') ?? '').includes('json')) return {}
    const d = (await res.json()) as TabDiscovery
    return {
      tab_pages: d.tab_pages === true,
      form_fields: Array.isArray(d.form_fields) ? d.form_fields : [],
      live: d.live === true,
      tab_etag: d.tab_etag === true,
      tab_pages_batch: d.tab_pages_batch === true,
      tab_action_page: d.tab_action_page === true,
    }
  },
  every: (d: TabDiscovery | undefined) => (d ? (false as const) : 10_000),
  staleTime: Infinity,
  gcTime: Infinity,
  retry: false,
}

export const useTabDiscovery = (enabled = true) => useQuery({ ...tabDiscovery, enabled })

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
    ...later,
  })
}
