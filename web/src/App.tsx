import {
  accountQuery,
  api,
  currentLang,
  DEFAULT_TABS,
  GatekeeperApp,
  i18n,
  isApiError,
  makeQueryClient,
  seg,
  SKELETON_DELAY_MS,
  Splash,
  useAccount,
  useLang,
  useNow,
  type Account,
  type ConnectSlots,
  type ConsentSlots,
  type Me,
  type PageHandle,
  type TabDef,
} from '@devxpro/mcp-gatekeeper-ui'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ShieldHalf } from 'lucide-react'
import { useCallback, useEffect, useMemo, type ComponentType } from 'react'
import { replace, type LoaderFunctionArgs, type RouteObject } from 'react-router'
import { ModuleTile } from '@/components/ui/tile'
import { CardBadge, CardBodyEnd, CardBodyStart, CardEnd, CardNote, GroupTile } from '@/features/connect/bundle'
import { InstallModule } from '@/features/connect/slots'
import { ConfirmsSection } from '@/features/confirms/ConfirmsSection'
import { NotifySection } from '@/features/notify/NotifySection'
import { adminBadge } from '@/lib/alerts'
import { bundleResourceName, useBundleDescription, useBundleExtra } from '@/lib/bundle'
import { readAppLinks } from '@/lib/applinks'
import { openConfirms } from '@/lib/confirms'
import { personColorOf } from '@/lib/people'
import { docQuery, pageQuery, qk, tabDiscovery, tabDocKey, useAlerts, useConfirms } from '@/lib/queries'
import { heldTooLong, hold, holdServices, ready, warm, warmAhead } from '@/lib/screen'
import { isPersonal, serviceCards } from '@/lib/setup'
import { needsAttention, serviceLook } from '@/lib/status'
import { registerTabLabels, sectionsOf, tabDefs, type TabDocument } from '@/lib/tabs'
import type { AccountModule, AdminModule, FHAccount } from '@/lib/types'
import type * as AdminRoutesModule from '@/features/admin/routes'

// Family Hub on the gatekeeper's UI package, which owns the routes of docs/DESIGN.md (DESIGN.md §2.2), the shell
// and the shared screens. Family Hub adds the superadmin's tab and pages, a family's modules as the services of
// /connect with their status, setup and switch (and "Sign out" of a personal one the viewer can only leave), the tab
// badges, a tab for every module that declares one and that the viewer pins (DESIGN.md §8.9) and "Notifications and calls" on "Family" (§8.10).

type AdminRoutes = typeof AdminRoutesModule

/** admin loads one of the superadmin's pages lazily. */
const admin = (path: string, name: keyof AdminRoutes, handle: PageHandle): RouteObject => ({
  path,
  handle,
  lazy: async () => ({ Component: (await import('@/features/admin/routes'))[name] }),
})

/** lazyPage loads one of the hub's own pages when it is first opened; a `loader` runs alongside (see holdDoc). */
const lazyPage = (path: string, handle: PageHandle, load: () => Promise<ComponentType>, loader?: RouteObject['loader']): RouteObject => ({
  path,
  handle,
  lazy: async () => ({ Component: await load() }),
  ...(loader && { loader, HydrateFallback: Splash }),
})

// The app's one query client: the route loaders read through it.
const queryClient = makeQueryClient()

// A module screen opens whole («screen = one frame»): the router keeps the old screen until the new one's data is in
// the cache, at most 300 ms (a cached copy opens at once and is read again behind), for every way in: a row, the tab
// bar, back and forward, a deep link.
// The discovery (which rows have pages) is part of a list's first draw, so it is held for too.
const holdDoc = ({ params }: LoaderFunctionArgs) => hold(queryClient, docQuery(params.id ?? '', currentLang()), tabDiscovery)
/** holdSection: a section that is not in the document (a stale link) leads to the document itself (`under`). */
const holdSection =
  (under: 'tab' | 'module') =>
  async (args: LoaderFunctionArgs) => {
    await holdDoc(args)
    const id = args.params.id ?? ''
    const doc = queryClient.getQueryData<TabDocument>(tabDocKey(id, currentLang()))
    return doc && !sectionsOf(doc).some((s) => s.id === args.params.section) ? replace(`/${under}/${seg(id)}`) : null
  }

/** holdPage: a row that turns out gone sends the person to its list (`under`), read again, without its page on the way. */
const holdPage =
  (under: 'tab' | 'module') =>
  async ({ params }: LoaderFunctionArgs) => {
    const id = params.id ?? ''
    const q = pageQuery(id, params.section ?? '', params.row ?? '', currentLang())
    await hold(queryClient, q, tabDiscovery)
    if (!isApiError(queryClient.getQueryState(q.queryKey)?.error, 'gone')) return null
    void queryClient.invalidateQueries({ queryKey: tabDocKey(id, currentLang()), exact: true })
    return replace(`/${under}/${seg(id)}`)
  }

const tabs: TabDef[] = [...DEFAULT_TABS, { id: 'admin', root: '/admin', icon: ShieldHalf, label: 'tab.admin', superadmin: true }]

const routes: RouteObject[] = [
  // A module's tab, while the viewer pins it: no `tab` in the handle, so the shell lights the dynamic tab whose root holds the path.
  lazyPage('tab/:id', { page: 'tab', depth: 0 }, async () => (await import('@/features/tabs/ModuleTab')).ModuleTabPage, holdDoc),
  // The same screen for a module that is not in the tab bar: reached from its service card, under "Services".
  lazyPage('module/:id', { page: 'module', tab: 'connect', depth: 1 }, async () => (await import('@/features/tabs/ModuleTab')).ModuleScreenPage, holdDoc),
  // A section's own page ("Show all"), under its module's screen; static, so it wins over a row page named "section".
  lazyPage('tab/:id/section/:section', { page: 'tab/section', depth: 1 }, async () => (await import('@/features/tabs/ModuleTab')).ModuleSectionTabPage, holdSection('tab')),
  lazyPage('module/:id/section/:section', { page: 'module/section', tab: 'connect', depth: 2 }, async () => (await import('@/features/tabs/ModuleTab')).ModuleSectionScreenPage, holdSection('module')),
  // A row's own page, under its module's screen.
  lazyPage('tab/:id/:section/:row', { page: 'tab/row', depth: 1 }, async () => (await import('@/features/tabs/RowPage')).RowTabPage, holdPage('tab')),
  lazyPage('module/:id/:section/:row', { page: 'module/row', tab: 'connect', depth: 2 }, async () => (await import('@/features/tabs/RowPage')).RowModulePage, holdPage('module')),
  lazyPage('account/notifications', { page: 'account/notifications', tab: 'account', depth: 1 }, async () => (await import('@/features/notify/NotifyPage')).NotifyPage),
  lazyPage('account/confirmations', { page: 'account/confirmations', tab: 'account', depth: 1 }, async () => (await import('@/features/confirms/ConfirmsPage')).ConfirmsPage),
  // The tunnel card (FORKS.md Part T): a family owner's «Family internet» and the superadmin's «Hub tunnel».
  lazyPage('account/internet', { page: 'account/internet', tab: 'account', depth: 1 }, async () => (await import('@/features/tunnel/pages')).FamilyTunnelPage),
  lazyPage('admin/tunnel', { page: 'admin/tunnel', tab: 'admin', depth: 1 }, async () => (await import('@/features/tunnel/pages')).HubTunnelPage),
  admin('admin', 'AdminHome', { page: 'admin', tab: 'admin', depth: 0 }),
  admin('admin/deploy', 'AdminDeploy', { page: 'admin/deploy', tab: 'admin', depth: 1 }),
  admin('admin/modules/:id', 'AdminModule', { page: 'admin/module', tab: 'admin', depth: 1 }),
  admin('admin/allowlist', 'AdminAllowlist', { page: 'admin/allowlist', tab: 'admin', depth: 1 }),
  admin('admin/audit', 'AdminAudit', { page: 'admin/audit', tab: 'admin', depth: 1 }),
  admin('admin/alerts', 'AdminAlerts', { page: 'admin/alerts', tab: 'admin', depth: 1 }),
  admin('admin/resources', 'AdminResources', { page: 'admin/resources', tab: 'admin', depth: 1 }),
]

// The screen viewer of a module's live session, outside the shell: a focused full-screen task (FORKS.md Part L). It
// checks the sign-in itself; the hub answers index.html on /live/* (internal/web.SPARoutes).
const publicRoutes: RouteObject[] = [{ path: '/live/:module/:session', HydrateFallback: Splash, lazy: async () => ({ Component: (await import('@/features/live/LivePage')).LivePage }) }]

// The app's settings (the iPhone app's, and with `android` the Android app's too), from the meta tags the hub writes
// into index.html; none without the app (and in the mock build), and then the package shows nothing about an app.
const appLinks = readAppLinks()

// Exported for its test (App.test.tsx): the gatekeeper's options are what the hub's /connect looks like.
// eslint-disable-next-line react-refresh/only-export-components
export const connect: ConnectSlots = {
  Badge: CardBadge,
  Note: CardNote,
  BodyStart: CardBodyStart,
  BodyEnd: CardBodyEnd,
  End: CardEnd,
  // The card «All in one» (the one connector «Family Hub») after the services, from two services on; its connections
  // are named «Family Hub» wherever they are listed.
  useExtra: useBundleExtra,
  // The page opens from what was read ahead, or after a hold of the old screen (loaders, below).
  placeholderDelay: () => (heldTooLong() ? 0 : SKELETON_DELAY_MS),
  placeholderIntroKey: 'connect.intro.bundle',
  resourceName: bundleResourceName,
  // A member cannot set a family's service up: the footnote says so instead of the usual hint. A personal setup is
  // everyone's own.
  hintKey: (m, owner) =>
    !isPersonal(m as AccountModule) && serviceLook(m as AccountModule) === 'setup' && !owner ? 'connect.not_configured.member' : undefined,
  empty: (me) => (me?.person.superadmin ? { textKey: 'connect.empty.admin', action: <InstallModule /> } : undefined),
  // A family has many services: each card shows its header and status, and opens on a tap (/connect#<id> opens one).
  collapsible: true,
  // Inside a card the connect block (address, assistants, connections) is folded under a summary of who is connected;
  // a connect flow that returns to /connect?connected#<id> opens it.
  collapsibleConnect: true,
}

// Exported for its test, like `connect`. The bundle's consent: a tile for each service's section, a way to the services
// when nothing is ticked, and the hub's own localised sentence under the title (any other resource keeps the server's).
// eslint-disable-next-line react-refresh/only-export-components
export const consent: ConsentSlots = { GroupTile, emptyTo: '/connect#all', Description: useBundleDescription }

/** AccountSections are the hub's own sections of "Family": the confirmations that wait (only while there are any), then
 * "Notifications and calls". */
function AccountSections() {
  return (
    <>
      <ConfirmsSection />
      <NotifySection />
    </>
  )
}

/** useBadges marks "Services" when a service needs the owner or is unwell (lib/status.ts needsAttention), "Admin" when a
 * module failed or an admin alert is active, and "Family" while a confirmation waits for the viewer's answer. */
function useBadges(me: Me) {
  const account = useAccount<FHAccount>()
  const confirms = useConfirms()
  const now = useNow(10_000)
  const modules = useQuery({
    queryKey: qk.adminModules,
    queryFn: async () => (await api.get<AdminModule[] | null>('/admin/modules')) ?? [],
    enabled: me.person.superadmin,
  })
  const alerts = useAlerts(me.person.superadmin)
  const owner = me.person.role === 'owner'
  return {
    connect: (account.data?.modules ?? []).some((m) => needsAttention(m, owner)),
    admin: adminBadge(modules.data, alerts.data),
    account: openConfirms(confirms.data, now).length > 0,
  }
}

/** useModuleTabs is a tab for every module that is on for the family, declares one and that the viewer pins, with its label in the language
 * the person reads (the manifest's, else English), in the order of the account's modules. */
function useModuleTabs(): TabDef[] {
  const modules = useAccount<FHAccount>().data?.modules
  const lang = useLang()
  const qc = useQueryClient()
  const defs = useMemo(() => {
    registerTabLabels(modules ?? [], lang)
    return tabDefs(modules)
  }, [modules, lang])
  // The pinned tabs' documents are read as soon as the account names them, so a tab opens whole (one read each).
  useEffect(() => {
    for (const d of defs) warm(qc, d.root, lang)
  }, [defs, lang, qc])
  // Once the first screen has settled: the code of the module screens and what the services page draws.
  useEffect(() => {
    const id = setTimeout(() => warmAhead(qc), AHEAD_MS)
    return () => clearTimeout(id)
  }, [qc])
  return defs
}

/** AHEAD_MS: how long after the frame is up the screens the person may open next are read ahead. */
const AHEAD_MS = 400

/** home is where "/" leads: the first tab of the bar, which the account names. */
const home = (account: Account) => tabDefs((account as FHAccount).modules)[0]?.root ?? '/connect'

/** prepare reads the screen the person lands on after a sign-in, while the sign-in page still waits. */
const prepare = async (to: string) => {
  const account = await queryClient.ensureQueryData(accountQuery)
  await ready(queryClient, to === '/' ? home(account) : to, currentLang())
}

/** The services page is held for what its cards draw. */
const loaders = { connect: () => holdServices(queryClient) }

/** prefetch is the shell's intent slot (a tab hovered, pressed or focused): that screen's code and data are read ahead. */
const prefetch = (to: string) => warm(queryClient, to, currentLang())

/**
 * usePersonColor is the gatekeeper's avatar slot: a person's colour from the hub's `people_colors` palette indices, the
 * same circle colour as on tabs, in the sessions admin and in the iPhone app.
 */
function usePersonColor() {
  const colors = useAccount<FHAccount>().data?.people_colors
  return useCallback((id: string) => personColorOf(colors, id), [colors])
}

export function App() {
  return (
    <GatekeeperApp
      tabs={tabs}
      routes={routes}
      publicRoutes={publicRoutes}
      resources={(a) => serviceCards(a as FHAccount, i18n.language)}
      ResourceTile={ModuleTile}
      useBadges={useBadges}
      useTabs={useModuleTabs}
      AccountSection={AccountSections}
      connect={connect}
      consent={consent}
      setupDoneTo="/admin"
      usePersonColor={usePersonColor}
      prefetch={prefetch}
      prepare={prepare}
      home={home}
      loaders={loaders}
      queryClient={queryClient}
      {...(appLinks && { appLinks })}
    />
  )
}
