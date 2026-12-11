// TanStack Query hooks for Family Hub's own GETs (DESIGN.md §7): a module's setup and status and the deployer's. The
// gatekeeper's hooks (me, account, connections, …) and the query client come from @devxpro/mcp-gatekeeper-ui; `qk`
// adds Family Hub's keys to its keys.

import { api, qk as gatekeeperKeys, seg } from '@devxpro/mcp-gatekeeper-ui'
import { useQuery } from '@tanstack/react-query'
import type { ConfirmList } from './confirms'
import { jobDone } from './status'
import type { NotifyState } from './notify'
import { formsPath, type FormDef, type FormOpener } from './forms'
import { refreshMs, type TabDocument } from './tabs'
import type { AdminModule, Allowlist, Job, ModuleAlert, ModuleRelease, ModuleStatus, PlanResponse, SetupState, TelegramSettings } from './types'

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
  job: (id: string) => ['job', id] as const,
  plan: (repo: string, ref: string) => ['plan', repo, ref] as const,
  icons: ['icons'] as const,
  notify: ['me', 'notify'] as const,
  confirms: ['me', 'confirms'] as const,
  tab: (id: string) => ['tab', id] as const,
  /** one open form: the same form read again is a fresh one (its key, its prefill), never kept */
  form: (id: string, form: string, opener: FormOpener, lang: string) => ['form', id, form, opener.section, opener.row, opener.action, lang] as const,
}

export function useSetup(id: string, enabled = true) {
  return useQuery({ queryKey: qk.setup(id), queryFn: () => api.get<SetupState>(`/account/modules/${seg(id)}/setup`), enabled, staleTime: 0 })
}

export function useModuleStatus(id: string, enabled = true) {
  return useQuery({ queryKey: qk.status(id), queryFn: () => api.get<ModuleStatus>(`/account/modules/${seg(id)}/status`), enabled })
}

/** useModuleIcons is the hash of every module icon whose tile the viewer sees, by module id (one query for every tile). */
export function useModuleIcons() {
  return useQuery({
    queryKey: qk.icons,
    queryFn: async () => (await api.get<Record<string, string> | null>('/account/icons')) ?? {},
    staleTime: 60_000,
  })
}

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

/** useAlerts is the active admin alerts; the hub checks the modules every minute, so it asks again as often. */
export function useAlerts(enabled = true) {
  return useQuery({
    queryKey: qk.alerts,
    queryFn: async () => (await api.get<ModuleAlert[] | null>('/admin/alerts')) ?? [],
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

/**
 * useModuleTab is a module's tab document in the language the person reads. It loads again on focus and every
 * refresh_after seconds of the document while it is on screen (a hidden page does not poll).
 */
export function useModuleTab(id: string, lang: string) {
  return useQuery({
    queryKey: [...qk.tab(id), lang],
    queryFn: () => api.get<TabDocument>(`/account/modules/${seg(id)}/tab`, { query: { lang } }),
    staleTime: 0,
    refetchInterval: (q) => refreshMs(q.state.data),
  })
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
 * (on focus or reconnecting): a new key must not arrive while they type, only when the form asks for one.
 */
export function useForm(id: string, form: string | undefined, opener: FormOpener | undefined, lang: string) {
  return useQuery({
    ...formQuery(id, form ?? '', opener ?? { section: '', row: '', action: '' }, lang),
    enabled: !!form && !!opener,
    gcTime: 0,
    retry: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  })
}
