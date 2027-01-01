import { accountQuery, adminAccountsQuery, auditQuery, barsOf, currentLang, extra, isApiError, makeQueryClient, meQuery, needed, optional, seg, type BarSection, type ExtraReads, type LazyPage, type PageHandle, type Reads, type ScreenRoute } from '@devxpro/mcp-gatekeeper-ui'
import { replace, type LoaderFunctionArgs } from 'react-router'
import type * as AdminCode from '@/features/admin/routes'
import type * as ModuleTabCode from '@/features/tabs/ModuleTab'
import type * as RowPageCode from '@/features/tabs/RowPage'
import { ScreenBars, SectionBars, TabBars } from '@/components/ui/skeletons'
import { tunnelQuery } from '@/features/tunnel/query'
import {
  adminModulesQuery,
  alertsQuery,
  allowlistQuery,
  bundleQuery,
  confirmsQuery,
  diskQuery,
  docQuery,
  historyQuery,
  iconsQuery,
  keptQuery,
  moduleResourcesQuery,
  notifyQuery,
  pageQuery,
  resourcesQuery,
  setupQuery,
  statusQuery,
  tabDiscovery,
  tabDocKey,
  telegramQuery,
  workersQuery,
} from '@/lib/queries'
import { asksSetup, asksStatus } from '@/lib/status'
import { hasAnyPage, sectionsOf, type TabDocument } from '@/lib/tabs'
import type { FHAccount } from '@/lib/types'

// The hub's own pages and what each draws from (docs/DESIGN.md §4.1). A page is mounted once everything its `reads`
// names is known, and a refresh of it is one change: what is missing here comes in on its own, and the mock build says so.

/** The app's one query client: the loaders below look into it. */
export const queryClient = makeQueryClient()

// ---------------------------------------------------------------- what the slots on the gatekeeper's screens draw from

/** services: the card «All in one», and for a card of a service the viewer's own setup and why it is unwell. */
const services: Reads = ({ get }) => {
  const modules = (get(accountQuery) as FHAccount | undefined)?.modules ?? []
  return [
    bundleQuery,
    ...modules.flatMap((m) => [
      ...(asksSetup(m) ? [extra(setupQuery(m.id))] : []),
      ...(asksStatus(m, get(setupQuery(m.id))) ? [statusQuery(m.id)] : []),
    ]),
  ]
}

/** family: the confirmations that wait are a section of the page; only a family's owner has «Family internet». */
const family: Reads = ({ get }) => [confirmsQuery, optional(notifyQuery), ...(get(meQuery)?.person.role === 'owner' ? [optional(tunnelQuery('family'))] : [])]

export const reads: ExtraReads = {
  // The tiles' icons on every page, and the dots on the tabs. The dot of «Admin» is asked for once it is known that the
  // person is one, so nothing waits for it: an administrator's start takes no longer than a member's.
  frame: ({ get }) => [iconsQuery, confirmsQuery, ...(get(meQuery)?.person.superadmin ? [extra(adminModulesQuery, 0), extra(alertsQuery, 0)] : [])],
  connect: services,
  account: family,
  // The account only names a tile: the question does not wait for it.
  consent: () => [iconsQuery, extra(accountQuery, 0)],
}

// ---------------------------------------------------------------- the modules' screens

/** A list with pages is drawn once the hub has said it serves them, so its rows never turn into links later. */
const document: Reads = ({ params, lang, get }) => {
  const doc = docQuery(params.id ?? '', lang)
  return [doc, ...(hasAnyPage(get(doc)) ? [tabDiscovery] : [])]
}
const rowPage: Reads = ({ params, lang }) => [pageQuery(params.id ?? '', params.section ?? '', params.row ?? '', lang), tabDiscovery]

/** ofSection: a section that is not in the document (a stale link) leads to the document itself (`under`). */
const ofSection =
  (under: 'tab' | 'module') =>
  ({ params }: LoaderFunctionArgs) => {
    const id = params.id ?? ''
    const doc = queryClient.getQueryData<TabDocument>(tabDocKey(id, currentLang()))
    return doc && !sectionsOf(doc).some((s) => s.id === params.section) ? replace(`/${under}/${seg(id)}`) : null
  }

/** ofRow: a row that turns out gone sends the person to its list (`under`), read again, without its page on the way. */
const ofRow =
  (under: 'tab' | 'module') =>
  ({ params }: LoaderFunctionArgs) => {
    const id = params.id ?? ''
    const q = pageQuery(id, params.section ?? '', params.row ?? '', currentLang())
    if (!isApiError(queryClient.getQueryState(q.queryKey)?.error, 'gone')) return null
    void queryClient.invalidateQueries({ queryKey: tabDocKey(id, currentLang()), exact: true })
    return replace(`/${under}/${seg(id)}`)
  }

type Lazy = () => Promise<LazyPage>
const page = (path: string, handle: PageHandle, lazy: Lazy, loader?: ScreenRoute['loader']): ScreenRoute => ({ path, handle, lazy, ...(loader && { loader }) })

/** The code of a module's screens comes together: a row's page is the next tap after its list. */
type TabsCode = typeof ModuleTabCode & typeof RowPageCode
const tabs =
  (pick: (m: TabsCode) => LazyPage): Lazy =>
  async () => {
    const [list, row] = await Promise.all([import('@/features/tabs/ModuleTab'), import('@/features/tabs/RowPage')])
    return pick({ ...list, ...row })
  }
const row = tabs((m) => ({ Component: m.RowPage, Skeleton: m.RowBars }))

// ---------------------------------------------------------------- the superadmin's

/** ofAdmin: everyone else gets «no access», which needs no answer (and the hub would refuse them). */
const ofAdmin =
  (reads: Reads): Reads =>
  (c) => [meQuery, ...(c.get(meQuery)?.person.superadmin ? reads(c) : [])]

const admin = (path: string, handle: PageHandle, pick: (m: typeof AdminCode) => LazyPage) =>
  page(path, { ...handle, tab: 'admin', reads: ofAdmin(handle.reads) }, async () => pick(await import('@/features/admin/routes')))

// ---------------------------------------------------------------- the table

const toAccount = { to: '/account', label: 'tab.account' }
const toAdmin = { to: '/admin', label: 'tab.admin' }
const TUNNEL: BarSection[] = [{ rows: 2 }, { rows: 1, subtitle: false, value: true, footer: 2 }, { rows: 3, header: true, value: true }]

export const routes: ScreenRoute[] = [
  // A module's tab, while the viewer pins it: no `tab` in the handle, so the shell lights the dynamic tab whose root holds the path.
  page('tab/:id', { page: 'tab', depth: 0, reads: document, Skeleton: TabBars }, tabs((m) => ({ Component: m.ModuleTabPage }))),
  // The same screen for a module that is not in the tab bar: reached from its service card, under "Services".
  page('module/:id', { page: 'module', tab: 'connect', depth: 1, reads: document, Skeleton: ScreenBars }, tabs((m) => ({ Component: m.ModuleScreenPage }))),
  // A section's own page ("Show all"), under its module's screen; static, so it wins over a row page named "section".
  page('tab/:id/section/:section', { page: 'tab/section', depth: 1, reads: document, Skeleton: SectionBars }, tabs((m) => ({ Component: m.ModuleSectionTabPage })), ofSection('tab')),
  page('module/:id/section/:section', { page: 'module/section', tab: 'connect', depth: 2, reads: document, Skeleton: SectionBars }, tabs((m) => ({ Component: m.ModuleSectionScreenPage })), ofSection('module')),
  // A row's own page, under its module's screen.
  page('tab/:id/:section/:row', { page: 'tab/row', depth: 1, reads: rowPage }, row, ofRow('tab')),
  page('module/:id/:section/:row', { page: 'module/row', tab: 'connect', depth: 2, reads: rowPage }, row, ofRow('module')),
  page(
    'account/notifications',
    {
      page: 'account/notifications',
      tab: 'account',
      depth: 1,
      reads: () => [notifyQuery],
      Skeleton: barsOf('notify.title', toAccount, [{ rows: 2, header: true, subtitle: false, value: true }, { rows: 3, header: true }], true),
    },
    async () => ({ Component: (await import('@/features/notify/NotifyPage')).NotifyPage }),
  ),
  page(
    'account/confirmations',
    { page: 'account/confirmations', tab: 'account', depth: 1, reads: () => [needed(confirmsQuery)], Skeleton: barsOf('confirms.title', toAccount, [{ rows: 4, header: true, icon: false }], true) },
    async () => ({ Component: (await import('@/features/confirms/ConfirmsPage')).ConfirmsPage }),
  ),
  // The tunnel card (FORKS.md Part T): a family owner's «Family internet» and the superadmin's «Hub tunnel».
  page(
    'account/internet',
    { page: 'account/internet', tab: 'account', depth: 1, reads: () => [tunnelQuery('family', true)], Skeleton: barsOf('tunnel.family.title', toAccount, TUNNEL, true) },
    async () => ({ Component: (await import('@/features/tunnel/pages')).FamilyTunnelPage }),
  ),
  page(
    'admin/tunnel',
    { page: 'admin/tunnel', tab: 'admin', depth: 1, reads: ofAdmin(() => [tunnelQuery('hub', true)]), Skeleton: barsOf('tunnel.hub.title', toAdmin, TUNNEL, true) },
    async () => ({ Component: (await import('@/features/tunnel/pages')).HubTunnelPage }),
  ),
  admin(
    'admin',
    {
      page: 'admin',
      depth: 0,
      reads: () => [adminAccountsQuery, adminModulesQuery, allowlistQuery, alertsQuery, keptQuery, optional(resourcesQuery(false)), optional(tunnelQuery('hub'))],
      Skeleton: barsOf('admin.title', undefined, [{ rows: 4, header: true, footer: 2 }, { rows: 4, header: true, icon: 'md' }, { rows: 5, header: true, subtitle: false, value: true }]),
    },
    (m) => ({ Component: m.AdminHome }),
  ),
  admin('admin/deploy', { page: 'admin/deploy', depth: 1, reads: () => [adminModulesQuery], Skeleton: barsOf('deploy.title', toAdmin, [{ rows: 2, icon: false }]) }, (m) => ({ Component: m.AdminDeploy })),
  admin(
    'admin/modules/:id',
    {
      page: 'admin/module',
      depth: 1,
      reads: ({ params: { id = '' }, get }) => [
        adminModulesQuery,
        alertsQuery,
        moduleResourcesQuery(id),
        ...(get(adminModulesQuery)?.some((m) => m.id === id && m.workers) ? [workersQuery(id)] : []),
      ],
    },
    (m) => ({ Component: m.AdminModule, Skeleton: m.ModuleBars }),
  ),
  admin('admin/allowlist', { page: 'admin/allowlist', depth: 1, reads: () => [allowlistQuery], Skeleton: barsOf('allowlist.title', toAdmin, [{ rows: 4, icon: false, footer: 2 }]) }, (m) => ({ Component: m.AdminAllowlist })),
  admin('admin/audit', { page: 'admin/audit', depth: 1, reads: () => [auditQuery('admin')], Skeleton: barsOf('audit.admin.title', toAdmin, [{ rows: 6, header: true }]) }, (m) => ({ Component: m.AdminAudit })),
  admin(
    'admin/alerts',
    {
      page: 'admin/alerts',
      depth: 1,
      reads: () => [alertsQuery, telegramQuery, adminModulesQuery],
      Skeleton: barsOf('alerts.title', toAdmin, [{ rows: 2, header: true, footer: 2, subtitle: false }, { rows: 3, header: true, footer: 2, value: true, subtitle: false }, { rows: 2, header: true }]),
    },
    (m) => ({ Component: m.AdminAlerts }),
  ),
  // All of its sections are one screen: a tap on another one changes it at once.
  admin(
    'admin/resources',
    { page: 'admin/resources', depth: 1, reads: () => [resourcesQuery(true), diskQuery, historyQuery, adminModulesQuery] },
    (m) => ({ Component: m.AdminResources, Skeleton: m.ResourcesBars }),
  ),
]

// The screen viewer of a module's live session, outside the shell: a focused full-screen task (FORKS.md Part L). It
// checks the sign-in itself; the hub answers index.html on /live/* (internal/web.SPARoutes).
export const publicRoutes: ScreenRoute[] = [
  page('/live/:module/:session', { page: 'live', depth: 0, reads: () => [meQuery, accountQuery, iconsQuery] }, async () => ({ Component: (await import('@/features/live/LivePage')).LivePage })),
]

